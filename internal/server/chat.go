package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
	auth.Profile
	ID        int64     `json:"id"`
	UserID    int64     `json:"userId"`
	Username  string    `json:"username"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
}

type chatHistory struct {
	Profiles map[int64]auth.Profile `json:"profiles,omitempty"`
	IDs      []int64                `json:"ids"`
	Messages []chatMessage          `json:"messages"`
}

// chatEvent is one thing that happened to a room's conversation: a new message,
// a deletion, or the room itself going away.
type chatEvent struct {
	author  *chatAuthor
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
	const fields = `SELECT m.id,m.user_id,m.username,m.body,m.created_at,COALESCE(p.nickname,''),COALESCE(p.avatar_url,'')
        FROM room_messages m LEFT JOIN user_profiles p ON p.user_id=m.user_id WHERE m.room_id=?`
	query := fields + " AND m.id>? ORDER BY m.id LIMIT ?"
	args := []any{roomID, since, limit}
	if since == 0 {
		// The first page shows the newest messages, oldest first.
		query = fields + " ORDER BY m.id DESC LIMIT ?"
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
		if err := rows.Scan(&m.ID, &m.UserID, &m.Username, &m.Body, &ms, &m.Nickname, &m.AvatarURL); err != nil {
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
	if limit <= 0 || limit > 200 {
		limit = chatPage
	}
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
	// Commit and notify in the same room order used by the stream snapshot.
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if rm.deleted {
		http.NotFound(w, r)
		return
	}
	now := time.Now().UTC()
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	defer tx.Rollback()
	result, err := tx.ExecContext(r.Context(),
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
	if _, err := tx.ExecContext(r.Context(), `DELETE FROM room_messages WHERE room_id=? AND id<=
		(SELECT id FROM room_messages WHERE room_id=? ORDER BY id DESC LIMIT 1 OFFSET ?)`, rm.id, rm.id, chatKeep); err != nil {
		httpx.Failure(w, err)
		return
	}
	message := chatMessage{ID: id, UserID: user.ID, Username: user.Username, Body: body, CreatedAt: now}
	err = tx.QueryRowContext(r.Context(), "SELECT nickname,avatar_url FROM user_profiles WHERE user_id=?", user.ID).Scan(&message.Nickname, &message.AvatarURL)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		httpx.Failure(w, err)
		return
	}
	if err := tx.Commit(); err != nil {
		httpx.Failure(w, err)
		return
	}
	rm.chatNotify(chatEvent{message: &message})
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
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "private, no-store, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")
	flush := http.NewResponseController(w).Flush
	events := make(chan chatEvent, 32)
	rm.mu.Lock()
	if rm.deleted {
		rm.mu.Unlock()
		fmt.Fprint(w, "event: deleted\ndata: {}\n\n")
		flush()
		return
	}
	// No writes can fall between reading the retained history and subscribing.
	history, err := loadMessages(r.Context(), s.db, rm.id, 0, chatKeep)
	if err != nil {
		rm.mu.Unlock()
		httpx.Failure(w, err)
		return
	}
	rm.chatSubs[events] = struct{}{}
	rm.mu.Unlock()
	defer func() {
		rm.mu.Lock()
		delete(rm.chatSubs, events)
		rm.mu.Unlock()
	}()

	if r.URL.Query().Get("history") == "sync" {
		// Clients reconcile IDs too: deletions made while offline have no replayable message ID.
		ids := make([]int64, 0, len(history))
		profiles := make(map[int64]auth.Profile)
		cursor := since
		missing := make([]chatMessage, 0)
		for _, message := range history {
			ids = append(ids, message.ID)
			if message.ID > since {
				missing = append(missing, message)
				cursor = message.ID
			} else {
				profiles[message.UserID] = message.Profile
			}
		}
		data, err := json.Marshal(chatHistory{IDs: ids, Messages: missing, Profiles: profiles})
		if err != nil {
			return
		}
		if _, err := fmt.Fprintf(w, "event: history\nid: %d\ndata: %s\n\n", cursor, data); err != nil {
			return
		}
	} else {
		// Keep the original event format for already-open viewers.
		if since == 0 && len(history) > 200 {
			history = history[len(history)-200:]
		}
		for _, message := range history {
			if message.ID > since && writeChatMessage(w, message) != nil {
				return
			}
		}
	}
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
			case event.author != nil:
				data, _ := json.Marshal(event.author)
				fmt.Fprintf(w, "event: profile\ndata: %s\n\n", data)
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
	rm.mu.Lock()
	defer rm.mu.Unlock()
	result, err := s.db.ExecContext(r.Context(), "DELETE FROM room_messages WHERE id=? AND room_id=?", id, rm.id)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		http.NotFound(w, r)
		return
	}
	rm.chatNotify(chatEvent{removed: id})
	w.WriteHeader(http.StatusNoContent)
}
