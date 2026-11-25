package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUploadLimitSetting(t *testing.T) {
	dir := t.TempDir()
	db, accounts := testAccounts(t, dir)
	h, err := NewHandler(db, accounts, dir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	request := accountRequest(t, h)
	call := func(method, path string, body any, c *http.Cookie, code int) *httptest.ResponseRecorder {
		t.Helper()
		w := request(method, path, body, c, nil)
		checkResponse(t, w, code)
		return w
	}
	login := func(name string, root bool) *http.Cookie {
		t.Helper()
		c := credentials{name, "test-password"}
		if _, err := seedUser(accounts, c, root); err != nil {
			t.Fatal(err)
		}
		return call("POST", "/api/auth/login", c, nil, 200).Result().Cookies()[0]
	}
	owner := login("owner", true)
	viewer := login("viewer", false)

	// The upload form reads the limit before sending anything.
	if body := call("GET", "/api/settings", nil, viewer, 200).Body.String(); !strings.Contains(body, `"maxUploadBytes":8589934592`) || !strings.Contains(body, `"minBytes":1073741824`) {
		t.Fatalf("default settings: %s", body)
	}
	call("PUT", "/api/admin/settings", map[string]int64{"maxUploadBytes": 2 << 30}, nil, 401)
	call("PUT", "/api/admin/settings", map[string]int64{"maxUploadBytes": 2 << 30}, viewer, 403)
	for _, limit := range []int64{0, 1 << 20, 101 << 30} {
		call("PUT", "/api/admin/settings", map[string]int64{"maxUploadBytes": limit}, owner, 400)
	}
	if body := call("PUT", "/api/admin/settings", map[string]int64{"maxUploadBytes": 2 << 30}, owner, 200).Body.String(); !strings.Contains(body, `"maxUploadBytes":2147483648`) {
		t.Fatalf("updated settings: %s", body)
	}
	if body := call("GET", "/api/settings", nil, viewer, 200).Body.String(); !strings.Contains(body, `"maxUploadBytes":2147483648`) {
		t.Fatalf("settings not visible to viewers: %s", body)
	}
}
