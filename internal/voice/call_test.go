package voice

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestRoomVoiceRelay(t *testing.T) {
	id, otherID := strings.Repeat("a", 32), strings.Repeat("b", 32)
	calls := map[string]*Call{id: {}, otherID: {}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/movies/{id}/voice", func(w http.ResponseWriter, r *http.Request) {
		call := calls[r.PathValue("id")]
		call.Serve(w, r, Member{ID: 1, Username: "viewer"})
	})
	server := httptest.NewServer(mux)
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
	frame := bytes.Repeat([]byte{5}, frameBytes)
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
