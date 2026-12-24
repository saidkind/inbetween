package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectMovieRequiresGrantForMovieOriginAndLiveSession(t *testing.T) {
	dir := t.TempDir()
	db, accounts := testAccounts(t, dir)
	user := credentials{"viewer", "viewer-password"}
	if _, err := accounts.Bootstrap(user.Username, user.Password); err != nil {
		t.Fatal(err)
	}
	id := strings.Repeat("a", 32)
	movieDir := filepath.Join(dir, id)
	if err := os.Mkdir(movieDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMovie(movieDir, movie{ID: id, VideoName: "film.mp4", Stream: streamIndexed}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(movieDir, "video.mp4"), []byte("movie"), 0600); err != nil {
		t.Fatal(err)
	}
	direct, err := NewDirectMedia(accounts, dir, "https://[::1]:9443")
	if err != nil {
		t.Fatal(err)
	}
	main, err := NewRoomHandler(db, accounts, dir, t.TempDir(), direct, "", false)
	if err != nil {
		t.Fatal(err)
	}
	room, media := accountRequest(t, main), accountRequest(t, direct)
	login := room("POST", "/api/auth/login", user, nil, nil)
	checkResponse(t, login, 200)
	cookie := login.Result().Cookies()[0]
	base := "/api/movies/" + id
	headers := map[string]string{"Origin": "https://localhost", "Range": "bytes=1-3"}
	checkResponse(t, room("POST", base+"/direct", nil, nil, headers), 401)
	checkResponse(t, room("POST", base+"/direct", nil, cookie, map[string]string{"Origin": "https://other.test"}), 403)
	issued := room("POST", base+"/direct", nil, cookie, headers)
	checkResponse(t, issued, 200)
	var grant struct{ Ticket, Origin string }
	if err := json.Unmarshal(issued.Body.Bytes(), &grant); err != nil || grant.Origin != direct.Origin || grant.Ticket == "" {
		t.Fatal("missing grant")
	}
	traffic := direct.traffic.Load()
	view := strings.Repeat("d", 32)
	traffic.join("connected", view, user.Username, "room", "Room", id)
	query := "?ticket=" + grant.Ticket + "&view=" + view
	directRange := media("GET", base+"/video"+query, nil, nil, headers)
	roomRange := room("GET", base+"/video?view="+view, nil, cookie, headers)
	for _, w := range []*httptest.ResponseRecorder{directRange, roomRange} {
		checkResponse(t, w, 206)
		if w.Body.String() != "ovi" || w.Header().Get("Content-Range") != "bytes 1-3/5" || !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
			t.Fatal("incorrect ranged media response")
		}
	}
	if traffic.total.total.read().sum() != 6 || traffic.live["connected"].history.total.read().sum() != 6 {
		t.Fatal("a successful Range should count once for each route")
	}
	checkResponse(t, room("GET", base+"/video?view="+strings.Repeat("b", 32), nil, cookie, headers), 206)
	checkResponse(t, room("HEAD", base+"/video?view="+view, nil, cookie, headers), 206)
	if traffic.total.total.read().sum() != 9 || traffic.live["connected"].history.total.read().sum() != 6 {
		t.Fatal("an unknown viewer only contributes to totals and HEAD has no video bytes")
	}
	if directRange.Header().Get("Access-Control-Allow-Origin") != headers["Origin"] || directRange.Header().Get("Access-Control-Expose-Headers") != "Content-Range" {
		t.Fatal("direct range headers not exposed")
	}
	checkResponse(t, media("GET", base+"/video", nil, cookie, headers), 401)
	checkResponse(t, media("GET", base+"/video"+query, nil, nil, map[string]string{"Origin": "https://other.test"}), 401)
	checkResponse(t, media("GET", "/api/movies/"+strings.Repeat("b", 32)+"/video"+query, nil, nil, headers), 401)
	checkResponse(t, media("GET", "/api/auth/me"+query, nil, cookie, headers), 404)
	checkResponse(t, room("GET", base+"/video"+query, nil, nil, headers), 401)
	checkResponse(t, room("POST", "/api/auth/logout", nil, cookie, nil), 204)
	checkResponse(t, media("GET", base+"/video"+query, nil, nil, headers), 401)
}
