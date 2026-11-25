package main

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Each binary message carries 20 ms of mono 16 kHz, signed 16-bit PCM.
const voiceFrameBytes = 640
const voiceRosterProtocol = "inbetween.voice.v2"

type voiceMessage struct {
	kind int
	data []byte
}

type voiceMember struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Muted    bool   `json:"muted"`
}

type voiceRoster struct {
	Self voiceMember  `json:"self"`
	Peer *voiceMember `json:"peer"`
}

type voicePeer struct {
	conn   *websocket.Conn
	out    chan voiceMessage
	member voiceMember
}

type voiceCall struct {
	mu     sync.Mutex
	closed bool
	peers  [2]*voicePeer
}

func (c *voiceCall) join(peer *voicePeer) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	for i, member := range c.peers {
		if member == nil {
			c.peers[i] = peer
			c.notify()
			return true
		}
	}
	return false
}

func (c *voiceCall) close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for _, peer := range c.peers {
		if peer != nil {
			peer.conn.Close()
		}
	}
}

func (c *voiceCall) leave(peer *voicePeer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, member := range c.peers {
		if member == peer {
			c.peers[i] = nil
			c.notify()
			return
		}
	}
}

// Called with c.mu held, so membership updates and audio are queued in order.
func (c *voiceCall) notify() {
	for i, peer := range c.peers {
		if peer == nil {
			continue
		}
		select {
		case peer.out <- voiceMessage{websocket.TextMessage, peer.membership(c.peers[1-i])}:
		default:
			peer.conn.Close()
		}
	}
}

func (p *voicePeer) membership(other *voicePeer) []byte {
	if p.conn.Subprotocol() == voiceRosterProtocol {
		roster := voiceRoster{Self: p.member}
		if other != nil {
			roster.Peer = &other.member
		}
		data, _ := json.Marshal(roster)
		return data
	}
	// Already-open pages use the original text statuses.
	if other == nil {
		return []byte("waiting")
	}
	if other.member.Muted {
		return []byte("peer-muted")
	}
	return []byte("connected")
}

func (c *voiceCall) receive(peer *voicePeer, kind int, data []byte) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch kind {
	case websocket.TextMessage:
		command := string(data)
		if command != "mute" && command != "unmute" {
			return false
		}
		muted := command == "mute"
		if peer.member.Muted != muted {
			peer.member.Muted = muted
			c.notify()
		}
	case websocket.BinaryMessage:
		if len(data) != voiceFrameBytes {
			return false
		}
		if !peer.member.Muted {
			for _, other := range c.peers {
				// Bound queued audio to 120 ms and reserve space for state changes.
				if other != nil && other != peer && len(other.out) < 6 {
					other.out <- voiceMessage{kind, data}
				}
			}
		}
	default:
		return false
	}
	return true
}

func (p *voicePeer) writeLoop(done <-chan struct{}) {
	defer p.conn.Close() // A failed write also unblocks the reader.
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		var message voiceMessage
		select {
		case <-done:
			return
		case <-ticker.C:
			message.kind = websocket.PingMessage
		case message = <-p.out:
		}
		p.conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		if err := p.conn.WriteMessage(message.kind, message.data); err != nil {
			return
		}
	}
}

var voiceUpgrader = websocket.Upgrader{HandshakeTimeout: 5 * time.Second, Subprotocols: []string{voiceRosterProtocol}}

func (s *screenings) voice(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	user := currentSession(r).User
	conn, err := voiceUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(r.Context(), func() { conn.Close() })
	defer stop()
	peer := &voicePeer{conn: conn, out: make(chan voiceMessage, 16), member: voiceMember{ID: user.ID, Username: user.Username}}
	if !rm.voice.join(peer) {
		conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "call full"), time.Now().Add(time.Second))
		return
	}
	defer rm.voice.leave(peer)
	done := make(chan struct{})
	defer close(done)
	go peer.writeLoop(done)
	conn.SetReadLimit(voiceFrameBytes)
	extendDeadline := func(string) error { return conn.SetReadDeadline(time.Now().Add(45 * time.Second)) }
	extendDeadline("")
	conn.SetPongHandler(extendDeadline)
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if !rm.voice.receive(peer, kind, data) {
			conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "invalid voice frame"), time.Now().Add(time.Second))
			return
		}
	}
}
