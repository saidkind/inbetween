package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func watchRoom(t *testing.T) (*screenings, *room) {
	t.Helper()
	dir := t.TempDir()
	db, _ := testAccounts(t, dir)
	id := strings.Repeat("a", 32)
	path := filepath.Join(dir, id)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMovie(path, movie{ID: id, VideoName: "demo.mp4"}); err != nil {
		t.Fatal(err)
	}
	s, err := openScreenings(db, library{dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	rm := s.rooms[id]
	rm.connections = map[string]*participant{"a": {name: "A"}, "b": {name: "B"}}
	for _, p := range rm.connections {
		rm.viewers[make(chan struct{}, 1)] = p.name
	}
	t.Cleanup(func() {
		rm.mu.Lock()
		defer rm.mu.Unlock()
		rm.deleted = true
		if rm.saveTimer != nil {
			rm.saveTimer.Stop()
		}
	})
	return s, rm
}

func sample(state string, pos, ahead float64) Reading {
	return Reading{State: state, Position: pos, Ahead: ahead, Duration: 600, Rate: 1, Route: "server", Stream: "off"}
}

func TestWatchWaitOnceAndRecoverWithoutRewinding(t *testing.T) {
	s, rm := watchRoom(t)
	start := time.Now()
	rm.playback = playback{playing: true, updated: start, position: 40}
	rm.watch.waitEnabled = true
	a, b := rm.connections["a"], rm.connections["b"]
	a.record(sample("playing", 40, 100), start)
	b.record(sample("playing", 40, 2), start)
	report := func(after int, state string) {
		now := start.Add(time.Duration(after) * time.Second)
		b.record(sample(state, 41, 0), now)
		s.advanceWatch(rm, now)
	}
	report(1, "buffering")
	report(2, "playing")
	report(3, "buffering")
	a.record(sample("playing", 45, 90), start.Add(5*time.Second))
	report(5, "buffering")
	if !rm.playing {
		t.Fatal("brief network jitter paused playback")
	}
	report(6, "buffering")
	if rm.playing || rm.position != 46 || rm.watch.phase != "buffer" || rm.watch.waitingFor != "B" || rm.revision != 1 {
		t.Fatalf("automatic pause: %+v, %+v", rm.playback, rm.watch)
	}
	now := start.Add(7 * time.Second)
	rm.connections["late"] = &participant{name: "C"}
	a.record(sample("paused", 46, 80), now)
	b.record(sample("paused", 43, 9), now)
	s.advanceWatch(rm, now)
	if !rm.watch.deadline.IsZero() {
		t.Fatal("countdown started below 10 seconds")
	}
	b.record(sample("paused", 43, 10), now)
	s.advanceWatch(rm, now)
	if rm.watchView(now).Countdown != 3 {
		t.Fatal("missing countdown")
	}
	now = now.Add(time.Second)
	b.record(sample("loading", 43, 0), now)
	s.advanceWatch(rm, now)
	if !rm.watch.deadline.IsZero() {
		t.Fatal("a renewed stall must cancel the countdown")
	}
	b.record(sample("paused", 43, 10), now)
	s.advanceWatch(rm, now)
	now = now.Add(countdown)
	a.record(sample("paused", 46, 80), now)
	b.record(sample("paused", 43, 10), now)
	for i := 0; i < 4; i++ {
		s.advanceWatch(rm, now)
	}
	if !rm.playing || rm.revision != 2 || rm.seekRevision != 0 || rm.watch.phase != "" {
		t.Fatalf("expected one resume, got %+v", rm.playback)
	}
	if state := rm.state(now); state.Hold != 3 || state.Position != 46 || rm.positionAt(now.Add(4*time.Second)) != 47 {
		t.Fatalf("the fast viewer must wait while the slow one catches up: %+v", state)
	}
	// No new automatic pause until this tab has actually played again.
	report(12, "buffering")
	report(16, "buffering")
	if !rm.playing || rm.revision != 2 {
		t.Fatal("resumed into a pause loop")
	}
}

func TestWatchReadyAndSettings(t *testing.T) {
	s, rm := watchRoom(t)
	now := time.Now()
	one := 1.0
	if rm.watch.readyEnabled || rm.watch.waitEnabled {
		t.Fatal("gates must be opt-in")
	}
	for _, action := range []string{"waitEnabled", "readyEnabled"} {
		if err := s.watchCommand(rm, command{Action: action, Value: &one}, "A"); err != nil {
			t.Fatal(err)
		}
	}
	a, b := rm.connections["a"], rm.connections["b"]
	a.record(sample("paused", 595, 5), now)
	b.record(sample("paused", 595, 5), now)
	rm.position = 595
	cmd := command{Action: "ready", Round: rm.watch.round}
	if err := s.watchCommand(rm, cmd, "A"); err != nil {
		t.Fatal(err)
	}
	if !rm.watch.deadline.IsZero() {
		t.Fatal("one viewer must not start the room")
	}
	if err := s.watchCommand(rm, cmd, "B"); err != nil {
		t.Fatal(err)
	}
	if rm.watch.deadline.IsZero() {
		t.Fatal("buffer to end should be sufficient")
	}
	if err := s.watchCommand(rm, command{Action: "unready", Round: rm.watch.round}, "B"); err != nil {
		t.Fatal(err)
	}
	s.advanceWatch(rm, now.Add(4*time.Second))
	if rm.playing || !rm.watch.deadline.IsZero() {
		t.Fatal("cancelled opening auto-started")
	}
	if err := s.watchCommand(rm, cmd, "B"); err != nil {
		t.Fatal(err)
	}
	s.advanceWatch(rm, now.Add(6*time.Second))
	if rm.playing || !rm.watch.deadline.IsZero() {
		t.Fatal("expired reports must not start playback")
	}
	if rm.watchView(now.Add(6 * time.Second)).People[0].Reading != nil {
		t.Fatal("stale readings must be hidden")
	}
	reopened, err := openScreenings(s.db, s.library)
	if err != nil {
		t.Fatal(err)
	}
	fresh := reopened.rooms[rm.id]
	if !fresh.watch.readyEnabled || !fresh.watch.waitEnabled || fresh.playing || fresh.watch.phase != "" || fresh.needsReady() {
		t.Fatal("retain preferences only, without old countdowns")
	}
	rm.resetWatch(false)
	if err := s.watchCommand(rm, cmd, "B"); err == nil {
		t.Fatal("accepted obsolete ready click")
	}
}

func TestWaitCancellationAndDuplicateSessions(t *testing.T) {
	s, rm := watchRoom(t)
	now := time.Now()
	a, b := rm.connections["a"], rm.connections["b"]
	rm.watch.waitEnabled = true
	rm.playback = playback{playing: true, position: 10, updated: now}
	dup := &participant{name: "B"}
	rm.connections["dup"] = dup
	dup.record(sample("playing", 10, 1), now)
	dup.record(sample("buffering", 10, 0), now.Add(time.Second))
	now = now.Add(4 * time.Second)
	dup.record(sample("buffering", 10, 0), now)
	b.record(sample("playing", 14, 30), now)
	s.advanceWatch(rm, now)
	if !rm.playing || len(rm.watchView(now).People) != 2 {
		t.Fatal("a duplicate tab paused the room or appeared twice")
	}
	delete(rm.connections, "dup")
	s.viewerLeft(rm, dup, now)
	if !rm.playing {
		t.Fatal("closing a duplicate tab paused playback")
	}

	for _, action := range []string{"pause", "seek"} {
		rm.playing = false
		rm.watch.phase = "buffer"
		rm.watch.deadline = now.Add(time.Second)
		a.record(sample("paused", 14, 50), now)
		b.record(sample("paused", 14, 10), now)
		val := 20.0
		body, _ := json.Marshal(command{MovieID: rm.movie.ID, Action: action, Value: &val})
		r := httptest.NewRequest("POST", "/", bytes.NewReader(body))
		r.SetPathValue("id", rm.id)
		rec := httptest.NewRecorder()
		s.control(rec, r)
		checkResponse(t, rec, 204)
		s.advanceWatch(rm, now.Add(2*time.Second))
		if rm.playing || rm.watch.phase != "" || !rm.watch.deadline.IsZero() {
			t.Fatalf("%s did not cancel recovery", action)
		}
	}
	rm.watch.phase = "buffer"
	rm.watch.members = map[string]bool{"A": true, "B": true}
	rm.watch.deadline = now.Add(time.Second)
	delete(rm.connections, "b")
	s.viewerLeft(rm, b, now)
	rm.connections["reconnected"] = &participant{name: "B"}
	s.advanceWatch(rm, now.Add(4*time.Second))
	if rm.playing || rm.watch.phase != "offline" || !rm.watch.deadline.IsZero() {
		t.Fatal("disconnect revived old recovery")
	}
	rm.setMovie(movie{ID: "new"}, playback{})
	if rm.watch.phase != "" || rm.watch.waitingFor != "" {
		t.Fatal("new film inherited an old wait")
	}
}
