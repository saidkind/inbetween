package server

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"inbetween/internal/auth"
)

func (s *screenings) events(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "private, no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	ch := make(chan struct{}, 1)
	rm.mu.Lock()
	// Scope queued controls to this SSE connection, including across restarts.
	connection := strconv.FormatInt(time.Now().UnixNano(), 36)
	if rm.connections == nil {
		rm.connections = make(map[string]bool)
	}
	rm.connections[connection] = true
	rm.viewers[ch] = auth.CurrentUser(r).Username
	s.scheduleSave(rm)
	rm.notify()
	rm.mu.Unlock()
	defer func() {
		rm.mu.Lock()
		defer rm.mu.Unlock()
		delete(rm.viewers, ch)
		delete(rm.connections, connection)
		if len(rm.viewers) == 0 && !rm.deleted {
			now := time.Now()
			rm.position = rm.positionAt(now)
			rm.playing = false
			rm.resume = rm.position > 0
			rm.revision++
			if err := rm.savePlayback(s.db, now); err != nil {
				log.Printf("save last viewer position in room %s: %v", rm.id, err)
			}
		}
		rm.notify()
	}()
	tick := time.NewTicker(3 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-ch:
		case <-tick.C:
		}
		rm.mu.Lock()
		deleted := rm.deleted
		state := rm.state(time.Now())
		state.Connection = connection
		rm.mu.Unlock()
		if deleted {
			fmt.Fprint(w, "event: deleted\ndata: {}\n\n")
			http.NewResponseController(w).Flush()
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/movies/") && (state.Movie == nil || state.Movie.ID != r.PathValue("id")) {
			return
		}
		data, _ := json.Marshal(state)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", data); err != nil {
			return
		}
		if err := http.NewResponseController(w).Flush(); err != nil {
			return
		}
	}
}
