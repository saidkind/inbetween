package server

import (
	"context"
	"log"
	"net/http"
	"os"
	"path/filepath"

	"inbetween/internal/httpx"
	"inbetween/internal/media"
)

const (
	streamIndexed  = "indexed"
	streamOriginal = "original"
	originalFile   = "original"
)

// Upgrade old movies serially, before serving them. Only discard the old
// generated fragments after the verified single file is in place.
func migrateMovie(dir string, m movie) {
	if m.Stream == streamIndexed || m.Stream == streamOriginal {
		return
	}
	// Legacy WebM movies continue to use native playback.
	if _, err := os.Stat(filepath.Join(dir, "video.mp4")); err != nil {
		return
	}
	log.Printf("upgrading MP4 storage for %s", m.ID)
	if err := media.MigrateVideo(context.Background(), dir); err != nil {
		log.Printf("keeping original movie %s: %v", m.ID, err)
		return
	}
	// Mark the upgrade complete last, so a restart also retries cleanup.
	if err := os.RemoveAll(filepath.Join(dir, "stream")); err != nil {
		log.Printf("cleaning up old fragments for %s: %v", m.ID, err)
		return
	}
	m.Stream, m.StreamError = streamIndexed, ""
	if err := writeMovie(dir, m); err != nil {
		log.Printf("publishing indexed movie %s: %v", m.ID, err)
	}
}

// The same authenticated /video endpoint serves ordinary playback and all
// Range requests. Only the small embedded MP4 index is sent via this endpoint.
func (l library) streamInfo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(l.dir, id)
	m, err := readMovie(dir)
	if err != nil {
		if os.IsNotExist(err) {
			http.NotFound(w, r)
		} else {
			httpx.Failure(w, err)
		}
		return
	}
	if !m.playable() {
		httpx.Error(w, http.StatusConflict, "影片还没有准备好。")
		return
	}
	if m.Stream == streamOriginal {
		httpx.Error(w, http.StatusConflict, "原文件没有预建索引，请使用按需播放。")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	audio, ok := m.requestedAudio(r)
	if !ok {
		httpx.Error(w, 400, "无效的音轨。")
		return
	}
	var info media.StreamInfo
	path := filepath.Join(dir, "video.mp4")
	if audio > 0 {
		f, openErr := os.Open(path)
		if openErr != nil {
			httpx.Failure(w, openErr)
			return
		}
		defer f.Close()
		var view *media.AudioView
		view, err = cachedAudio(f, audio)
		if err == nil {
			info = view.StreamInfo
		}
	} else {
		info, err = media.ReadStream(path)
	}
	if err != nil {
		httpx.JSON(w, http.StatusOK, map[string]string{"status": "failed", "error": "影片没有可用的分片索引。"})
		return
	}
	httpx.JSON(w, http.StatusOK, struct {
		Status string `json:"status"`
		media.StreamInfo
	}{"ready", info})
}
