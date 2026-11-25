package voice

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Each binary message carries 20 ms of mono 16 kHz, signed 16-bit PCM.
const frameBytes = 640
const RosterProtocol = "inbetween.voice.v2"

type message struct {
	kind int
	data []byte
}

type Member struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Muted    bool   `json:"muted"`
}

type Roster struct {
	Self Member  `json:"self"`
	Peer *Member `json:"peer"`
}

type participant struct {
	conn   *websocket.Conn
	out    chan message
	member Member
}

// A Call owns the two voice seats for one room. Its zero value is ready to use.
type Call struct {
	mu     sync.Mutex
	closed bool
	peers  [2]*participant
}

func (c *Call) join(peer *participant) bool {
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

func (c *Call) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	for _, peer := range c.peers {
		if peer != nil {
			peer.conn.Close()
		}
	}
}

func (c *Call) leave(peer *participant) {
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
func (c *Call) notify() {
	for i, peer := range c.peers {
		if peer == nil {
			continue
		}
		select {
		case peer.out <- message{websocket.TextMessage, peer.membership(c.peers[1-i])}:
		default:
			peer.conn.Close()
		}
	}
}

func (p *participant) membership(other *participant) []byte {
	if p.conn.Subprotocol() == RosterProtocol {
		roster := Roster{Self: p.member}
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

func (c *Call) receive(peer *participant, kind int, data []byte) bool {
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
		if len(data) != frameBytes {
			return false
		}
		if !peer.member.Muted {
			for _, other := range c.peers {
				// Bound queued audio to 120 ms and reserve space for state changes.
				if other != nil && other != peer && len(other.out) < 6 {
					other.out <- message{kind, data}
				}
			}
		}
	default:
		return false
	}
	return true
}

func (p *participant) writeLoop(done <-chan struct{}) {
	defer p.conn.Close() // A failed write also unblocks the reader.
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		var outgoing message
		select {
		case <-done:
			return
		case <-ticker.C:
			outgoing.kind = websocket.PingMessage
		case outgoing = <-p.out:
		}
		p.conn.SetWriteDeadline(time.Now().Add(3 * time.Second))
		if err := p.conn.WriteMessage(outgoing.kind, outgoing.data); err != nil {
			return
		}
	}
}

var upgrader = websocket.Upgrader{HandshakeTimeout: 5 * time.Second, Subprotocols: []string{RosterProtocol}}

func (c *Call) Serve(w http.ResponseWriter, r *http.Request, member Member) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(r.Context(), func() { conn.Close() })
	defer stop()
	peer := &participant{conn: conn, out: make(chan message, 16), member: member}
	if !c.join(peer) {
		conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "call full"), time.Now().Add(time.Second))
		return
	}
	defer c.leave(peer)
	done := make(chan struct{})
	defer close(done)
	go peer.writeLoop(done)
	conn.SetReadLimit(frameBytes)
	extendDeadline := func(string) error { return conn.SetReadDeadline(time.Now().Add(45 * time.Second)) }
	extendDeadline("")
	conn.SetPongHandler(extendDeadline)
	for {
		kind, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if !c.receive(peer, kind, data) {
			conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "invalid voice frame"), time.Now().Add(time.Second))
			return
		}
	}
}
