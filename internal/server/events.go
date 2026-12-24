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
		rm.connections = make(map[string]*participant)
	}
	name := auth.CurrentUser(r).Username
	peer := &participant{name: name}
	rm.connections[connection] = peer
	viewID := r.URL.Query().Get("view")
	boundMovie := rm.movie.ID
	s.traffic.join(connection, viewID, name, rm.id, rm.name, boundMovie)
	rm.viewers[ch] = name
	s.advanceWatch(rm, time.Now())
	s.scheduleSave(rm)
	rm.notify()
	rm.mu.Unlock()
	defer func() {
		rm.mu.Lock()
		defer rm.mu.Unlock()
		delete(rm.viewers, ch)
		delete(rm.connections, connection)
		s.traffic.leave(connection)
		s.pool.withdraw("", connection)
		s.viewerLeft(rm, peer, time.Now())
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
	tick := time.NewTicker(time.Second)
	var lastSnapshot time.Time
	defer tick.Stop()
	for {
		var heartbeat bool
		select {
		case <-r.Context().Done():
			return
		case <-ch:
		case <-tick.C:
			heartbeat = true
		}
		rm.mu.Lock()
		deleted := rm.deleted
		if boundMovie != rm.movie.ID {
			boundMovie = rm.movie.ID
			s.traffic.join(connection, viewID, name, rm.id, rm.name, boundMovie)
		}
		now := time.Now()
		s.advanceWatch(rm, now)
		view := rm.watchView(now)
		statusOnly := heartbeat && now.Sub(lastSnapshot) < 3*time.Second
		var state snapshot
		if !statusOnly {
			state = rm.state(now)
			state.Connection, state.Watch = connection, view
			lastSnapshot = now
		}
		rm.mu.Unlock()
		if deleted {
			fmt.Fprint(w, "event: deleted\ndata: {}\n\n")
			http.NewResponseController(w).Flush()
			return
		}
		if statusOnly {
			// Telemetry updates must not cause a player alignment.
			data, _ := json.Marshal(view)
			if _, err := fmt.Fprintf(w, "event: watch\ndata: %s\n\n", data); err != nil {
				return
			}
			if err := http.NewResponseController(w).Flush(); err != nil {
				return
			}
			continue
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
