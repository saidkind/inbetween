package server

import (
	"log"
	"math"
	"net/http"
	"sort"
	"time"

	"inbetween/internal/auth"
	"inbetween/internal/httpx"
)

const (
	stallDelay     = 3 * time.Second
	countdown      = 3 * time.Second
	reportLifetime = 5 * time.Second
	minAhead       = 10
)

// Reports describe the media element only. They never set the room clock.
type watchReport struct {
	Connection string  `json:"connection"`
	MovieID    string  `json:"movieId"`
	Round      uint64  `json:"round"`
	Queued     float64 `json:"queued,omitempty"`
	Limit      int     `json:"limit,omitempty"`
	Reading
}

type Reading struct {
	Quality  string   `json:"quality,omitempty"`
	State    string   `json:"state"`
	Position float64  `json:"position"`
	Duration float64  `json:"duration"`
	Ahead    float64  `json:"ahead"`
	Rate     float64  `json:"rate"`
	Speed    *float64 `json:"speed"`
	Route    string   `json:"route"`
	Stream   string   `json:"stream"`
}

type participant struct {
	name    string
	reading Reading
	seen    time.Time
	stalled time.Time
	joined  bool
}

type watchSession struct {
	waitEnabled  bool
	readyEnabled bool
	started      bool
	round        uint64
	ready        map[string]bool
	members      map[string]bool
	phase        string
	waitingFor   string
	deadline     time.Time
}

type viewerReading struct {
	Participating bool   `json:"participating"`
	StallSeconds  int    `json:"stallSeconds,omitempty"`
	Username      string `json:"username"`
	Ready         bool   `json:"ready"`
	*Reading
}

type watchView struct {
	Round        uint64          `json:"round"`
	WaitEnabled  bool            `json:"waitEnabled"`
	ReadyEnabled bool            `json:"readyEnabled"`
	Phase        string          `json:"phase"`
	WaitingFor   string          `json:"waitingFor"`
	Countdown    int             `json:"countdown"`
	People       []viewerReading `json:"people"`
}

func (p *participant) fresh(now time.Time) bool {
	return !p.seen.IsZero() && now.Sub(p.seen) < reportLifetime
}

func (r Reading) prepared() bool {
	return r.State == "paused" && r.Duration > r.Position &&
		r.Ahead+0.05 >= math.Min(minAhead, r.Duration-r.Position)
}

func (p *participant) record(r Reading, now time.Time) {
	if !p.fresh(now) {
		p.stalled = time.Time{}
		p.joined = false
	}
	if r.State == "playing" {
		p.joined = true
	}
	if r.State != "buffering" || !p.joined {
		p.stalled = time.Time{}
	} else if p.stalled.IsZero() {
		p.stalled = now
	}
	p.reading, p.seen = r, now
}

// Multiple tabs of one account count once. Prefer the tab actually playing
// over an autoplay-blocked, suspended or loading copy in the background.
func (p *participant) priority(now time.Time) int {
	switch {
	case !p.fresh(now):
		return 0
	case p.reading.State == "playing" || p.reading.prepared():
		return 4
	case p.reading.State == "paused":
		return 3
	case p.reading.State == "buffering" && p.joined:
		return 2
	default:
		return 1
	}
}

func (rm *room) participants(now time.Time) map[string]*participant {
	people := make(map[string]*participant)
	for _, p := range rm.connections {
		prev := people[p.name]
		if prev == nil || p.priority(now) > prev.priority(now) ||
			(p.priority(now) == prev.priority(now) && p.seen.After(prev.seen)) {
			people[p.name] = p
		}
	}
	return people
}

func (rm *room) needsReady() bool {
	return rm.watch.readyEnabled && !rm.watch.started && !rm.playing && rm.movie.ID != "" &&
		rm.watch.phase == "" && len(rm.presence().ViewerNames) > 1
}

