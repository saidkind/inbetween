package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sync"

	"inbetween/internal/httpx"
	"inbetween/internal/media"
)

const (
	streamBuilding = "building"
	streamReady    = "ready"
	streamFailed   = "failed"
)

var validSegment = regexp.MustCompile(`^seg[0-9]{5}\.m4s$`)

// One build per movie, and only one movie builds at a time on a slow disk.
var (
	streamMu   sync.Mutex
	streamBusy = make(map[string]bool)
	streamSlot = make(chan struct{}, 1)
)

type streamView struct {
	Status   string                `json:"status"`
	Codecs   string                `json:"codecs,omitempty"`
	Segments []media.StreamSegment `json:"segments,omitempty"`
	Error    string                `json:"error,omitempty"`
}

func (l library) streamState(dir string, m movie) (streamView, bool) {
	switch m.Stream {
	case streamReady:
		data, err := os.ReadFile(filepath.Join(dir, "stream", "index.json"))
		if err != nil {
			return streamView{Status: streamFailed, Error: "分片索引丢失。"}, false
		}
		var info media.StreamInfo
		if err := json.Unmarshal(data, &info); err != nil {
			return streamView{Status: streamFailed, Error: "分片索引损坏。"}, false
		}
		return streamView{Status: streamReady, Codecs: info.Codecs, Segments: info.Segments}, true
	case streamBuilding:
		return streamView{Status: streamBuilding}, false
	case streamFailed:
		return streamView{Status: streamFailed, Error: m.StreamError}, false
	}
	return streamView{Status: ""}, false
}

// streamInfo reports whether a fragmented rendition exists, starting the build
// the first time a viewer needs one. The progressive file keeps playing while
// this happens, so the feature degrades to the current behaviour.
func (l library) streamInfo(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(l.dir, id)
	m, err := readMovie(dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	if !m.playable() {
		httpx.Error(w, http.StatusConflict, "影片还没有准备好。")
		return
	}
	state, complete := l.streamState(dir, m)
	if !complete && state.Status == "" {
		l.startStream(id, dir)
		state = streamView{Status: streamBuilding}
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, state)
}

func (l library) startStream(id, dir string) {
	streamMu.Lock()
	if streamBusy[id] {
		streamMu.Unlock()
		return
	}
	streamBusy[id] = true
	streamMu.Unlock()

	if m, err := readMovie(dir); err == nil {
		m.Stream = streamBuilding
		_ = writeMovie(dir, m)
	}
	go func() {
		defer func() {
			streamMu.Lock()
			delete(streamBusy, id)
			streamMu.Unlock()
		}()
		streamSlot <- struct{}{}
		_, err := media.PrepareStream(context.Background(), dir)
		<-streamSlot

		m, readErr := readMovie(dir)
		if readErr != nil {
			return
		}
		if err != nil {
			m.Stream, m.StreamError = streamFailed, err.Error()
			_ = writeMovie(dir, m)
			return
		}
		m.Stream, m.StreamError = streamReady, ""
		_ = writeMovie(dir, m)
	}()
}

func (l library) streamFile(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(l.dir, id)
	m, err := readMovie(dir)
	if err != nil || m.Stream != streamReady {
		http.NotFound(w, r)
		return
	}
	name := r.PathValue("file")
	var path, mime string
	switch {
	case name == "init":
		path, mime = filepath.Join(dir, "stream", "init.mp4"), "video/mp4"
	case name == "index.json":
		path, mime = filepath.Join(dir, "stream", "index.json"), "application/json"
	default:
		if len(name) != len("seg00001.m4s") || !validSegment.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		path, mime = filepath.Join(dir, "stream", name), "video/mp4"
	}
	if _, err := os.Stat(path); err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(streamWriter{w, r.Context()}, r, path)
}
