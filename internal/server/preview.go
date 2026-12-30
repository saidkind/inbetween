package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"inbetween/internal/httpx"
	"inbetween/internal/media"
)

// Only the authenticated room origin serves previews. No tickets, playback
// state or extra files are needed to inspect an unbuffered position.
func (l library) preview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	ms, err := strconv.ParseInt(r.URL.Query().Get("ms"), 10, 64)
	if err != nil || ms < 0 || ms > (365*24*time.Hour).Milliseconds() {
		httpx.Error(w, http.StatusBadRequest, "预览时间无效。")
		return
	}
	dir := filepath.Join(l.dir, id)
	m, err := readMovie(dir)
	if err != nil || !m.playable() {
		http.NotFound(w, r)
		return
	}
	path := filepath.Join(dir, "video.mp4")
	if _, err := os.Stat(path); os.IsNotExist(err) {
		path = filepath.Join(dir, "video.webm")
	}
	name := filepath.Base(path)
	if m.Stream == streamOriginal {
		path = filepath.Join(dir, originalFile)
		name = m.VideoName
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	data, err := media.PreviewSource(ctx, path, name, ms, r.URL.Query().Get("quick") == "1")
	if r.Context().Err() != nil {
		return
	}
	if errors.Is(err, context.DeadlineExceeded) {
		httpx.Error(w, http.StatusServiceUnavailable, "预览超时。")
		return
	}
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(data)
}
