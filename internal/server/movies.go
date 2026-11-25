package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"inbetween/internal/httpx"
	"inbetween/internal/media"
	"inbetween/shared/formats"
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
	limit, err := l.settings.MaxUploadBytes()
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	// The body also carries at most one subtitle file and the multipart framing.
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
	m := movie{}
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
		case part.FormName() == "subtitle" && m.SubtitleName == "" && name != ".":
			m.SubtitleName = name
			m.SubtitleKind = formats.Subtitle(name)
			err = media.SaveSubtitle(r.Context(), stage, name, part)
		default:
			err = httpx.InputError("每次可上传一部电影和最多一份字幕。")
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
	if err := media.PrepareVideo(r.Context(), stage, m.VideoName); err != nil {
		httpx.Failure(w, err)
		return
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		httpx.Failure(w, err)
		return
	}
	m.ID, m.CreatedAt = hex.EncodeToString(id[:]), time.Now().UTC()
	err = writeMovie(stage, m)
	if err == nil {
		err = os.Rename(stage, filepath.Join(l.dir, m.ID))
	}
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	httpx.JSON(w, http.StatusCreated, m)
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
