package server

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"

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
var streamSlot = make(chan struct{}, 1)

type streamView struct {
	Status   string                `json:"status"`
	Codecs   string                `json:"codecs,omitempty"`
	Segments []media.StreamSegment `json:"segments,omitempty"`
	Error    string                `json:"error,omitempty"`
}

func (l library) streamState(dir string, m movie) streamView {
	switch m.Stream {
	case streamReady:
		data, err := os.ReadFile(filepath.Join(dir, "stream", "index.json"))
		if err != nil {
			return streamView{Status: streamFailed, Error: "分片索引丢失。"}
		}
		var info media.StreamInfo
		if err := json.Unmarshal(data, &info); err != nil {
			return streamView{Status: streamFailed, Error: "分片索引损坏。"}
		}
		return streamView{Status: streamReady, Codecs: info.Codecs, Segments: info.Segments}
	case streamBuilding:
		return streamView{Status: streamBuilding}
	case streamFailed:
		return streamView{Status: streamFailed, Error: m.StreamError}
	}
	return streamView{Status: ""}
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
	state, err := l.ensureStream(dir)
	if err != nil {
		if os.IsNotExist(err) {
			http.NotFound(w, r)
		} else {
			httpx.Failure(w, err)
		}
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, state)
}

func (l library) ensureStream(dir string) (streamView, error) {
	movieUpdateMu.Lock()
	defer movieUpdateMu.Unlock()
	m, err := readMovie(dir)
	if err != nil {
		return streamView{}, err
	}
	if !m.playable() {
		return streamView{}, httpx.Problem{Status: http.StatusConflict, Message: "影片还没有准备好。"}
	}
	if m.Stream != "" {
		return l.streamState(dir, m), nil
	}
	m.Stream = streamBuilding
	if err := writeMovie(dir, m); err != nil {
		return streamView{}, err
	}
	go buildStream(dir)
	return streamView{Status: streamBuilding}, nil
}

func buildStream(dir string) {
	streamSlot <- struct{}{}
	_, buildErr := media.PrepareStream(context.Background(), dir)
	<-streamSlot

	movieUpdateMu.Lock()
	defer movieUpdateMu.Unlock()
	m, err := readMovie(dir)
	if err != nil {
		return
	}
	m.Stream, m.StreamError = streamReady, ""
	if buildErr != nil {
		m.Stream, m.StreamError = streamFailed, buildErr.Error()
	}
	if err := writeMovie(dir, m); err != nil {
		log.Printf("publishing stream for %s: %v", m.ID, err)
	}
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
	if !r.URL.Query().Has("ticket") {
		w.Header().Set("Cache-Control", "private, max-age=3600")
	}
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(streamWriter{w, r.Context()}, r, path)
}
