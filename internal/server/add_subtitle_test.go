package server

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddSubtitlePublishesOneCompleteTrack(t *testing.T) {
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
	var winner string
	var conflicts int
	for i := 0; i < 2; i++ {
		got := <-done
		switch got.code {
		case http.StatusCreated:
			winner = got.name
		case http.StatusConflict:
			conflicts++
		default:
			t.Fatalf("unexpected attachment response: %+v", got)
		}
	}
	m, err := readMovie(dir)
	if err != nil || conflicts != 1 || winner == "" || m.SubtitleName != winner || m.SubtitleKind != "vtt" {
		t.Fatalf("winning attachment %q, conflicts %d, movie %+v, error %v", winner, conflicts, m, err)
	}
	track, err := os.ReadFile(filepath.Join(dir, "subtitles.vtt"))
	if err != nil || !strings.Contains(string(track), winner) {
		t.Fatalf("wrong track published: %q, error %v", track, err)
	}
	staging, err := filepath.Glob(filepath.Join(dir, ".subtitle-*"))
	if err != nil || len(staging) != 0 {
		t.Fatalf("staging after upload: %v, %v", staging, err)
	}
	// A fresh library reader must see the persisted attachment.
	reopened, err := library{dir: s.dir}.movies()
	if err != nil || len(reopened) != 1 || reopened[0].subtitleInfo != m.subtitleInfo {
		t.Fatal("attachment missing after restart")
	}
}
