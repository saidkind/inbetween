package server

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestAddSubtitlePublishesConcurrentTracks(t *testing.T) {
	s := &screenings{library: testLibrary(t, t.TempDir()), rooms: make(map[string]*room)}
	id := strings.Repeat("c", 32)
	dir := filepath.Join(s.dir, id)
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMovie(dir, movie{ID: id, VideoName: "clip.mp4"}); err != nil {
		t.Fatal(err)
	}

	post := func(name, content string) int {
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, _ := form.CreateFormFile("subtitle", name)
		part.Write([]byte(content))
		form.Close()
		r := httptest.NewRequest("POST", "/api/movies/"+id+"/subtitles", &body)
		r.SetPathValue("id", id)
		r.Header.Set("Content-Type", form.FormDataContentType())
		w := httptest.NewRecorder()
		s.addSubtitle(w, r)
		return w.Code
	}

	if code := post("bad.srt", "invalid"); code != http.StatusBadRequest {
		t.Fatalf("invalid subtitle: status %d", code)
	}
	if m, err := readMovie(dir); err != nil || m.SubtitleName != "" {
		t.Fatalf("failed attachment changed metadata: %+v, %v", m, err)
	}
	type result struct {
		name string
		code int
	}
	done := make(chan result, 2)
	for _, name := range []string{"first.srt", "second.srt"} {
		go func(name string) {
			done <- result{name, post(name, "1\n00:00:01,000 --> 00:00:02,000\n"+name)}
		}(name)
	}

	for i := 0; i < 2; i++ {
		got := <-done
		if got.code != http.StatusCreated {
			t.Fatalf("unexpected attachment response: %+v", got)
		}
	}
	m, err := readMovie(dir)
	if err != nil || len(m.Tracks) != 2 || m.SubtitleName != m.Tracks[0].Name || m.SubtitleKind != "vtt" {
		t.Fatalf("published tracks: %+v, error %v", m, err)
	}
	for _, track := range m.Tracks {
		req := httptest.NewRequest("GET", "/", nil)
		req.SetPathValue("id", id)
		req.SetPathValue("track", track.ID)
		w := httptest.NewRecorder()
		s.subtitleFile(w, req)
		if w.Code != 200 || !strings.Contains(w.Body.String(), track.Name) {
			t.Fatal("wrong subtitle content", track.Name)
		}
	}
	// Retrying the same upload is safe; an edited file with the same name is a new option.
	first := m.Tracks[0].Name
	if post(first, "1\n00:00:01,000 --> 00:00:02,000\n"+first) != 201 || post(first, "1\n00:00:01,000 --> 00:00:02,000\nrevision") != 201 {
		t.Fatal("retry or revised upload failed")
	}
	staging, err := filepath.Glob(filepath.Join(dir, ".subtitle-*"))
	if err != nil || len(staging) != 0 {
		t.Fatalf("staging after upload: %v, %v", staging, err)
	}
	// A fresh library reader must see the persisted attachment.
	reopened, err := library{dir: s.dir}.movies()
	if err != nil || len(reopened) != 1 || reopened[0].subtitleInfo != m.subtitleInfo || len(reopened[0].Tracks) != 3 || reopened[0].Tracks[1] != m.Tracks[1] {
		t.Fatal("attachment missing after restart")
	}
}

func TestSwitchSubtitleKeepsPlaybackAndRejectsStaleCalibration(t *testing.T) {
	dir := t.TempDir()
	db, _ := testAccounts(t, dir)
	id := strings.Repeat("a", 32)
	path := filepath.Join(dir, id)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	tracks := []subtitleTrack{{ID: "original", Name: "Original.srt", Kind: "vtt"}, {ID: strings.Repeat("b", 32), Name: "Other.ass", Kind: "ass"}}
	if err := writeMovie(path, movie{ID: id, Tracks: tracks}); err != nil {
		t.Fatal(err)
	}
	s, err := openScreenings(db, library{dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	room := s.rooms[id]
	room.position, room.offset, room.playing, room.updated = 17, 2, true, time.Now()
	post := func(cmd command, want int) {
		t.Helper()
		cmd.MovieID = id
		b, err := json.Marshal(cmd)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/", bytes.NewReader(b))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		s.control(w, r)
		checkResponse(t, w, want)
	}
	post(command{Action: "subtitle", SubtitleID: "wrong"}, 400)
	post(command{Action: "subtitle", SubtitleID: tracks[1].ID}, 204)
	shift := 0.5
	post(command{Action: "shift", Value: &shift, SubtitleID: "original"}, 409)
	state := room.state(time.Now())
	if !state.Playing || state.Position < 17 || state.SubtitleID != tracks[1].ID || state.Offset != 0 || state.SubtitleName != "Other.ass" {
		t.Fatalf("wrong playback snapshot after switching: %+v", state)
	}
	reopened, err := openScreenings(db, library{dir: dir})
	if err != nil || reopened.rooms[id].info().SubtitleID != tracks[1].ID {
		t.Fatal("lost selection on restart", err)
	}
}