func (rm *room) watchView(now time.Time) watchView {
	session := rm.watch
	view := watchView{Round: session.round, WaitEnabled: session.waitEnabled, ReadyEnabled: session.readyEnabled,
		Phase: session.phase, WaitingFor: session.waitingFor, People: []viewerReading{}}
	if rm.needsReady() {
		view.Phase = "ready"
	}
	if !session.deadline.IsZero() {
		view.Countdown = max(1, int(math.Ceil(session.deadline.Sub(now).Seconds())))
	}
	for name, p := range rm.participants(now) {
		person := viewerReading{Username: name, Ready: session.ready[name], Participating: session.phase != "buffer" || session.members[name]}
		if p.fresh(now) {
			r := p.reading
			if r.State == "playing" {
				advance := now.Sub(p.seen).Seconds() * r.Rate
				r.Position = min(r.Duration, r.Position+advance)
				r.Ahead = max(0, r.Ahead-advance)
			}
			if !p.stalled.IsZero() {
				person.StallSeconds = int(p.seen.Sub(p.stalled).Seconds())
			}
			person.Reading = &r
		}
		view.People = append(view.People, person)
	}
	sort.Slice(view.People, func(i, j int) bool { return view.People[i].Username < view.People[j].Username })
	return view
}

// Start a new round on every change of intent. Delayed reports and ready
// clicks from a previous round cannot resume a manually paused movie.
func (rm *room) resetWatch(started bool) {
	w := &rm.watch
	w.round++
	w.started, w.ready, w.members = started, nil, nil
	w.phase, w.waitingFor, w.deadline = "", "", time.Time{}
	for _, p := range rm.connections {
		*p = participant{name: p.name}
	}
}

func (s *screenings) viewerLeft(rm *room, leaving *participant, now time.Time) {
	if rm.deleted {
		return
	}
	name := leaving.name
	for _, p := range rm.connections {
		if p.name == name {
			return
		}
	}
	if len(rm.connections) == 0 {
		rm.resetWatch(false)
	} else if rm.playing && rm.watch.waitEnabled && leaving.joined {
		if s.autoPlayback(rm, false, now, 0) {
			rm.watch.phase, rm.watch.waitingFor = "offline", name
		}
	} else if (rm.watch.phase == "buffer" && rm.watch.members[name]) || len(rm.watch.ready) > 0 {
		rm.resetWatch(true)
		rm.watch.phase, rm.watch.waitingFor = "offline", name
	}
}

// Called under rm.mu from the SSE tick and from fresh client reports. Only
// this server transitions from a countdown to playback, once for all tabs.
func (s *screenings) advanceWatch(rm *room, now time.Time) {
	w := &rm.watch
	if rm.deleted || rm.movie.ID == "" {
		return
	}
	if rm.playing {
		if !w.waitEnabled {
			return
		}
		participants := rm.participants(now)
		// Freeze the active group for this wait. An unjoined viewer or
		// a late arrival must not block recovery for everyone else.
		members := make(map[string]bool)
		var stalled string
		for name, p := range participants {
			if !p.fresh(now) || !p.joined || p.reading.State == "blocked" || p.reading.State == "error" {
				continue
			}
			members[name] = true
			if !p.stalled.IsZero() && p.seen.Sub(p.stalled) >= stallDelay {
				stalled = name
			}
		}
		if len(members) > 1 && stalled != "" && s.autoPlayback(rm, false, now, 0) {
			w.phase, w.waitingFor, w.members = "buffer", stalled, members
		}
		return
	}
	readyStart := rm.needsReady()
	if w.phase != "buffer" && !readyStart {
		return
	}
	people := rm.participants(now)
	all := len(people) >= 2
	var lag float64
	for name, p := range people {
		if !readyStart && !w.members[name] {
			continue
		}
		if !p.fresh(now) || !p.reading.prepared() || (readyStart && !w.ready[name]) {
			all = false
			break
		}
		if w.phase == "buffer" {
			lag = max(lag, rm.position-p.reading.Position)
		}
	}
	if !all {
		if !w.deadline.IsZero() {
			w.deadline = time.Time{}
			rm.notify()
		}
	} else if w.deadline.IsZero() {
		w.deadline = now.Add(countdown)
		rm.notify()
	} else if !now.Before(w.deadline) {
		// No client rewinds. Give a stalled viewer time to finish the
		// gap before the common clock starts moving again.
		if lag < 0.3 {
			lag = 0
		}
		s.autoPlayback(rm, true, now, time.Duration(min(lag, minAhead)*float64(time.Second)))
	}
}

