package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"inbetween/internal/auth"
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
	l.decorate(movies, r)
	httpx.JSON(w, http.StatusOK, movies)
}

func (l library) upload(w http.ResponseWriter, r *http.Request) {
	hevcMode := r.URL.Query().Get("hevc")
	if hevcMode != "" && hevcMode != "original" && hevcMode != "copy" && hevcMode != "h264" {
		httpx.Error(w, http.StatusBadRequest, "请选择有效的入库方式。")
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
	size, _ := strconv.ParseInt(r.URL.Query().Get("bytes"), 10, 64)
	if size < 0 || size > limit {
		httpx.Error(w, 413, uploadLimitNote(limit))
		return
	}
	deferred := r.URL.Query().Get("defer") == "1"
	original := hevcMode == "original" || hevcMode == "" && !deferred
	if original {
		deferred = false
	}
	estimate := size
	if !deferred && !original {
		estimate += size
	}
	booking, err := l.storage.claim(estimate)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	transferred := false
	defer func() {
		if !transferred {
			booking.release()
		}
	}()
	stage, err := os.MkdirTemp(l.dir, ".upload-")
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	defer os.RemoveAll(stage)
	m := movie{KeepHEVC: hevcMode != "h264"}
	if s := l.storage; s != nil {
		m.Owner = auth.CurrentUser(r).ID
		s.mu.Lock()
		s.uploads[stage] = true
		s.mu.Unlock()
		defer func() { s.mu.Lock(); delete(s.uploads, stage); s.mu.Unlock() }()
		if err := os.WriteFile(filepath.Join(stage, ".uploading"), []byte(uploadMarker), 0600); err != nil {
			httpx.Failure(w, err)
			return
		}
	}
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
			upload := &uploadReader{Reader: part, booking: booking, expected: size, deferred: deferred || original}
			digest := sha256.New()
			err = media.SaveMovie(filepath.Join(stage, "source"), name, io.TeeReader(upload, digest), limit)
			m.SourceSize = upload.read
			m.Digest = hex.EncodeToString(digest.Sum(nil))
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
	if original {
		if size > 0 && m.SourceSize != size {
			httpx.Error(w, 400, "上传文件大小和声明不符，请重新上传。")
			return
		}
		if err := os.Rename(filepath.Join(stage, "source"), filepath.Join(stage, originalFile)); err != nil {
			httpx.Failure(w, err)
			return
		}
		meta, err := media.OriginalHeader(r.Context(), filepath.Join(stage, originalFile), m.VideoName)
		if err != nil {
			httpx.Failure(w, err)
			return
		}
		m.Status, m.Stream, m.DirectType, m.AudioTracks = movieReady, streamOriginal, meta.DirectType, meta.Tracks
		if meta.Details.Width > 0 && meta.Details.Height > 0 {
			m.SourceDetails = &meta.Details
		}
	} else if deferred {
		m.Stage = "waiting_space"
		m.Error = "已保留上传文件，释放空间后可重新检查并处理。"
	}
	if l.storage != nil {
		if err = os.Remove(filepath.Join(stage, ".uploading")); err != nil {
			httpx.Failure(w, err)
			return
		}
	}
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
	if l.storage != nil {
		l.storage.invalidate()
	}
	if !original {
		if deferred {
			l.waiting(m)
		} else {
			transferred = true
			l.convert(dir, m, booking)
		}
	}
	entries := []movie{m}
	l.decorate(entries, r)
	m = entries[0]
	if movies, listErr := l.movies(); listErr == nil {
		m.Duplicate = duplicates(movies)[m.ID]
	}
	httpx.JSON(w, http.StatusCreated, m)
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
		if m.Stream == streamOriginal {
			continue
		}
		if m.playable() {
			l.migrate(dir, m)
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
		st, err := os.Stat(filepath.Join(dir, "source"))
		if err != nil {
			if !os.IsNotExist(err) {
				m.Stage, m.Error = "retry", "暂时无法读取源文件，请检查存储后重试。"
				l.waiting(m)
				continue
			}
			m.Status, m.Error = movieFailed, "影片处理被中断，请重新上传这部影片。"
			writeMovie(dir, m)
			continue
		}
		m.SourceSize = st.Size()
		if m.Stage == "waiting_space" || m.Stage == "retry" {
			l.waiting(m)
			continue
		}
		_ = os.Remove(filepath.Join(dir, "video.mp4"))
		m.Attempt++
		l.convert(dir, m, nil)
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
		m, readErr := readMovie(dir)
		if readErr == nil && !m.playable() {
			if m.Status == movieFailed {
				httpx.Error(w, http.StatusConflict, "这部影片处理失败："+m.Error)
				return
			}
			httpx.Error(w, http.StatusConflict, "影片正在处理中，完成后即可播放。")
			return
		}
		if l.traffic != nil {
			w = l.traffic.wrap(w, r, false, "")
		}
		if m.Stream == streamOriginal {
			if m.DirectType == "" || r.URL.Query().Has("audio") {
				httpx.Error(w, 400, "此原片需要使用按需分片播放。")
				return
			}
			file, mime = originalFile, m.DirectType
			break
		}
		audio, ok := m.requestedAudio(r)
		if !ok {
			httpx.Error(w, 400, "无效的音轨。")
			return
		}
		if audio > 0 {
			f, err := os.Open(filepath.Join(dir, "video.mp4"))
			if err != nil {
				httpx.Failure(w, err)
				return
			}
			defer f.Close()
			view, err := cachedAudio(f, audio)
			if err != nil {
				httpx.Failure(w, err)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			http.ServeContent(streamWriter{w, r.Context()}, r, "video.mp4", time.Time{}, view.Reader(f))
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
