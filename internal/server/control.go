package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"inbetween/internal/auth"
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
	peer := rm.connections[cmd.Connection]
	if cmd.Connection != "" && (peer == nil || peer.name != auth.CurrentUser(r).Username) {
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
	switch cmd.Action {
	case "waitEnabled", "readyEnabled", "ready", "unready":
		if peer == nil {
			rm.mu.Unlock()
			httpx.Error(w, 409, "请先加入房间。")
			return
		}
		err := s.watchCommand(rm, cmd, peer.name)
		rm.mu.Unlock()
		if err != nil {
			httpx.Failure(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case "play":
		if rm.needsReady() || rm.watch.phase != "" {
			rm.mu.Unlock()
			httpx.Error(w, 409, "房间状态已更新，请重新确认开播。")
			return
		}
	case "continue":
		if peer == nil || cmd.Round != rm.watch.round || rm.watch.phase == "" {
			rm.mu.Unlock()
			httpx.Error(w, 409, "等待已结束，请查看当前状态。")
			return
		}
		cmd.Action = "play"
	case "restart":
		if rm.needsReady() {
			// Starting from zero still requires the other viewers' consent.
			zero := 0.0
			cmd.Action, cmd.Value = "seek", &zero
		}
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
			switch cmd.Action {
			case "play", "restart", "ended":
				rm.resetWatch(true)
			case "pause", "seek":
				rm.resetWatch(rm.watch.started)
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
