package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDelegatedCatalogManagement(t *testing.T) {
	dir := t.TempDir()
	db, err := openAccounts(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.db.Close()
	library := library{dir}
	film := strings.Repeat("a", 32)
	path := filepath.Join(dir, film)
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err = writeMovie(path, movie{ID: film, VideoName: "film.mp4", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"video.mp4", "subtitles.vtt"} {
		if err = os.WriteFile(filepath.Join(path, name), []byte("test"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h, err := appHandler(db, library, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	request := accountRequest(t, h)
	call := func(method, path string, body any, c *http.Cookie, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := request(method, path, body, c, nil)
		checkResponse(t, w, code)
		return w
	}
	login := func(name string, root bool) (*http.Cookie, string) {
		t.Helper()
		c := credentials{name, "test-password"}
		u, err := db.create(c, root)
		if err != nil {
			t.Fatal(err)
		}
		return call("POST", "/api/auth/login", c, nil, 200).Result().Cookies()[0], "/api/admin/users/" + strconv.FormatInt(u.ID, 10)
	}
	owner, ownerPath := login("owner", true)
	manager, managerPath := login("manager", false)
	viewer, viewerPath := login("viewer", false)
	grant := map[string]string{"role": "manager"}
	demote := map[string]string{"role": "user"}
	rooms := "/api/rooms/"
	movies := "/api/movies/"
	for _, endpoint := range []string{rooms + film, movies + film} {
		call("DELETE", endpoint, nil, nil, 401)
		call("DELETE", endpoint, nil, viewer, 403)
	}
	call("PUT", managerPath+"/role", grant, nil, 401)
	call("PUT", managerPath+"/role", grant, viewer, 403)
	call("PUT", ownerPath+"/role", demote, owner, 403)
	call("PUT", managerPath+"/role", map[string]string{"role": "admin"}, owner, 400)
	call("PUT", managerPath+"/role", grant, owner, 204)
	if !strings.Contains(call("GET", "/api/auth/me", nil, manager, 200).Body.String(), `"role":"manager"`) {
		t.Fatal("promotion missing from existing session")
	}
	call("POST", "/api/admin/users", credentials{"new", "test-password"}, manager, 201)
	call("PUT", viewerPath+"/role", grant, manager, 403)
	for _, target := range []string{managerPath, ownerPath} {
		call("PUT", target+"/status", map[string]bool{"disabled": true}, manager, 403)
		call("PUT", target+"/password", map[string]string{"newPassword": "changed-password"}, manager, 403)
	}

	createRoom := func() string {
		t.Helper()
		var room roomInfo
		w := call("POST", "/api/rooms", map[string]string{"name": "room", "movieId": film}, viewer, 201)
		if err := json.Unmarshal(w.Body.Bytes(), &room); err != nil {
			t.Fatal(err)
		}
		return room.ID
	}
	other := createRoom()
	removed := createRoom()
	call("DELETE", rooms+removed, nil, manager, 204)
	call("GET", rooms+removed, nil, viewer, 404)
	call("GET", movies+film+"/video", nil, viewer, 200)
	for _, roomID := range []string{film, other} {
		call("POST", rooms+roomID+"/control", map[string]string{"movieId": film, "action": "play"}, viewer, 204)
	}
	call("DELETE", movies+film, nil, manager, 204)
	call("DELETE", movies+film, nil, manager, 404)
	for _, suffix := range []string{"/video", "/subtitles"} {
		call("GET", movies+film+suffix, nil, viewer, 404)
	}
	if _, err = os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("media directory survived deletion")
	}
	for _, roomID := range []string{film, other} {
		var room roomInfo
		if err = json.Unmarshal(call("GET", rooms+roomID, nil, viewer, 200).Body.Bytes(), &room); err != nil || room.Movie != nil || room.Playing {
			t.Fatal("room still has deleted movie", room, err)
		}
	}
	reopened, err := openScreenings(db.db, library)
	if err != nil || len(reopened.rooms) != 2 || reopened.rooms[other].movie.ID != "" {
		t.Fatal("catalog after restart", err)
	}
	call("PUT", managerPath+"/role", demote, owner, 204)
	call("DELETE", rooms+other, nil, manager, 403)
	call("GET", "/api/admin/users", nil, manager, 403)
	call("DELETE", rooms+other, nil, owner, 204)
}

func TestRecoverInterruptedMovieDeletion(t *testing.T) {
	dir := t.TempDir()
	auth, err := openAccounts(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer auth.db.Close()
	l := library{dir}
	id := strings.Repeat("c", 32)
	if err := os.Mkdir(filepath.Join(dir, id), 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMovie(filepath.Join(dir, id), movie{ID: id, VideoName: "test.mp4", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := openScreenings(auth.db, l); err != nil {
		t.Fatal(err)
	}
	pending := filepath.Join(dir, deletingPrefix+id)
	if err := os.Rename(filepath.Join(dir, id), pending); err != nil {
		t.Fatal(err)
	}
	s, err := openScreenings(auth.db, l)
	if err != nil {
		t.Fatal(err)
	}
	if s.rooms[id].movie.ID != "" {
		t.Fatal("dangling room reference")
	}
	if _, err = os.Stat(pending); !os.IsNotExist(err) {
		t.Fatal("pending media not reclaimed")
	}
}
