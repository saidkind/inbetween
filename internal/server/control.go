package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"inbetween/internal/httpx"
)

func (s *screenings) control(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	var cmd command
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	if err := dec.Decode(&cmd); err != nil || !errors.Is(dec.Decode(&struct{}{}), io.EOF) {
		httpx.Failure(w, httpx.InputError("无效的放映操作。"))
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/movies/") {
		cmd.MovieID = r.PathValue("id")
	}
	rm.mu.Lock()
	if rm.deleted {
		rm.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	if rm.movie.ID == "" || cmd.MovieID != rm.movie.ID {
		rm.mu.Unlock()
		httpx.Error(w, http.StatusConflict, "当前影片已变更，请重新操作。")
		return
	}
	err := rm.apply(cmd, time.Now())
	rm.mu.Unlock()
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// A loopback URL cannot be opened on a second device. Offer the active LAN
// addresses while preserving the port the viewer used.
