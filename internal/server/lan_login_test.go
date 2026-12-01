package server

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// A friend opening the room from another device reaches the server over plain
// HTTP at a LAN address; the session cookie must still be accepted there.
func TestLoginOverLanAddressKeepsTheSession(t *testing.T) {
	dir := t.TempDir()
	db, accounts := testAccounts(t, dir)
	handler, err := NewHandler(db, accounts, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := credentials{Username: "friend", Password: "test-password"}
	if _, err := seedUser(accounts, c, false); err != nil {
		t.Fatal(err)
	}
	post := func(host string) *httptest.ResponseRecorder {
		t.Helper()
		data, err := json.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(data))
		r.Header.Set("Content-Type", "application/json")
		r.Host = host
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	lan := post("192.168.5.23:8787")
	checkResponse(t, lan, 200)
	cookies := lan.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies: %+v", cookies)
	}
	if strings.Contains(lan.Header().Get("Set-Cookie"), "Secure") {
		t.Fatalf("LAN cookie was marked Secure and would be dropped: %s", lan.Header().Get("Set-Cookie"))
	}

	// The cookie actually works from that address.
	r := httptest.NewRequest("GET", "/api/movies", nil)
	r.Host = "192.168.5.23:8787"
	r.AddCookie(cookies[0])
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	checkResponse(t, w, 200)
}

// Behind a TLS proxy the cookie must stay Secure even though the LAN address is
// spoken to over plain HTTP.
func TestLoginBehindTLSProxyKeepsSecureCookie(t *testing.T) {
	dir := t.TempDir()
	db, accounts := testAccounts(t, dir)
	handler, err := NewHandler(db, accounts, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := credentials{Username: "friend", Password: "test-password"}
	if _, err := seedUser(accounts, c, false); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/auth/login", bytes.NewReader(data))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Host = "inbetween.example.com"
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, r)
	checkResponse(t, w, 200)
	if !strings.Contains(w.Header().Get("Set-Cookie"), "Secure") {
		t.Fatalf("proxied https cookie lost Secure: %s", w.Header().Get("Set-Cookie"))
	}
}
