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

	"github.com/gorilla/websocket"

	"inbetween/internal/auth"
)

type accountRequester func(method, path string, body any, cookie *http.Cookie, headers map[string]string) *httptest.ResponseRecorder

func accountRequest(t *testing.T, h http.Handler) accountRequester {
	return func(method, path string, body any, cookie *http.Cookie, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(method, path, bytes.NewReader(data))
		r.Host = "localhost"
		if cookie != nil {
			r.AddCookie(cookie)
		}
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
}

func checkResponse(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("status %d, want %d: %s", w.Code, want, w.Body.String())
	}
}

func TestAuthenticatedRoutesAndSessions(t *testing.T) {
	dir, web := t.TempDir(), t.TempDir()
	db, accounts := testAccounts(t, dir)
	admin := credentials{"owner", "owner-password"}
	member := credentials{"观众", "viewer-password"}
	if _, err := accounts.Bootstrap(admin.Username, admin.Password); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.Bootstrap(member.Username, member.Password); err == nil {
		t.Fatal("bootstrapped twice")
	}
	id := strings.Repeat("a", 32)
	movieDir := filepath.Join(dir, id)
	if err := os.Mkdir(movieDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMovie(movieDir, movie{ID: id, VideoName: "film.mp4"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(movieDir, "video.mp4"), []byte("video-data"), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(db, accounts, dir, web)
	if err != nil {
		t.Fatal(err)
	}
	request := accountRequest(t, h)
	base := "/api/movies/" + id
	for _, resource := range []string{"/api/rooms", "/api/rooms/" + id, "/api/rooms/" + id + "/voice", "/api/rooms/" + id + "/events", "/api/auth/me", "/api/connection", "/api/movies", base + "/video", base + "/subtitles", base + "/styled", base + "/pgs", base + "/events", base + "/voice", "/api/admin/users", "/assets/app.js", "/data/accounts.sqlite3"} {
		checkResponse(t, request("GET", resource, nil, nil, map[string]string{"Range": "bytes=0-3"}), 401)
	}
	for _, path := range []string{"/api/rooms", "/api/rooms/" + id + "/control", "/api/movies", base + "/subtitles", base + "/control", "/api/admin/users"} {
		checkResponse(t, request("POST", path, nil, nil, nil), 401)
	}
	checkResponse(t, request("HEAD", base+"/video", nil, nil, nil), 401)
	checkResponse(t, request("GET", "/", nil, nil, nil), 303)
	checkResponse(t, request("POST", "/api/auth/login", credentials{"owner", "incorrect"}, nil, nil), 401)
	login := func(c credentials) *http.Cookie {
		t.Helper()
		w := request("POST", "/api/auth/login", c, nil, nil)
		checkResponse(t, w, 200)
		cookie := w.Result().Cookies()[0]
		if !cookie.HttpOnly || cookie.MaxAge <= 0 || cookie.SameSite != http.SameSiteLaxMode {
			t.Fatal("unexpected cookie policy")
		}
		return cookie
	}
	owner := login(admin)
	checkResponse(t, request("POST", "/api/admin/users", member, owner, map[string]string{"Origin": "https://elsewhere.example"}), 403)
	checkResponse(t, request("POST", "/api/admin/users", member, owner, nil), 201)
	checkResponse(t, request("POST", "/api/admin/users", member, owner, nil), 400)
	viewer := login(member)
	checkResponse(t, request("GET", "/api/admin/users", nil, viewer, nil), 403)
	checkResponse(t, request("POST", "/api/admin/users", admin, viewer, nil), 403)
	checkResponse(t, request("GET", "/api/admin/users", nil, owner, nil), 200)
	checkResponse(t, request("GET", "/api/movies", nil, viewer, nil), 200)
	part := request("GET", base+"/video", nil, viewer, map[string]string{"Range": "bytes=0-3"})
	checkResponse(t, part, 206)
	if part.Body.String() != "vide" {
		t.Fatal("bad range")
	}
	server := httptest.NewServer(h)
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+base+"/voice", http.Header{"Cookie": []string{viewer.String()}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, msg, err := ws.ReadMessage(); err != nil || string(msg) != "waiting" {
		t.Fatalf("could not join voice: %v", err)
	}
	checkResponse(t, request("POST", "/api/auth/logout", nil, viewer, nil), 204)
	if _, _, err := ws.ReadMessage(); err == nil {
		t.Fatal("voice stream survived logout")
	} else if e, ok := err.(interface{ Timeout() bool }); ok && e.Timeout() {
		t.Fatal("voice was not closed on logout")
	}
	checkResponse(t, request("GET", base+"/video", nil, viewer, nil), 401)
	checkResponse(t, request("GET", "/api/auth/me", nil, owner, nil), 200)
	reopenedDB, reopenedAccounts := testAccounts(t, dir)
	h2, err := NewHandler(reopenedDB, reopenedAccounts, dir, web)
	if err != nil {
		t.Fatal(err)
	}
	me := accountRequest(t, h2)("GET", "/api/auth/me", nil, owner, nil)
	checkResponse(t, me, 200)
	var user auth.User
	if err := json.Unmarshal(me.Body.Bytes(), &user); err != nil || user.Username != "owner" {
		t.Fatal("session did not survive reopen", err)
	}
	if _, err := reopenedDB.Exec("UPDATE sessions SET expires=0"); err != nil {
		t.Fatal(err)
	}
	checkResponse(t, request("GET", "/api/auth/me", nil, owner, nil), 401)
}
