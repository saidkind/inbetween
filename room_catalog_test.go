package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRoomPresenceCountsEachAccountOnce(t *testing.T) {
	first, second, friend := make(chan struct{}), make(chan struct{}), make(chan struct{})
	rm := &room{viewers: map[chan struct{}]string{first: "b", second: "b", friend: "a"}}
	check := func(pages int, names []string) {
		t.Helper()
		for _, p := range []roomPresence{rm.info().roomPresence, rm.state(time.Now()).roomPresence} {
			if p.Viewers != pages || p.ViewerNames == nil || !slices.Equal(p.ViewerNames, names) {
				t.Fatalf("got %+v, want %d pages and viewers %v", p, pages, names)
			}
		}
	}
	check(3, []string{"a", "b"})
	delete(rm.viewers, first)
	check(2, []string{"a", "b"})
	delete(rm.viewers, second)
	check(1, []string{"a"})
	delete(rm.viewers, friend)
	check(0, []string{})
}

func TestRoomCatalogSeparatesFilmsFromRooms(t *testing.T) {
	dir := t.TempDir()
	a, err := openAccounts(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	l := library{dir}
	addMovie := func(id string) {
		t.Helper()
		path := filepath.Join(dir, id)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeMovie(path, movie{ID: id, VideoName: "clip.mp4", CreatedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	legacy := strings.Repeat("a", 32)
	addMovie(legacy)
	s, err := openScreenings(a.db, l)
	if err != nil {
		t.Fatal(err)
	}
	if rm, ok := s.find(legacy); !ok || rm.name != "1 号放映室" {
		t.Fatal("legacy room missing its invitation or independent name")
	}
	film := strings.Repeat("b", 32)
	addMovie(film)
	request := func(h http.HandlerFunc, id string, data any, status int) *httptest.ResponseRecorder {
		t.Helper()
		b, _ := json.Marshal(data)
		r := httptest.NewRequest("POST", "/", bytes.NewReader(b))
		r.SetPathValue("id", id)
		w := httptest.NewRecorder()
		h(w, r)
		if w.Code != status {
			t.Fatalf("status %d: %s", w.Code, w.Body.String())
		}
		return w
	}
	newRoom := func(name, movieID string) roomInfo {
		w := request(s.createRoom, "", map[string]string{"name": name, "movieId": movieID}, 201)
		var info roomInfo
		if err := json.Unmarshal(w.Body.Bytes(), &info); err != nil {
			t.Fatal(err)
		}
		return info
	}
	one := newRoom("第一间", "")
	two := newRoom("第二间", film)
	if one.Movie != nil || two.Movie.ID != film || one.ID == two.ID || two.ID == film {
		t.Fatal("invalid room identities")
	}
	request(s.selectMovie, one.ID, map[string]string{"movieId": film}, 200)
	request(s.control, one.ID, command{Action: "play", MovieID: film}, 204)
	value := 2.5
	request(s.control, one.ID, command{Action: "offset", Value: &value, MovieID: film}, 204)
	rm1, _ := s.find(one.ID)
	rm2, _ := s.find(two.ID)
	if !rm1.playing || rm1.offset != value || rm2.playing || rm2.offset != 0 || &rm1.voice == &rm2.voice {
		t.Fatal("cross-room state")
	}
	request(s.selectMovie, one.ID, map[string]string{"movieId": legacy}, 409)
	request(s.selectMovie, one.ID, map[string]string{"movieId": legacy, "previousMovieId": film}, 200)
	request(s.control, one.ID, command{Action: "play", MovieID: film}, 409)
	if rm1.playing || rm1.position != 0 || rm1.offset != 0 || rm2.movie.ID != film {
		t.Fatal("film switch changed incorrect state")
	}
	reopened, err := openScreenings(a.db, l)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.rooms) != 3 || reopened.rooms[one.ID].movie.ID != legacy || reopened.rooms[two.ID].name != "第二间" {
		t.Fatal("persistent room catalog mismatch")
	}
	if _, ok := reopened.find(film); ok {
		t.Fatal("film upload implicitly created a room on restart")
	}
}

func TestMigrateImportedRoomNamesAfterFilmChange(t *testing.T) {
	dir := t.TempDir()
	auth, err := openAccounts(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer auth.db.Close()
	first := strings.Repeat("a", 32)
	second := strings.Repeat("b", 32)
	custom := strings.Repeat("c", 32)
	when := time.UnixMilli(123456)
	for id, filename := range map[string]string{first: "Original.1080p.mp4", second: "Next.mp4"} {
		path := filepath.Join(dir, id)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := writeMovie(path, movie{ID: id, VideoName: filename, CreatedAt: when}); err != nil {
			t.Fatal(err)
		}
	}
	_, err = auth.db.Exec(`CREATE TABLE screening_rooms(id TEXT PRIMARY KEY, name TEXT NOT NULL, movie_id TEXT NOT NULL, created_at INTEGER NOT NULL)`)
	if err != nil {
		t.Fatal(err)
	}
	_, err = auth.db.Exec(`INSERT INTO screening_rooms VALUES(?,?,?,?), (?,?,?,?)`,
		first, "Original.1080p", second, when.UnixMilli(), custom, "Original.1080p", second, when.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		s, err := openScreenings(auth.db, library{dir})
		if err != nil {
			t.Fatal(err)
		}
		if len(s.rooms) != 2 || s.rooms[first].name != "1 号放映室" || s.rooms[first].movie.ID != second || s.rooms[custom].name != "Original.1080p" {
			t.Fatal("import must rename only the original automatic room and keep the selected film")
		}
	}
}
