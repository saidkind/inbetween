package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"inbetween/internal/httpx"
)

// Bound both bcrypt concurrency and requests per source; forwarded IP headers are untrusted.
func (a *Service) allowLogin(remote string) bool {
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

func (a *Service) Login(w http.ResponseWriter, r *http.Request) {
	if !a.allowLogin(r.RemoteAddr) {
		w.Header().Set("Retry-After", "60")
		httpx.Error(w, 429, "登录尝试过于频繁，请稍后重试。")
		return
	}
	var c credentials
	if !httpx.ReadJSON(w, r, &c, "提交的账号信息无效。") {
		return
	}
	select {
	case a.hashSlots <- struct{}{}:
		defer func() { <-a.hashSlots }()
	default:
		httpx.Error(w, 429, "登录服务繁忙，请稍后重试。")
		return
	}
	var u User
	var hash []byte
	err := a.db.QueryRowContext(r.Context(), `SELECT u.id,u.username,u.role,u.password_hash,COALESCE(p.nickname,''),COALESCE(p.avatar_url,'')
        FROM account_access u LEFT JOIN user_profiles p ON p.user_id=u.id
        WHERE u.username=? AND u.id NOT IN (SELECT user_id FROM disabled_users)`, strings.TrimSpace(c.Username)).Scan(&u.ID, &u.Username, &u.Role, &hash, &u.Nickname, &u.AvatarURL)
	if errors.Is(err, sql.ErrNoRows) {
		hash = a.dummyHash
	} else if err != nil {
		httpx.Failure(w, err)
		return
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(c.Password)) != nil || err != nil || len(c.Password) > 72 {
		httpx.Error(w, 401, "用户名或密码不正确。")
		return
	}
	var secret [32]byte
	if _, err = rand.Read(secret[:]); err != nil {
		httpx.Failure(w, err)
		return
	}
	key := sha256.Sum256(secret[:])
	now := time.Now()
	if _, err = a.db.ExecContext(r.Context(), "DELETE FROM sessions WHERE expires<=?", now.Unix()); err != nil {
		httpx.Failure(w, err)
		return
	}
	// The password or User status may have changed while bcrypt was running.
	result, err := a.db.ExecContext(r.Context(), `INSERT INTO sessions(token_hash,user_id,expires)
		SELECT ?,id,? FROM users WHERE id=? AND password_hash=? AND id NOT IN (SELECT user_id FROM disabled_users)`, key[:], now.Add(sessionLife).Unix(), u.ID, hash)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	n, err := result.RowsAffected()
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	if n != 1 {
		httpx.Error(w, 401, "用户名或密码不正确。")
		return
	}
	http.SetCookie(w, cookieFor(r, hex.EncodeToString(secret[:]), int(sessionLife.Seconds())))
	httpx.JSON(w, 200, u)
}
