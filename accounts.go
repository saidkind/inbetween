package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/term"
)

const sessionCookie = "inbetween_session"
const sessionLife = 7 * 24 * time.Hour

type account struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Disabled bool   `json:"disabled"`
}
type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type activeRequest struct {
	userID int64
	cancel context.CancelFunc
}

type accounts struct {
	db          *sql.DB
	dummyHash   []byte
	mu          sync.Mutex
	active      map[[32]byte]map[*http.Request]activeRequest
	loginMu     sync.Mutex
	loginWindow time.Time
	attempts    map[string]int
	hashSlots   chan struct{}
}

func openAccounts(dir string) (*accounts, error) {
	path, err := filepath.Abs(filepath.Join(dir, "accounts.sqlite3"))
	if err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: path, RawQuery: "_foreign_keys=on&_busy_timeout=5000&_journal_mode=WAL"}
	db, err := sql.Open("sqlite3", uri.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	_, err = db.Exec(`CREATE TABLE IF NOT EXISTS users (
		id INTEGER PRIMARY KEY, username TEXT NOT NULL COLLATE NOCASE UNIQUE,
		password_hash BLOB NOT NULL, role TEXT NOT NULL CHECK(role IN ('admin','user'))
	);
	CREATE TABLE IF NOT EXISTS sessions (
		token_hash BLOB PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		expires INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS sessions_expires ON sessions(expires);
	CREATE TABLE IF NOT EXISTS delegated_admins (
        user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
    );
    CREATE VIEW IF NOT EXISTS account_access AS SELECT u.id, u.username, u.password_hash,
        CASE WHEN u.role='admin' THEN 'admin' WHEN d.user_id IS NOT NULL THEN 'manager' ELSE 'user' END AS role
        FROM users u LEFT JOIN delegated_admins d ON d.user_id=u.id;
    CREATE TABLE IF NOT EXISTS disabled_users (
		user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
	);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	dummy, err := bcrypt.GenerateFromPassword([]byte("unused password for timing"), bcrypt.DefaultCost)
	if err != nil {
		db.Close()
		return nil, err
	}
	return &accounts{db: db, dummyHash: dummy, active: make(map[[32]byte]map[*http.Request]activeRequest), attempts: make(map[string]int), hashSlots: make(chan struct{}, 4)}, nil
}

var validName = regexp.MustCompile(`^[\p{L}\p{N}_.-]{1,48}$`)

func (a *accounts) create(c credentials, first bool) (account, error) {
	u := account{Username: strings.TrimSpace(c.Username), Role: "user"}
	if !validName.MatchString(u.Username) {
		return u, inputError{"用户名可使用 1 至 48 个字母、汉字、数字、点、横线或下划线。"}
	}
	hash, err := hashPassword(c.Password)
	if err != nil {
		return u, err
	}
	query := "INSERT INTO users(username,password_hash,role) VALUES(?,?,?)"
	if first {
		u.Role = "admin"
		query = "INSERT INTO users(username,password_hash,role) SELECT ?,?,? WHERE NOT EXISTS (SELECT 1 FROM users)"
	}
	result, err := a.db.Exec(query, u.Username, hash, u.Role)
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) && sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique {
		return u, inputError{"这个用户名已被使用。"}
	}
	if err != nil {
		return u, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return u, err
	}
	if n == 0 {
		return u, inputError{"已有用户，无法再次初始化超管。"}
	}
	u.ID, err = result.LastInsertId()
	return u, err
}

func (a *accounts) initAdmin(name string) error {
	var password []byte
	var err error
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, "设置超管密码（输入隐藏）：")
		password, err = term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
	} else {
		password, err = io.ReadAll(io.LimitReader(os.Stdin, 75))
	}
	if err != nil {
		return err
	}
	_, err = a.create(credentials{name, strings.TrimSuffix(strings.TrimSuffix(string(password), "\n"), "\r")}, true)
	return err
}

func authError(w http.ResponseWriter, status int, msg string) {
	jsonResponse(w, status, map[string]string{"error": msg})
}

func readAccountInput(w http.ResponseWriter, r *http.Request, value any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil || !errors.Is(d.Decode(&struct{}{}), io.EOF) {
		authError(w, 400, "提交的账号信息无效。")
		return false
	}
	return true
}

func hashPassword(password string) ([]byte, error) {
	if utf8.RuneCountInString(password) < 8 || len(password) > 72 {
		return nil, inputError{"密码至少 8 个字符，最多 72 字节。"}
	}
	return bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
}

// Bound both bcrypt concurrency and requests per source; forwarded IP headers are untrusted.
func (a *accounts) allowLogin(remote string) bool {
	ip, _, _ := net.SplitHostPort(remote)
	a.loginMu.Lock()
	defer a.loginMu.Unlock()
	if time.Since(a.loginWindow) >= time.Minute {
		clear(a.attempts)
		a.loginWindow = time.Now()
	}
	if a.attempts[ip] >= 20 {
		return false
	}
	a.attempts[ip]++
	return true
}

func cookieFor(r *http.Request, token string, age int) *http.Cookie {
	host := r.URL.Hostname()
	if host == "" {
		h := url.URL{Host: r.Host}
		host = h.Hostname()
	}
	local := strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
	return &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil || !local || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https"), SameSite: http.SameSiteLaxMode, MaxAge: age}
}

func (a *accounts) login(w http.ResponseWriter, r *http.Request) {
	if !a.allowLogin(r.RemoteAddr) {
		w.Header().Set("Retry-After", "60")
		authError(w, 429, "登录尝试过于频繁，请稍后重试。")
		return
	}
	var c credentials
	if !readAccountInput(w, r, &c) {
		return
	}
	select {
	case a.hashSlots <- struct{}{}:
		defer func() { <-a.hashSlots }()
	default:
		authError(w, 429, "登录服务繁忙，请稍后重试。")
		return
	}
	var u account
	var hash []byte
	err := a.db.QueryRowContext(r.Context(), "SELECT id,username,role,password_hash FROM account_access WHERE username=? AND id NOT IN (SELECT user_id FROM disabled_users)", strings.TrimSpace(c.Username)).Scan(&u.ID, &u.Username, &u.Role, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		hash = a.dummyHash
	} else if err != nil {
		failure(w, err)
		return
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(c.Password)) != nil || err != nil || len(c.Password) > 72 {
		authError(w, 401, "用户名或密码不正确。")
		return
	}
	var secret [32]byte
	if _, err = rand.Read(secret[:]); err != nil {
		failure(w, err)
		return
	}
	key := sha256.Sum256(secret[:])
	now := time.Now()
	if _, err = a.db.ExecContext(r.Context(), "DELETE FROM sessions WHERE expires<=?", now.Unix()); err != nil {
		failure(w, err)
		return
	}
	// The password or account status may have changed while bcrypt was running.
	result, err := a.db.ExecContext(r.Context(), `INSERT INTO sessions(token_hash,user_id,expires)
		SELECT ?,id,? FROM users WHERE id=? AND password_hash=? AND id NOT IN (SELECT user_id FROM disabled_users)`, key[:], now.Add(sessionLife).Unix(), u.ID, hash)
	if err != nil {
		failure(w, err)
		return
	}
	n, err := result.RowsAffected()
	if err != nil {
		failure(w, err)
		return
	}
	if n != 1 {
		authError(w, 401, "用户名或密码不正确。")
		return
	}
	http.SetCookie(w, cookieFor(r, hex.EncodeToString(secret[:]), int(sessionLife.Seconds())))
	jsonResponse(w, 200, u)
}

type sessionInfo struct {
	User    account
	hash    [32]byte
	expires time.Time
}
type sessionContextKey struct{}

func currentSession(r *http.Request) sessionInfo {
	return r.Context().Value(sessionContextKey{}).(sessionInfo)
}

func (a *accounts) session(r *http.Request) (sessionInfo, error) {
	var s sessionInfo
	c, err := r.Cookie(sessionCookie)
	if err != nil || len(c.Value) != 64 {
		return s, sql.ErrNoRows
	}
	token, err := hex.DecodeString(c.Value)
	if err != nil {
		return s, sql.ErrNoRows
	}
	s.hash = sha256.Sum256(token)
	var expires int64
	err = a.db.QueryRowContext(r.Context(), `SELECT u.id,u.username,u.role,s.expires FROM sessions s JOIN account_access u ON u.id=s.user_id WHERE token_hash=? AND expires>? AND u.id NOT IN (SELECT user_id FROM disabled_users)`, s.hash[:], time.Now().Unix()).Scan(&s.User.ID, &s.User.Username, &s.User.Role, &expires)
	s.expires = time.Unix(expires, 0)
	return s, err
}

func (a *accounts) protect(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Register the request atomically with validation so logout also terminates open streams.
		a.mu.Lock()
		s, err := a.session(r)
		if err != nil {
			a.mu.Unlock()
			if !errors.Is(err, sql.ErrNoRows) {
				failure(w, err)
				return
			}
			if (r.Method == "GET" || r.Method == "HEAD") && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
				http.Redirect(w, r, "/login/", http.StatusSeeOther)
			} else {
				authError(w, 401, "请先登录。")
			}
			return
		}
		ctx, cancel := context.WithDeadline(r.Context(), s.expires)
		if a.active[s.hash] == nil {
			a.active[s.hash] = make(map[*http.Request]activeRequest)
		}
		a.active[s.hash][r] = activeRequest{s.User.ID, cancel}
		a.mu.Unlock()
		defer func() {
			cancel()
			a.mu.Lock()
			delete(a.active[s.hash], r)
			if len(a.active[s.hash]) == 0 {
				delete(a.active, s.hash)
			}
			a.mu.Unlock()
		}()
		next.ServeHTTP(w, r.WithContext(context.WithValue(ctx, sessionContextKey{}, s)))
	})
}

func (a *accounts) logout(w http.ResponseWriter, r *http.Request) {
	s := currentSession(r)
	a.mu.Lock()
	_, err := a.db.ExecContext(r.Context(), "DELETE FROM sessions WHERE token_hash=?", s.hash[:])
	if err == nil {
		for _, req := range a.active[s.hash] {
			req.cancel()
		}
	}
	a.mu.Unlock()
	if err != nil {
		failure(w, err)
		return
	}
	http.SetCookie(w, cookieFor(r, "", -1))
	w.WriteHeader(204)
}

func (a *accounts) users(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		var c credentials
		if !readAccountInput(w, r, &c) {
			return
		}
		u, err := a.create(c, false)
		if err != nil {
			failure(w, err)
			return
		}
		jsonResponse(w, 201, u)
		return
	}
	rows, err := a.db.QueryContext(r.Context(), "SELECT id,username,role,id IN (SELECT user_id FROM disabled_users) FROM account_access ORDER BY id")
	if err != nil {
		failure(w, err)
		return
	}
	defer rows.Close()
	list := []account{}
	for rows.Next() {
		var u account
		if err = rows.Scan(&u.ID, &u.Username, &u.Role, &u.Disabled); err != nil {
			failure(w, err)
			return
		}
		list = append(list, u)
	}
	if err = rows.Err(); err != nil {
		failure(w, err)
		return
	}
	jsonResponse(w, 200, list)
}
