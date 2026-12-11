package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"inbetween/internal/httpx"
	"inbetween/internal/media"
)

func (l library) list(w http.ResponseWriter, r *http.Request) {
	movies, err := l.movies()
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, movies)
}

func (l library) upload(w http.ResponseWriter, r *http.Request) {
	hevcMode := r.URL.Query().Get("hevc")
	if hevcMode != "" && hevcMode != "copy" && hevcMode != "h264" {
		httpx.Error(w, http.StatusBadRequest, "请选择保留 H.265 或转为 H.264。")
		return
	}
	limit, err := l.settings.MaxUploadBytes()
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	// Keep the existing total request budget for combined uploads; additional tracks can also be sent separately.
	r.Body = http.MaxBytesReader(w, r.Body, limit+media.MaxPGSBytes+(128<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		httpx.Failure(w, httpx.InputError("请使用表单上传电影，可附带一份字幕。"))
		return
	}
	stage, err := os.MkdirTemp(l.dir, ".upload-")
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	defer os.RemoveAll(stage)
	m := movie{KeepHEVC: hevcMode != "h264"}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				httpx.Error(w, http.StatusRequestEntityTooLarge, uploadLimitNote(limit))
				return
			}
			httpx.Failure(w, httpx.InputError("上传中断，请重新上传。"))
			return
		}
		name := filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
		switch {
		case part.FormName() == "video" && m.VideoName == "" && name != ".":
			m.VideoName = name
			err = media.SaveMovie(filepath.Join(stage, "source"), name, part, limit)
		case part.FormName() == "subtitle" && name != ".":
			folder := filepath.Join(stage, ".incoming-subtitle")
			if err = os.Mkdir(folder, 0700); err == nil {
				var track subtitleTrack
				track, err = decodeTrack(r.Context(), folder, name, part)
				if err == nil {
					_, err = m.installTrack(folder, stage, track)
				}
				os.RemoveAll(folder)
			}
		default:
			err = httpx.InputError("请选择一部电影，可附带多份字幕。")
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) && tooLarge.Limit == limit {
				httpx.Error(w, http.StatusRequestEntityTooLarge, uploadLimitNote(limit))
				return
			}
			httpx.Failure(w, err)
			return
		}
	}
	if m.VideoName == "" {
		httpx.Failure(w, httpx.InputError("创建放映室需要一部电影。已有电影请在片库中打开后补传字幕。"))
		return
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		httpx.Failure(w, err)
		return
	}
	m.ID, m.CreatedAt = hex.EncodeToString(id[:]), time.Now().UTC()
	m.Status = movieProcessing
	dir := filepath.Join(l.dir, m.ID)
	err = writeMovie(stage, m)
	if err == nil {
		err = os.Rename(stage, dir)
	}
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	// The answer must not wait for the conversion: a long film takes minutes, and
	// the library already lists it as processing.
	l.convert(dir, m)
	httpx.JSON(w, http.StatusCreated, m)
}

// convert turns the uploaded file into a playable MP4 in the background and
// publishes the result. The request that started it has already finished.
func (l library) convert(dir string, uploaded movie) {
	go func() {
		err := media.PrepareVideo(context.Background(), dir, uploaded.VideoName, uploaded.KeepHEVC)
		movieUpdateMu.Lock()
		defer movieUpdateMu.Unlock()
		if err != nil {
			log.Printf("conversion of %s failed: %v", filepath.Base(dir), err)
			failConversion(dir, err)
			return
		}
		m, err := readMovie(dir)
		if err != nil {
			log.Printf("conversion of %s: %v", filepath.Base(dir), err)
			return
		}
		m.Status, m.Error = movieReady, ""
		if err := writeMovie(dir, m); err != nil {
			log.Printf("publishing %s: %v", filepath.Base(dir), err)
			return
		}
		if err := os.Remove(filepath.Join(dir, "source")); err != nil {
			log.Printf("removing prepared source for %s: %v", filepath.Base(dir), err)
		}
	}()
}

// Keep the entry so the uploader sees what went wrong, but drop the files: once
// rejected the source cannot be played and would only waste space.
func failConversion(dir string, err error) {
	m, readErr := readMovie(dir)
	if readErr != nil {
		os.RemoveAll(dir)
		return
	}
	m.Status, m.Error = movieFailed, err.Error()
	if writeMovie(dir, m) != nil {
		os.RemoveAll(dir)
		return
	}
	os.Remove(filepath.Join(dir, "source"))
	os.Remove(filepath.Join(dir, "video.mp4"))
}

// A conversion that was running when the server stopped leaves its source
// behind; pick it up again instead of leaving the movie stuck as processing.
func (l library) resumeConversions() {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || !validID.MatchString(entry.Name()) {
			continue
		}
		dir := filepath.Join(l.dir, entry.Name())
		m, err := readMovie(dir)
		if err != nil {
			continue
		}
		// Retry interrupted builds and failures from older FFmpeg settings on next use.
		if m.playable() && (m.Stream == streamBuilding || m.Stream == streamFailed) {
			m.Stream, m.StreamError = "", ""
			if err := writeMovie(dir, m); err != nil {
				log.Printf("resetting stream for %s: %v", m.ID, err)
			}
		}
		if m.Status == movieReady {
			// A restart can fall between publishing the movie and removing its upload.
			if err := os.Remove(filepath.Join(dir, "source")); err != nil && !os.IsNotExist(err) {
				log.Printf("removing prepared source for %s: %v", m.ID, err)
			}
		}
		if m.Status != movieProcessing {
			continue
		}
		if _, err := os.Stat(filepath.Join(dir, "source")); err != nil {
			m.Status, m.Error = movieFailed, "影片处理被中断，请重新上传这部影片。"
			writeMovie(dir, m)
			continue
		}
		l.convert(dir, m)
	}
}

func (l library) media(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(l.dir, id)
	var file, mime string
	switch r.PathValue("kind") {
	case "video":
		// The picture appears only after the background conversion, and saying so
		// beats a bare 404 while the upload is still being prepared.
		if m, err := readMovie(dir); err == nil && !m.playable() {
			if m.Status == movieFailed {
				httpx.Error(w, http.StatusConflict, "这部影片处理失败："+m.Error)
				return
			}
			httpx.Error(w, http.StatusConflict, "影片正在处理中，完成后即可播放。")
			return
		}
		file, mime = "video.mp4", "video/mp4"
		if _, err := os.Stat(filepath.Join(dir, file)); errors.Is(err, os.ErrNotExist) {
			file, mime = "video.webm", "video/webm"
		}
	case "subtitles":
		file, mime = "subtitles.vtt", "text/vtt; charset=utf-8"
	case "styled":
		file, mime = "subtitles.ass", "text/plain; charset=utf-8"
	case "pgs":
		file, mime = "subtitles.sup", "application/octet-stream"
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(streamWriter{w, r.Context()}, r, filepath.Join(dir, file))
}

// Stop sending protected files if the session expires or is revoked during a download.
type streamWriter struct {
	http.ResponseWriter
	ctx context.Context
}

func (w streamWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.ResponseWriter.Write(b)
}
