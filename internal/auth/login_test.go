package auth

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestSessionCookieIsOnlySecureOnSecureTransports(t *testing.T) {
	cases := []struct {
		name   string
		host   string
		tls    bool
		proto  string
		secure bool
	}{
		{"loopback over http", "localhost:8787", false, "", false},
		{"lan address over http", "192.168.5.23:8787", false, "", false},
		{"direct https", "192.168.5.23:8787", true, "", true},
		{"https through a proxy", "inbetween.example.com", false, "https", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", "/api/auth/login", nil)
			r.Host = c.host
			if c.tls {
				r.TLS = &tls.ConnectionState{}
			}
			if c.proto != "" {
				r.Header.Set("X-Forwarded-Proto", c.proto)
			}
			cookie := cookieFor(r, "token", 3600)
			if cookie.Secure != c.secure {
				t.Fatalf("Secure = %v, want %v", cookie.Secure, c.secure)
			}
			if !cookie.HttpOnly || cookie.Path != "/" || cookie.SameSite != http.SameSiteLaxMode {
				t.Fatalf("unexpected cookie: %+v", cookie)
			}
		})
	}
}
