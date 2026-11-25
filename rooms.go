package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

type screenings struct {
	db *sql.DB
	library
	mu    sync.Mutex
	rooms map[string]*room
}

type room struct {
	id, name  string
	createdAt time.Time
	voice     voiceCall
	movie     movie
	mu        sync.Mutex
	deleted   bool
	playing   bool
	position  float64
	updated   time.Time
	offset    float64
	revision  uint64
	viewers   map[chan struct{}]string
}

type roomPresence struct {
	Viewers     int      `json:"viewers"` // Number of connected pages for older clients.
	ViewerNames []string `json:"viewerNames"`
}

// Call with rm.mu held. Each signed-in username appears once across all its devices.
func (rm *room) presence() roomPresence {
	seen := make(map[string]bool)
	names := make([]string, 0, len(rm.viewers))
	for _, username := range rm.viewers {
		if !seen[username] {
			seen[username] = true
			names = append(names, username)
		}
	}
	sort.Strings(names)
	return roomPresence{Viewers: len(rm.viewers), ViewerNames: names}
}

type snapshot struct {
	Movie *movie `json:"movie"`
	subtitleInfo
	roomPresence
	Playing  bool    `json:"playing"`
	Position float64 `json:"position"`
	Offset   float64 `json:"offset"`
	Revision uint64  `json:"revision"`
}

func (s *screenings) find(id string) (*room, bool) {
	if !validID.MatchString(id) {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rm, ok := s.rooms[id]
	return rm, ok
}

// Call with rm.mu held. Position is measured at the instant of the snapshot.
func (rm *room) state(now time.Time) snapshot {
	position := rm.position
	if rm.playing {
		position += now.Sub(rm.updated).Seconds()
	}
	return snapshot{Movie: rm.currentMovie(), subtitleInfo: rm.movie.subtitleInfo, Playing: rm.playing, Position: position,
		Offset: rm.offset, Revision: rm.revision, roomPresence: rm.presence()}
}

func (rm *room) notify() {
	for ch := range rm.viewers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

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
	rm.viewers[ch] = currentSession(r).User.Username
	rm.notify()
	rm.mu.Unlock()
	defer func() {
		rm.mu.Lock()
		defer rm.mu.Unlock()
		delete(rm.viewers, ch)
		if len(rm.viewers) == 0 && rm.playing {
			rm.position = rm.state(time.Now()).Position
			rm.playing = false
			rm.revision++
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

type command struct {
	MovieID string   `json:"movieId"`
	Action  string   `json:"action"`
	Value   *float64 `json:"value"`
}

func (rm *room) apply(cmd command, now time.Time) error {
	state := rm.state(now)
	switch cmd.Action {
	case "play":
		if rm.playing {
			return nil
		}
		rm.updated, rm.playing = now, true
	case "pause":
		rm.position, rm.playing = state.Position, false
	case "seek", "offset", "shift", "ended":
		if cmd.Value == nil || math.Abs(*cmd.Value) > 365*24*3600 {
			return inputError{"请输入有效的秒数。"}
		}
		v := *cmd.Value
		switch cmd.Action {
		case "seek":
			if v < 0 {
				return inputError{"播放进度不能为负数。"}
			}
			rm.position, rm.updated = v, now
		case "ended":
			// Ignore an ended event if the other viewer has already sought away.
			if !rm.playing || v <= 0 || state.Position < v-0.6 {
				return nil
			}
			rm.position, rm.playing = v, false
		case "shift":
			rm.offset = math.Round((rm.offset+v)*1000) / 1000
		case "offset":
			rm.offset = v
		}
	default:
		return inputError{"未知的放映操作。"}
	}
	rm.revision++
	rm.notify()
	return nil
}

func (s *screenings) control(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	var cmd command
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048))
	if err := dec.Decode(&cmd); err != nil || !errors.Is(dec.Decode(&struct{}{}), io.EOF) {
		failure(w, inputError{"无效的放映操作。"})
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
		authError(w, http.StatusConflict, "当前影片已变更，请重新操作。")
		return
	}
	err := rm.apply(cmd, time.Now())
	rm.mu.Unlock()
	if err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// A loopback URL cannot be opened on a second device. Offer the active LAN
// addresses while preserving the port the viewer used.
func connection(w http.ResponseWriter, r *http.Request) {
	hosts := []string{}
	interfaces, _ := net.Interfaces()
	for _, device := range interfaces {
		if device.Flags&net.FlagUp == 0 || device.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		addrs, _ := device.Addrs()
		for _, address := range addrs {
			if n, ok := address.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
				hosts = append(hosts, n.IP.String())
			}
		}
	}
	sort.SliceStable(hosts, func(i, j int) bool {
		return net.ParseIP(hosts[i]).IsPrivate() && !net.ParseIP(hosts[j]).IsPrivate()
	})
	jsonResponse(w, http.StatusOK, hosts)
}
