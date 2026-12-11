package auth

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"net/http"
	"time"

	"inbetween/internal/httpx"
)

const sessionCookie = "inbetween_session"
const sessionLife = 7 * 24 * time.Hour

type sessionInfo struct {
	User    User
	hash    [32]byte
	expires time.Time
}
type sessionContextKey struct{}

func currentSession(r *http.Request) sessionInfo {
	return r.Context().Value(sessionContextKey{}).(sessionInfo)
}

func (a *Service) session(r *http.Request) (sessionInfo, error) {
	var s sessionInfo
	c, err := r.Cookie(sessionCookie)
	if err != nil || len(c.Value) != 64 {
		return s, sql.ErrNoRows
	}
	token, err := hex.DecodeString(c.Value)
	if err != nil {
		return s, sql.ErrNoRows
	}
	return a.sessionByHash(r, sha256.Sum256(token))
}

func (a *Service) sessionByHash(r *http.Request, hash [32]byte) (sessionInfo, error) {
	s := sessionInfo{hash: hash}
	var expires int64
	err := a.db.QueryRowContext(r.Context(), `SELECT u.id,u.username,u.role,s.expires,COALESCE(p.nickname,''),COALESCE(p.avatar_url,'')
        FROM sessions s JOIN account_access u ON u.id=s.user_id LEFT JOIN user_profiles p ON p.user_id=u.id
        WHERE token_hash=? AND expires>? AND u.id NOT IN (SELECT user_id FROM disabled_users)`, s.hash[:], time.Now().Unix()).Scan(&s.User.ID, &s.User.Username, &s.User.Role, &expires, &s.User.Nickname, &s.User.AvatarURL)
	s.expires = time.Unix(expires, 0)
	return s, err
}

func (a *Service) Protect(next http.Handler) http.Handler {
	return a.protect(next, a.session)
}

func (a *Service) protect(next http.Handler, resolve func(*http.Request) (sessionInfo, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Register the request atomically with validation so logout also terminates open streams.
		a.mu.Lock()
		s, err := resolve(r)
		if err != nil {
			a.mu.Unlock()
			if !errors.Is(err, sql.ErrNoRows) {
				httpx.Failure(w, err)
				return
			}
			if (r.Method == "GET" || r.Method == "HEAD") && (r.URL.Path == "/" || r.URL.Path == "/index.html") {
				http.Redirect(w, r, "/login/", http.StatusSeeOther)
			} else {
				httpx.Error(w, 401, "请先登录。")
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

func (a *Service) logout(w http.ResponseWriter, r *http.Request) {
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
		httpx.Failure(w, err)
		return
	}
	http.SetCookie(w, cookieFor(r, "", -1))
	w.WriteHeader(204)
}

func CurrentUser(r *http.Request) User { return currentSession(r).User }
