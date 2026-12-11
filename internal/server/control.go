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
	var err error
	switch {
	case cmd.Action == "subtitle":
		if _, ok := rm.movie.track(cmd.SubtitleID); !ok {
			err = httpx.InputError("这部影片没有这份字幕。")
		} else if cmd.SubtitleID != rm.selectedSubtitle().ID {
			_, err = s.db.ExecContext(r.Context(), "UPDATE screening_rooms SET subtitle_id=? WHERE id=?", cmd.SubtitleID, rm.id)
			if err == nil {
				rm.subtitleID, rm.offset = cmd.SubtitleID, 0
				rm.revision++
				rm.notify()
			}
		}
	case (cmd.Action == "offset" || cmd.Action == "shift") && cmd.SubtitleID != "" && cmd.SubtitleID != rm.selectedSubtitle().ID:
		err = httpx.Problem{Status: http.StatusConflict, Message: "房间字幕已切换，请重新校准。"}
	default:
		err = rm.apply(cmd, time.Now())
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
