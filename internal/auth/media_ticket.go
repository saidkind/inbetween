package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// MediaTickets let a separate origin serve one movie without receiving the login cookie.
type MediaTickets struct {
	accounts *Service
	key      [32]byte
}

type mediaGrant struct {
	Session [32]byte
	Movie   string
	Origin  string
	Expires int64
}

func NewMediaTickets(accounts *Service) (*MediaTickets, error) {
	t := &MediaTickets{accounts: accounts}
	_, err := rand.Read(t.key[:])
	return t, err
}

func (t *MediaTickets) sign(payload []byte) []byte {
	h := hmac.New(sha256.New, t.key[:])
	h.Write(payload)
	return h.Sum(nil)
}

func (t *MediaTickets) Issue(r *http.Request, movie, origin string) (string, int64) {
	session := currentSession(r)
	expires := min(session.expires.Unix(), time.Now().Add(4*time.Hour).Unix())
	payload, _ := json.Marshal(mediaGrant{session.hash, movie, origin, expires})
	b64 := base64.RawURLEncoding
	return b64.EncodeToString(payload) + "." + b64.EncodeToString(t.sign(payload)), expires
}

func (t *MediaTickets) Protect(next http.Handler) http.Handler {
	return t.accounts.protect(next, func(r *http.Request) (sessionInfo, error) {
		token := r.URL.Query().Get("ticket")
		body, signature, ok := strings.Cut(token, ".")
		b64 := base64.RawURLEncoding
		payload, e1 := b64.DecodeString(body)
		mac, e2 := b64.DecodeString(signature)
		var g mediaGrant
		if !ok || e1 != nil || e2 != nil || !hmac.Equal(mac, t.sign(payload)) ||
			json.Unmarshal(payload, &g) != nil || g.Expires <= time.Now().Unix() ||
			g.Movie != r.PathValue("id") || g.Origin != r.Header.Get("Origin") {
			return sessionInfo{}, sql.ErrNoRows
		}
		return t.accounts.sessionByHash(r, g.Session)
	})
}
