package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"inbetween/internal/auth"
	"inbetween/internal/httpx"
)

const (
	chatMaxRunes = 500
	chatKeep     = 500
	chatPage     = 50
	chatBurst    = 5
	chatWindow   = 10 * time.Second
)

type chatMessage struct {
	ID        int64     `json:"id"`
	UserID    int64     `json:"userId"`
	Username  string    `json:"username"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
}

// chatEvent is one thing that happened to a room's conversation: a new message,
// a deletion, or the room itself going away.
type chatEvent struct {
	message *chatMessage
	removed int64
	deleted bool
}

// Call with rm.mu held. A listener that cannot keep up is dropped instead of
// blocking the sender; it resumes from Last-Event-ID after reconnecting.
func (rm *room) chatNotify(event chatEvent) {
	for ch := range rm.chatSubs {
		select {
		case ch <- event:
		default:
			close(ch)
			delete(rm.chatSubs, ch)
		}
	}
}

func loadMessages(ctx context.Context, db *sql.DB, roomID string, since int64, limit int) ([]chatMessage, error) {
	if limit <= 0 || limit > 200 {
		limit = chatPage
	}
	query := "SELECT id,user_id,username,body,created_at FROM room_messages WHERE room_id=? AND id>? ORDER BY id LIMIT ?"
	args := []any{roomID, since, limit}
	if since == 0 {
		// The first page shows the newest messages, oldest first.
		query = "SELECT id,user_id,username,body,created_at FROM room_messages WHERE room_id=? ORDER BY id DESC LIMIT ?"
		args = []any{roomID, limit}
	}
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	messages := []chatMessage{}
	for rows.Next() {
		var m chatMessage
		var ms int64
		if err := rows.Scan(&m.ID, &m.UserID, &m.Username, &m.Body, &ms); err != nil {
			return nil, err
		}
		m.CreatedAt = time.UnixMilli(ms).UTC()
		messages = append(messages, m)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if since == 0 {
		for i, j := 0, len(messages)-1; i < j; i, j = i+1, j-1 {
			messages[i], messages[j] = messages[j], messages[i]
		}
	}
	return messages, nil
}

func writeChatMessage(w io.Writer, m chatMessage) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(w, "id: %d\ndata: %s\n\n", m.ID, data)
	return err
}

// allowChat is a small token bucket per viewer and room: a burst of five
// messages, refilled by the ten second window.
func (s *screenings) allowChat(roomID string, userID int64) bool {
	key := roomID + ":" + strconv.FormatInt(userID, 10)
	now := time.Now()
	s.chatMu.Lock()
	defer s.chatMu.Unlock()
	hits := s.chatHits[key][:0]
	for _, at := range s.chatHits[key] {
		if now.Sub(at) < chatWindow {
			hits = append(hits, at)
		}
	}
	if len(hits) >= chatBurst {
		s.chatHits[key] = hits
		return false
	}
	s.chatHits[key] = append(hits, now)
	return true
}

func (s *screenings) listMessages(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	since, _ := strconv.ParseInt(r.URL.Query().Get("since"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	messages, err := loadMessages(r.Context(), s.db, rm.id, since, limit)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, messages)
}

func (s *screenings) postMessage(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	var form struct {
		Body string `json:"body"`
	}
	if !httpx.ReadJSON(w, r, &form, "提交的消息无效。") {
		return
	}
	body := strings.TrimSpace(form.Body)
	if body == "" {
		httpx.Error(w, http.StatusBadRequest, "请输入消息内容。")
		return
	}
	if utf8.RuneCountInString(body) > chatMaxRunes {
		httpx.Error(w, http.StatusBadRequest, fmt.Sprintf("每条消息最多 %d 个字符。", chatMaxRunes))
		return
	}
	user := auth.CurrentUser(r)
	if !s.allowChat(rm.id, user.ID) {
		w.Header().Set("Retry-After", "10")
		httpx.Error(w, http.StatusTooManyRequests, "发送太快了，请稍后再试。")
		return
	}
	now := time.Now().UTC()
	result, err := s.db.ExecContext(r.Context(),
		"INSERT INTO room_messages(room_id,user_id,username,body,created_at) VALUES(?,?,?,?,?)",
		rm.id, user.ID, user.Username, body, now.UnixMilli())
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	id, err := result.LastInsertId()
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	// Keep the newest messages only; the room history is bounded.
	if _, err := s.db.ExecContext(r.Context(), `DELETE FROM room_messages WHERE room_id=? AND id<=
		(SELECT id FROM room_messages WHERE room_id=? ORDER BY id DESC LIMIT 1 OFFSET ?)`, rm.id, rm.id, chatKeep); err != nil {
		httpx.Failure(w, err)
		return
	}
	message := chatMessage{ID: id, UserID: user.ID, Username: user.Username, Body: body, CreatedAt: now}
	rm.mu.Lock()
	rm.chatNotify(chatEvent{message: &message})
	rm.mu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusCreated, message)
}

// chatStream keeps the conversation live. It is deliberately separate from the
// playback stream: chat connections must not affect when playback pauses.
func (s *screenings) chatStream(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	since, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	backlog, err := loadMessages(r.Context(), s.db, rm.id, since, 200)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "private, no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	flush := http.NewResponseController(w).Flush
	for _, message := range backlog {
		if writeChatMessage(w, message) != nil {
			return
		}
	}

	events := make(chan chatEvent, 32)
	rm.mu.Lock()
	if rm.deleted {
		rm.mu.Unlock()
		fmt.Fprint(w, "event: deleted\ndata: {}\n\n")
		flush()
		return
	}
	rm.chatSubs[events] = struct{}{}
	rm.mu.Unlock()
	defer func() {
		rm.mu.Lock()
		if _, listening := rm.chatSubs[events]; listening {
			delete(rm.chatSubs, events)
		}
		rm.mu.Unlock()
	}()
	if flush() != nil {
		return
	}
	tick := time.NewTicker(15 * time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case event, open := <-events:
			if !open {
				return
			}
			switch {
			case event.deleted:
				fmt.Fprint(w, "event: deleted\ndata: {}\n\n")
				flush()
				return
			case event.removed != 0:
				fmt.Fprintf(w, "event: removed\ndata: {\"id\":%d}\n\n", event.removed)
			case event.message != nil && event.message.ID > since:
				if writeChatMessage(w, *event.message) != nil {
					return
				}
			}
			if flush() != nil {
				return
			}
		case <-tick.C:
			if _, err := fmt.Fprint(w, ": ping\n\n"); err != nil {
				return
			}
			if flush() != nil {
				return
			}
		}
	}
}

func (s *screenings) deleteMessage(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	id, err := strconv.ParseInt(r.PathValue("message"), 10, 64)
	if err != nil || id < 1 {
		http.NotFound(w, r)
		return
	}
	result, err := s.db.ExecContext(r.Context(), "DELETE FROM room_messages WHERE id=? AND room_id=?", id, rm.id)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		http.NotFound(w, r)
		return
	}
	rm.mu.Lock()
	rm.chatNotify(chatEvent{removed: id})
	rm.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}
