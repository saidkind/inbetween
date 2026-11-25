package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRoomVoiceRelay(t *testing.T) {
	id, otherID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	s := screenings{rooms: map[string]*room{id: {}, otherID: {}}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/movies/{id}/voice", s.voice)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := sessionInfo{User: account{ID: 1, Username: "viewer"}}
		mux.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), sessionContextKey{}, session)))
	}))
	defer server.Close()
	dial := func(id string) *websocket.Conn {
		t.Helper()
		url := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/movies/" + id + "/voice"
		conn, _, err := websocket.DefaultDialer.Dial(url, http.Header{"Origin": []string{server.URL}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		return conn
	}
	expect := func(conn *websocket.Conn, kind int, value []byte) {
		t.Helper()
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		gotKind, data, err := conn.ReadMessage()
		if err != nil || gotKind != kind || !bytes.Equal(data, value) {
			t.Fatalf("unexpected voice message: type=%d, size=%d, err=%v", gotKind, len(data), err)
		}
	}
	state := func(conn *websocket.Conn, value string) {
		t.Helper()
		expect(conn, websocket.TextMessage, []byte(value))
	}
	a := dial(id)
	state(a, "waiting")
	stranger := dial(otherID)
	state(stranger, "waiting")
	b := dial(id)
	state(a, "connected")
	state(b, "connected")
	full := dial(id)
	full.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, _, err := full.ReadMessage(); !websocket.IsCloseError(err, 4001) {
		t.Fatalf("third participant: %v", err)
	}
	frame := bytes.Repeat([]byte{5}, voiceFrameBytes)
	a.WriteMessage(websocket.BinaryMessage, frame)
	expect(b, websocket.BinaryMessage, frame)
	b.WriteMessage(websocket.BinaryMessage, frame)
	expect(a, websocket.BinaryMessage, frame)
	a.WriteMessage(websocket.TextMessage, []byte("mute"))
	state(b, "peer-muted")
	state(a, "connected")
	a.WriteMessage(websocket.BinaryMessage, frame)
	a.WriteMessage(websocket.TextMessage, []byte("unmute"))
	state(b, "connected") // Muted audio must not have arrived before the unmute.
	state(a, "connected")
	b.Close()
	state(a, "waiting")
	b = dial(id)
	state(a, "connected")
	state(b, "connected")
	dial(otherID)
	state(stranger, "connected") // No membership or audio from the first room.
}

func TestVoiceRosterUsesSessionIdentity(t *testing.T) {
	dir := t.TempDir()
	a, err := openAccounts(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.db.Close()
	h, err := appHandler(a, library{dir}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	request := accountRequest(t, h)
	login := func(name string, first bool) (voiceMember, *http.Cookie) {
		t.Helper()
		c := credentials{name, "voice-test-password"}
		u, err := a.create(c, first)
		if err != nil {
			t.Fatal(err)
		}
		r := request("POST", "/api/auth/login", c, nil, nil)
		checkResponse(t, r, 200)
		return voiceMember{ID: u.ID, Username: u.Username}, r.Result().Cookies()[0]
	}
	alice, ac := login("Alice", true)
	bob, bc := login("Bob", false)
	roomRes := request("POST", "/api/rooms", map[string]string{"name": "voice"}, ac, nil)
	checkResponse(t, roomRes, 201)
	var room roomInfo
	if err := json.NewDecoder(roomRes.Body).Decode(&room); err != nil {
		t.Fatal(err)
	}
	dial := func(cookie *http.Cookie, protocols ...string) *websocket.Conn {
		t.Helper()
		d := websocket.Dialer{Subprotocols: protocols}
		socket, _, err := d.Dial("ws"+strings.TrimPrefix(server.URL, "http")+"/api/rooms/"+room.ID+"/voice", http.Header{"Cookie": []string{cookie.String()}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { socket.Close() })
		return socket
	}
	expect := func(conn *websocket.Conn, self voiceMember, peer *voiceMember) {
		t.Helper()
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var got voiceRoster
		if err := conn.ReadJSON(&got); err != nil {
			t.Fatal(err)
		}
		if got.Self != self || !reflect.DeepEqual(got.Peer, peer) {
			t.Fatalf("unexpected roster: %+v, peer %+v", got, got.Peer)
		}
	}
	left := dial(ac, voiceRosterProtocol)
	if left.Subprotocol() != voiceRosterProtocol {
		t.Fatal("no roster protocol")
	}
	expect(left, alice, nil)
	right := dial(bc, voiceRosterProtocol)
	expect(left, alice, &bob)
	expect(right, bob, &alice)
	if err := right.WriteMessage(websocket.TextMessage, []byte("mute")); err != nil {
		t.Fatal(err)
	}
	bob.Muted = true
	expect(left, alice, &bob)
	expect(right, bob, &alice)
	right.Close()
	expect(left, alice, nil)
	legacy := dial(bc)
	bob.Muted = false
	expect(left, alice, &bob)
	legacy.SetReadDeadline(time.Now().Add(2 * time.Second))
	if _, msg, err := legacy.ReadMessage(); err != nil || string(msg) != "connected" {
		t.Fatalf("legacy member could not join: %v", err)
	}
}
