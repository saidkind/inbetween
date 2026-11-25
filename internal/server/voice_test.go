package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"inbetween/internal/voice"
)

func TestVoiceRosterUsesSessionIdentity(t *testing.T) {
	dir := t.TempDir()
	db, accounts := testAccounts(t, dir)
	h, err := NewHandler(db, accounts, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	request := accountRequest(t, h)
	login := func(name string, first bool) (voice.Member, *http.Cookie) {
		t.Helper()
		c := credentials{name, "voice-test-password"}
		u, err := seedUser(accounts, c, first)
		if err != nil {
			t.Fatal(err)
		}
		r := request("POST", "/api/auth/login", c, nil, nil)
		checkResponse(t, r, 200)
		return voice.Member{ID: u.ID, Username: u.Username}, r.Result().Cookies()[0]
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
	expect := func(conn *websocket.Conn, self voice.Member, peer *voice.Member) {
		t.Helper()
		conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		var got voice.Roster
		if err := conn.ReadJSON(&got); err != nil {
			t.Fatal(err)
		}
		if got.Self != self || !reflect.DeepEqual(got.Peer, peer) {
			t.Fatalf("unexpected roster: %+v, peer %+v", got, got.Peer)
		}
	}
	left := dial(ac, voice.RosterProtocol)
	if left.Subprotocol() != voice.RosterProtocol {
		t.Fatal("no roster protocol")
	}
	expect(left, alice, nil)
	right := dial(bc, voice.RosterProtocol)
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
