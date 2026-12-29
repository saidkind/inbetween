package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"inbetween/internal/media"
)

func TestRoomPlaybackSurvivesSwitchAndRestart(t *testing.T) {
	dir := t.TempDir()
	db, _ := testAccounts(t, dir)
	l := library{dir: dir}
	first, second := strings.Repeat("a", 32), strings.Repeat("b", 32)
	otherTrack := strings.Repeat("c", 32)
	for _, id := range []string{first, second} {
		path := filepath.Join(dir, id)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeMovie(path, movie{ID: id, VideoName: "movie.mp4", AudioTracks: []media.AudioTrack{{ID: 1}, {ID: 2}}, Tracks: []subtitleTrack{
			{ID: "original", Kind: "vtt"}, {ID: otherTrack, Kind: "ass"},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	open := func() *screenings {
		t.Helper()
		s, err := openScreenings(db, l)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	call := func(handler http.HandlerFunc, roomID string, data any, status int) {
		t.Helper()
		body, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/", bytes.NewReader(body))
		r.SetPathValue("id", roomID)
		w := httptest.NewRecorder()
		handler(w, r)
		checkResponse(t, w, status)
	}
	control := func(id, action string, value float64) {
		t.Helper()
		call(s.control, id, command{MovieID: s.rooms[id].movie.ID, Action: action, Value: &value}, 204)
	}
	choose := func(id, movie string) {
		t.Helper()
		call(s.selectMovie, id, map[string]string{"movieId": movie, "previousMovieId": s.rooms[id].movie.ID}, 200)
	}
	subtitle := func(track string) {
		t.Helper()
		call(s.control, first, command{MovieID: first, Action: "subtitle", SubtitleID: track}, 204)
	}
	check := func(id string, pos, offset float64, track string, resume bool) {
		t.Helper()
		got := s.rooms[id].state(time.Now())
		if got.Playing || got.Position != pos || got.Offset != offset || got.SubtitleID != track || got.Resume != resume {
			t.Fatalf("unexpected restored state for room %s: %+v", id, got)
		}
	}

	// Two rooms showing the same movie, including two different calibrations.
	choose(second, first)
	control(first, "seek", 123.25)
	control(first, "offset", -1.5)
	before := s.rooms[first].state(time.Now())
	call(s.control, first, command{MovieID: first, Action: "audio", AudioID: 3}, 400)
	call(s.control, first, command{MovieID: first, Action: "audio", AudioID: 2}, 204)
	call(s.control, first, command{MovieID: first, Action: "audio", AudioID: 2}, 204)
	if after := s.rooms[first].state(time.Now()); after.AudioID != 2 || after.Revision != before.Revision+1 || after.SeekRevision != before.SeekRevision || after.Position != before.Position {
		t.Fatal(after)
	}
	subtitle(otherTrack)
	check(first, 123.25, 0, otherTrack, false)
	control(first, "shift", 0.5)
	control(second, "seek", 50)
	control(second, "offset", 2)
	s = open()
	check(first, 123.25, 0.5, otherTrack, true)
	check(second, 50, 2, "original", true)
	if s.rooms[first].selectedAudio() != 2 || s.rooms[second].selectedAudio() != 1 {
		t.Fatal("room audio lost on restart or leaked across rooms")
	}
	subtitle("original")
	check(first, 123.25, -1.5, "original", true)

	// A film switch checkpoints the running clock, including time since play.
	control(first, "play", 0)
	s.rooms[first].updated = time.Now().Add(-7 * time.Second)
	choose(first, second)
	check(first, 0, 0, "original", false)
	control(first, "seek", 400)
	control(first, "offset", 5)
	s = open()
	check(first, 400, 5, "original", true)
	choose(first, first)
	saved := s.rooms[first].position
	if saved < 130.25 || saved > 132.25 {
		t.Fatalf("film switch lost running time: %v", saved)
	}
	check(first, saved, -1.5, "original", true)
	if s.rooms[first].selectedAudio() != 2 {
		t.Fatal("movie switch lost audio")
	}
	subtitle(otherTrack)
	check(first, saved, 0.5, otherTrack, true)
	control(first, "restart", 0)
	if !s.rooms[first].playing || s.rooms[first].position != 0 || s.rooms[first].resume {
		t.Fatal("restart should start all viewers at zero")
	}
	call(s.control, first, command{Action: "restart", MovieID: first}, 409)
	control(first, "pause", 0)
	control(first, "seek", 28)
	stale := 4.0
	call(s.control, first, command{Action: "seek", MovieID: first, Connection: "disconnected", Value: &stale}, 409)
	check(first, 28, 0.5, otherTrack, false)
	s = open()
	check(first, 28, 0.5, otherTrack, true)

	// Cleanup also covers history for a film that is not currently selected.
	call(s.deleteMovie, second, nil, 204)
	call(s.deleteRoom, first, nil, 204)
	var count int
	if err := db.QueryRow("SELECT count(*) FROM room_playback WHERE movie_id=? OR room_id=?", second, first).Scan(&count); err != nil || count != 0 {
		t.Fatalf("leftover playback rows: %d, %v", count, err)
	}
	s = open()
	check(second, 50, 2, "original", true)
}

func TestPlaybackCheckpointDoesNotMoveTheClock(t *testing.T) {
	dir := t.TempDir()
	db, _ := testAccounts(t, dir)
	id := strings.Repeat("a", 32)
	path := filepath.Join(dir, id)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMovie(path, movie{ID: id, VideoName: "video.mp4"}); err != nil {
		t.Fatal(err)
	}
	s, err := openScreenings(db, library{dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	rm := s.rooms[id]
	start := time.Unix(1000, 0)
	if err := rm.apply(command{Action: "play"}, start); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 3; i++ {
		now := start.Add(time.Duration(i) * saveInterval)
		if err := rm.savePlayback(db, now); err != nil {
			t.Fatal(err)
		}
		if !rm.playing || rm.updated != start || rm.revision != 1 || rm.position != 0 {
			t.Fatalf("checkpoint changed clock: %+v", rm.playback)
		}
		reopened, err := openScreenings(db, library{dir: dir})
		if err != nil {
			t.Fatal(err)
		}
		got := reopened.rooms[id].state(now)
		if got.Playing || !got.Resume || got.Position != float64(i*10) {
			t.Fatalf("checkpoint %d restored %+v", i, got)
		}
	}
}
