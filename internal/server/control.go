package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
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
	if cmd.Connection != "" && !rm.connections[cmd.Connection] {
		rm.mu.Unlock()
		httpx.Error(w, http.StatusConflict, "连接已更新，请重新操作。")
		return
	}
	if rm.movie.ID == "" || cmd.MovieID != rm.movie.ID {
		rm.mu.Unlock()
		httpx.Error(w, http.StatusConflict, "当前影片已变更，请重新操作。")
		return
	}
	if (cmd.Action == "offset" || cmd.Action == "shift") && cmd.SubtitleID != "" && cmd.SubtitleID != rm.selectedSubtitle().ID {
		rm.mu.Unlock()
		httpx.Error(w, http.StatusConflict, "房间字幕已切换，请重新校准。")
		return
	}
	before := rm.playback
	now := time.Now()
	err := rm.apply(cmd, now)
	if err == nil && rm.revision != before.revision {
		if err = rm.savePlayback(s.db, now); err != nil {
			rm.playback = before
		} else {
			if cmd.Action == "seek" {
				w.Header().Set("X-Seek-Revision", strconv.FormatUint(rm.seekRevision, 10))
			}
			s.scheduleSave(rm)
			rm.notify()
		}
	}
	rm.mu.Unlock()
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// A loopback URL cannot be opened on a second device. Offer the active LAN
// addresses while preserving the port the viewer used.
