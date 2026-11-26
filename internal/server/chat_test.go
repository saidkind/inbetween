package server

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

type chatFixture struct {
	handler http.Handler
	db      *sql.DB
	dir     string
	roomID  string
	owner   *http.Cookie
	viewer  *http.Cookie
}

func newChatFixture(t *testing.T) chatFixture {
	t.Helper()
	dir := t.TempDir()
	db, accounts := testAccounts(t, dir)
	film := strings.Repeat("a", 32)
	path := filepath.Join(dir, film)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err := writeMovie(path, movie{ID: film, VideoName: "film.mp4", CreatedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, "video.mp4"), []byte("test"), 0600); err != nil {
		t.Fatal(err)
	}
	h, err := NewHandler(db, accounts, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	request := accountRequest(t, h)
	login := func(name string, root bool) *http.Cookie {
		t.Helper()
		c := credentials{name, "test-password"}
		if _, err := seedUser(accounts, c, root); err != nil {
			t.Fatal(err)
		}
		w := request("POST", "/api/auth/login", c, nil, nil)
		checkResponse(t, w, 200)
		return w.Result().Cookies()[0]
	}
	owner, viewer := login("owner", true), login("viewer", false)
	w := request("POST", "/api/rooms", map[string]string{"name": "room", "movieId": film}, viewer, nil)
	checkResponse(t, w, 201)
	var room roomInfo
	if err := json.Unmarshal(w.Body.Bytes(), &room); err != nil {
		t.Fatal(err)
	}
	return chatFixture{handler: h, db: db, dir: dir, roomID: room.ID, owner: owner, viewer: viewer}
}

func TestRoomChatMessages(t *testing.T) {
	f := newChatFixture(t)
	request := accountRequest(t, f.handler)
	call := func(method, path string, body any, c *http.Cookie, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := request(method, path, body, c, nil)
		checkResponse(t, w, code)
		return w
	}
	messages := "/api/rooms/" + f.roomID + "/messages"

	call("POST", messages, map[string]string{"body": "   "}, f.viewer, 400)
	call("POST", messages, map[string]string{"body": strings.Repeat("字", chatMaxRunes+1)}, f.viewer, 400)
	call("POST", messages, map[string]string{"body": "未登录"}, nil, 401)

	w := call("POST", messages, map[string]string{"body": "  第一句  "}, f.viewer, 201)
	var sent chatMessage
	if err := json.Unmarshal(w.Body.Bytes(), &sent); err != nil {
		t.Fatal(err)
	}
	if sent.Body != "第一句" || sent.Username != "viewer" || sent.ID < 1 {
		t.Fatalf("stored message: %+v", sent)
	}
	var list []chatMessage
	if err := json.Unmarshal(call("GET", messages, nil, f.owner, 200).Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Body != "第一句" || list[0].Username != "viewer" {
		t.Fatalf("listed messages: %+v", list)
	}
	// The second viewer sees the same history from the start.
	if body := call("GET", messages+"?since="+strconv.FormatInt(sent.ID, 10), nil, f.owner, 200).Body.String(); strings.Contains(body, "第一句") {
		t.Fatalf("since= returned the old message: %s", body)
	}

	// Five messages per ten seconds per viewer.
	for i := 0; i < chatBurst-1; i++ {
		call("POST", messages, map[string]string{"body": "连发"}, f.viewer, 201)
	}
	call("POST", messages, map[string]string{"body": "第六条"}, f.viewer, 429)
	// Another viewer has their own allowance.
	call("POST", messages, map[string]string{"body": "别人不受影响"}, f.owner, 201)

	// Only administrators may remove a message.
	call("DELETE", messages+"/"+strconv.FormatInt(sent.ID, 10), nil, f.viewer, 403)
	call("DELETE", messages+"/"+strconv.FormatInt(sent.ID, 10), nil, f.owner, 204)
	call("DELETE", messages+"/"+strconv.FormatInt(sent.ID, 10), nil, f.owner, 404)
	if body := call("GET", messages, nil, f.owner, 200).Body.String(); strings.Contains(body, "第一句") {
		t.Fatalf("deleted message came back: %s", body)
	}
}

func TestRoomChatSurvivesRestartAndRoomDelete(t *testing.T) {
	f := newChatFixture(t)
	request := accountRequest(t, f.handler)
	call := func(method, path string, body any, c *http.Cookie, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := request(method, path, body, c, nil)
		checkResponse(t, w, code)
		return w
	}
	messages := "/api/rooms/" + f.roomID + "/messages"
	call("POST", messages, map[string]string{"body": "重启后还在"}, f.viewer, 201)

	// Reopening the catalog reads the same rows, as after a server restart.
	reopened, err := openScreenings(f.db, library{dir: f.dir})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := loadMessages(context.Background(), reopened.db, f.roomID, 0, 10)
	if err != nil || len(rows) != 1 || rows[0].Body != "重启后还在" {
		t.Fatalf("history after restart: %+v, %v", rows, err)
	}

	call("DELETE", "/api/rooms/"+f.roomID, nil, f.owner, 204)
	if rows, err = loadMessages(context.Background(), f.db, f.roomID, 0, 10); err != nil || len(rows) != 0 {
		t.Fatalf("messages survived room deletion: %+v, %v", rows, err)
	}
}

func TestRoomChatStream(t *testing.T) {
	f := newChatFixture(t)
	server := httptest.NewServer(f.handler)
	defer server.Close()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	post := func(path string, body any) *http.Response {
		t.Helper()
		data, _ := json.Marshal(body)
		response, err := client.Post(server.URL+path, "application/json", strings.NewReader(string(data)))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { response.Body.Close() })
		return response
	}
	if response := post("/api/auth/login", credentials{"viewer", "test-password"}); response.StatusCode != 200 {
		t.Fatalf("login: %d", response.StatusCode)
	}
	if response := post("/api/rooms/"+f.roomID+"/messages", map[string]string{"body": "已经存在的消息"}); response.StatusCode != 201 {
		t.Fatalf("seed message: %d", response.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/rooms/"+f.roomID+"/chat", nil)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	if stream.StatusCode != 200 || !strings.HasPrefix(stream.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("stream response: %d %s", stream.StatusCode, stream.Header.Get("Content-Type"))
	}
	lines := make(chan string, 64)
	go func() {
		scanner := bufio.NewScanner(stream.Body)
		for scanner.Scan() {
			if line := scanner.Text(); strings.HasPrefix(line, "data: ") {
				lines <- strings.TrimPrefix(line, "data: ")
			}
		}
		close(lines)
	}()

	first := chatMessage{}
	select {
	case data := <-lines:
		if err := json.Unmarshal([]byte(data), &first); err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no backlog on the stream")
	}
	if first.Body != "已经存在的消息" {
		t.Fatalf("backlog message: %+v", first)
	}

	if response := post("/api/rooms/"+f.roomID+"/messages", map[string]string{"body": "实时推送"}); response.StatusCode != 201 {
		t.Fatalf("live message: %d", response.StatusCode)
	}
	select {
	case data := <-lines:
		var live chatMessage
		if err := json.Unmarshal([]byte(data), &live); err != nil {
			t.Fatal(err)
		}
		if live.Body != "实时推送" || live.ID <= first.ID {
			t.Fatalf("live message: %+v (after %d)", live, first.ID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no live message on the stream")
	}
}

func TestChatReconnectReconcilesRetainedHistory(t *testing.T) {
	f := newChatFixture(t)
	tx, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for i := 1; i <= 210; i++ {
		if _, err := tx.Exec("INSERT INTO room_messages(id,room_id,user_id,username,body,created_at) VALUES(?,?,1,'viewer','消息',0)", i, f.roomID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec("DELETE FROM room_messages WHERE id=2"); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(f.handler)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/api/rooms/"+f.roomID+"/chat?history=sync", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(f.viewer)
	req.Header.Set("Last-Event-ID", "3")
	res, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	scanner := bufio.NewScanner(res.Body)
	for _, want := range []string{"event: history", "id: 210"} {
		if !scanner.Scan() || scanner.Text() != want {
			t.Fatalf("expected %q, got %q", want, scanner.Text())
		}
	}
	if !scanner.Scan() {
		t.Fatal("missing history frame")
	}
	var batch chatHistory
	if err := json.Unmarshal([]byte(strings.TrimPrefix(scanner.Text(), "data: ")), &batch); err != nil {
		t.Fatal(err)
	}
	if len(batch.IDs) != 209 || batch.IDs[0] != 1 || batch.IDs[1] != 3 || len(batch.Messages) != 207 {
		t.Fatalf("retained IDs or backlog after deletion incorrect: %v, %d messages", batch.IDs, len(batch.Messages))
	}
	for i, m := range batch.Messages {
		if m.ID != int64(i+4) {
			t.Fatalf("gap at %d: got message %d", i, m.ID)
		}
	}
}
