package server

import (
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"inbetween/internal/media"
)

// Different languages have different byte ranges. Keep the selected index
// immutable and share its construction across concurrent room members.
type audioKey struct {
	path     string
	size     int64
	modified time.Time
	id       int
}
type audioEntry struct {
	ready chan struct{}
	view  *media.AudioView
	err   error
	used  time.Time
	bytes int64
}

var audioCache = struct {
	sync.Mutex
	entries map[audioKey]*audioEntry
	bytes   int64
}{entries: make(map[audioKey]*audioEntry)}

func cachedAudio(file *os.File, id int) (*media.AudioView, error) {
	stat, err := file.Stat()
	if err != nil {
		return nil, err
	}
	k := audioKey{file.Name(), stat.Size(), stat.ModTime(), id}
	c := &audioCache
	c.Lock()
	if e := c.entries[k]; e != nil {
		e.used = time.Now()
		c.Unlock()
		<-e.ready
		return e.view, e.err
	}
	e := &audioEntry{ready: make(chan struct{}), used: time.Now()}
	c.entries[k] = e
	c.Unlock()
	view, err := media.ViewAudio(file, id)
	c.Lock()
	defer c.Unlock()
	e.view, e.err = view, err
	close(e.ready)
	if err != nil {
		delete(c.entries, k)
		return nil, err
	}
	e.bytes = view.Memory()
	c.bytes += e.bytes
	for c.bytes > 64<<20 {
		var oldest audioKey
		for key, entry := range c.entries {
			if entry.bytes > 0 && (c.entries[oldest] == nil || entry.used.Before(c.entries[oldest].used)) {
				oldest = key
			}
		}
		c.bytes -= c.entries[oldest].bytes
		delete(c.entries, oldest)
	}
	return view, nil
}

func (m movie) requestedAudio(r *http.Request) (int, bool) {
	value := r.URL.Query().Get("audio")
	if value == "" {
		if len(m.AudioTracks) > 1 {
			return 1, true
		}
		return 0, true
	}
	id, err := strconv.Atoi(value)
	return id, err == nil && id > 0 && id <= len(m.AudioTracks) && len(m.AudioTracks) > 1
}