func (s *screenings) autoPlayback(rm *room, play bool, now time.Time, hold time.Duration) bool {
	before := rm.playback
	rm.position, rm.updated = rm.positionAt(now), now.Add(hold)
	rm.playing, rm.resume = play, false
	rm.revision++
	if err := rm.savePlayback(s.db, now); err != nil {
		rm.playback = before
		log.Printf("save automatic playback in room %s: %v", rm.id, err)
		return false
	}
	rm.resetWatch(true)
	s.scheduleSave(rm)
	rm.notify()
	return true
}

func (s *screenings) reportWatch(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	var input watchReport
	if !httpx.ReadJSON(w, r, &input, "请检查播放状态。") {
		return
	}
	if len(input.Quality) > 32 || input.Position < 0 || input.Duration < 0 || input.Duration > 365*24*3600 ||
		input.Position > input.Duration+1 || input.Ahead < 0 || input.Ahead > input.Duration+1 ||
		input.Rate < 0.5 || input.Rate > 2 || (input.Speed != nil && *input.Speed < 0) {
		httpx.Error(w, 400, "播放状态无效。")
		return
	}
	switch input.State {
	case "playing", "buffering", "paused", "loading", "blocked", "error", "ended", "aligning":
	default:
		httpx.Error(w, 400, "播放状态无效。")
		return
	}
	rm.mu.Lock()
	p := rm.connections[input.Connection]
	if rm.deleted || p == nil || p.name != auth.CurrentUser(r).Username || input.MovieID == "" ||
		input.MovieID != rm.movie.ID || input.Round != rm.watch.round {
		rm.mu.Unlock()
		httpx.Error(w, 409, "房间状态已更新。")
		return
	}
	now := time.Now()
	p.record(input.Reading, now)
	s.advanceWatch(rm, now)
	rm.mu.Unlock()
	s.traffic.note(input.Connection, input, now, w.Header())
	w.WriteHeader(http.StatusNoContent)
}

func (s *screenings) watchCommand(rm *room, cmd command, username string) error {
	w := &rm.watch
	switch cmd.Action {
	case "waitEnabled", "readyEnabled":
		if cmd.Value == nil || (*cmd.Value != 0 && *cmd.Value != 1) {
			return httpx.InputError("请检查观影设置。")
		}
		wait, ready := w.waitEnabled, w.readyEnabled
		if cmd.Action == "waitEnabled" {
			wait = *cmd.Value == 1
		} else {
			ready = *cmd.Value == 1
		}
		if _, err := s.db.Exec("UPDATE screening_rooms SET wait_enabled=?,ready_enabled=? WHERE id=?", wait, ready, rm.id); err != nil {
			return err
		}
		if w.waitEnabled && !wait && w.phase == "buffer" {
			rm.resetWatch(true)
		} else if ready != w.readyEnabled && !rm.playing && w.phase == "" {
			rm.resetWatch(false)
		}
		w.waitEnabled, w.readyEnabled = wait, ready
	case "ready", "unready":
		if !rm.needsReady() || cmd.Round != w.round {
			return httpx.Problem{Status: 409, Message: "开场状态已更新。"}
		}
		if w.ready == nil {
			w.ready = make(map[string]bool)
		}
		if cmd.Action == "unready" {
			delete(w.ready, username)
			w.deadline = time.Time{}
		} else {
			w.ready[username] = true
		}
		s.advanceWatch(rm, time.Now())
	}
	rm.notify()
	return nil
}
