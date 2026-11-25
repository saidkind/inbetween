package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"inbetween/internal/auth"
)

func TestPasswordChangesAndAccountStatus(t *testing.T) {
	dir := t.TempDir()
	db, accounts := testAccounts(t, dir)
	owner := credentials{"owner", "owner-password"}
	viewer := credentials{"viewer", "viewer-password"}
	admin, err := accounts.Bootstrap(owner.Username, owner.Password)
	if err != nil {
		t.Fatal(err)
	}
	user, err := accounts.CreateUser(viewer.Username, viewer.Password)
	if err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(db, accounts, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	request := accountRequest(t, h)
	call := func(method, path string, body any, session *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := request(method, path, body, session, nil)
		checkResponse(t, w, status)
		return w
	}
	login := func(c credentials) *http.Cookie {
		t.Helper()
		return call("POST", "/api/auth/login", c, nil, 200).Result().Cookies()[0]
	}
	me := "/api/auth/me"
	self := "/api/auth/password"
	adminPath := "/api/admin/users/" + strconv.FormatInt(admin.ID, 10)
	userPath := "/api/admin/users/" + strconv.FormatInt(user.ID, 10)
	super := login(owner)
	tabA, tabB := login(viewer), login(viewer)
	replacement := map[string]string{"newPassword": "after-reset"}
	change := map[string]string{"currentPassword": "incorrect", "newPassword": "self-changed"}
	disable := map[string]bool{"disabled": true}
	for _, path := range []string{userPath + "/status", userPath + "/password"} {
		call("PUT", path, nil, nil, 401)
		call("PUT", path, nil, tabA, 403)
	}
	call("PUT", adminPath+"/status", disable, super, 403)
	call("PUT", adminPath+"/password", replacement, super, 403)
	call("PUT", "/api/admin/users/9999/password", replacement, super, 404)
	call("PUT", userPath+"/status", map[string]bool{}, super, 400)
	call("PUT", userPath+"/password", map[string]string{"newPassword": strings.Repeat("界", 25)}, super, 400)
	call("POST", self, change, nil, 401)
	call("POST", self, change, tabA, 400)
	change["currentPassword"] = viewer.Password
	call("POST", self, change, tabA, 204)
	call("GET", me, nil, tabA, 401)
	call("GET", me, nil, tabB, 401)
	call("POST", "/api/auth/login", viewer, nil, 401)
	viewer.Password = change["newPassword"]
	tabA, tabB = login(viewer), login(viewer)

	// Keep independent sync and voice connections open across the admin reset.
	var room roomInfo
	body := call("POST", "/api/rooms", map[string]string{"name": "test room"}, super, 201).Body
	if err := json.NewDecoder(body).Decode(&room); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	base := "/api/rooms/" + room.ID
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, "GET", server.URL+base+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	r.AddCookie(tabA)
	stream, err := server.Client().Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	reader := bufio.NewReader(stream.Body)
	if line, err := reader.ReadString('\n'); err != nil || !strings.HasPrefix(line, "data: ") {
		t.Fatalf("missing sync event: %v", err)
	}
	voice, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(server.URL, "http")+base+"/voice", http.Header{"Cookie": []string{tabB.String()}})
	if err != nil {
		t.Fatal(err)
	}
	defer voice.Close()
	voice.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, msg, err := voice.ReadMessage(); err != nil || string(msg) != "waiting" {
		t.Fatalf("missing voice greeting: %v", err)
	}
	call("PUT", userPath+"/password", replacement, super, 204)
	if _, err := io.Copy(io.Discard, reader); err != nil {
		t.Fatalf("sync did not end on reset: %v", err)
	}
	if _, _, err := voice.ReadMessage(); err == nil {
		t.Fatal("voice survived reset")
	} else if timeout, ok := err.(interface{ Timeout() bool }); ok && timeout.Timeout() {
		t.Fatal("voice timed out instead of closing")
	}

	call("GET", me, nil, super, 200)
	call("GET", me, nil, tabA, 401)
	call("GET", me, nil, tabB, 401)
	call("POST", "/api/auth/login", viewer, nil, 401)
	viewer.Password = replacement["newPassword"]
	tabA = login(viewer)
	call("PUT", userPath+"/status", disable, super, 204)
	call("GET", me, nil, tabA, 401)
	call("POST", "/api/auth/login", viewer, nil, 401)
	var users []auth.User
	if err := json.NewDecoder(call("GET", "/api/admin/users", nil, super, 200).Body).Decode(&users); err != nil {
		t.Fatal(err)
	}
	if len(users) != 2 || !users[1].Disabled || users[0].Disabled {
		t.Fatal("wrong account disabled")
	}
	call("PUT", userPath+"/status", map[string]bool{"disabled": false}, super, 204)
	call("GET", me, nil, tabA, 401)
	call("GET", me, nil, login(viewer), 200)
}
