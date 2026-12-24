package server

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestVideoTrafficPaths(t *testing.T) {
	m := newTraffic("https://movies.example:35616")
	for _, tc := range []struct {
		remote, host string
		direct, tls  bool
		want         int
	}{
		{"127.0.0.1:1", "localhost:8787", false, false, localPath},
		{"[::1]:1", "[::1]:8787", false, false, localPath},
		{"127.0.0.1:1", "movies.example:35616", false, true, publicPath},
		{"127.0.0.1:1", "unsure.example", false, false, unknownPath},
		{"192.168.2.9:25", "machine:8787", false, false, lanPath},
		{"[fd00::2]:1", "[fd00::1]:9443", true, true, lanPath},
		{"[2001:db8::2]:1", "[2001:db8::1]:9443", true, true, directPath},
		{"198.51.100.10:9", "localhost", false, false, publicPath},
		{"", "localhost:8787", false, false, unknownPath},
	} {
		r := httptest.NewRequest("GET", "/video", nil)
		r.Host, r.RemoteAddr = tc.host, tc.remote
		if tc.tls {
			r.TLS = &tls.ConnectionState{}
		}
		if got := m.path(r, tc.direct); got != tc.want {
			t.Errorf("%+v got path %d", tc, got)
		}
	}
}

type partialVideo struct{ http.ResponseWriter }

func (w partialVideo) Write([]byte) (int, error) { return 3, errors.New("disconnected") }

func TestMeterCountsSuccessfulBytesAndRotates(t *testing.T) {
	m := newTraffic("")
	v := &trafficViewer{}
	w := &meteredVideo{ResponseWriter: partialVideo{httptest.NewRecorder()}, all: &m.total, viewer: v, path: directPath}
	for _, code := range []int{206, 200, 400, 416, 500} {
		w.WriteHeader(code)
		n, err := w.Write([]byte("abcdef"))
		if n != 3 || err == nil {
			t.Fatal("response result changed")
		}
	}
	if m.total.total.read().sum() != 6 || v.history.total.read()[directPath] != 6 {
		t.Fatal("counted untransmitted or error bytes")
	}
	var history transferHistory
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 500; j++ {
				history.add(1000, lanPath, 2, time.Millisecond)
				history.sample(1000)
			}
		}()
	}
	wg.Wait()
	if got, ms := history.sample(1000); got.sum() != 8000 || ms != 4000 {
		t.Fatal(got, ms)
	}
	history.add(1301, publicPath, 9, 0)
	history.add(1000, localPath, 1, 0)
	if got, _ := history.sample(1000); got.sum() != 0 {
		t.Fatal("revived expired sample")
	}
	if got, _ := history.sample(1301); got.remote() != 9 || history.total.read().sum() != 8010 {
		t.Fatal("lost data")
	}
}

func TestTrafficAttributionAndPressure(t *testing.T) {
	m := newTraffic("")
	view := strings.Repeat("a", 32)
	m.join("a", view, "a", "r", "one", "f")
	m.join("b", strings.Repeat("b", 32), "a", "r", "one", "f")
	m.join("c", strings.Repeat("c", 32), "c", "s", "two", "g")
	a, b, c := m.live["a"], m.live["b"], m.live["c"]
	if a == b {
		t.Fatal("merged two windows")
	}
	m.leave("a")
	m.join("d", view, "a", "r", "one", "f")
	if m.live["d"] != a || m.live["a"] != nil {
		t.Fatal("failed reconnect")
	}
	now := time.Now()
	for i := int64(1); i <= 3; i++ {
		at := now.Unix() - i
		a.history.add(at, publicPath, 60000, 300*time.Millisecond)
		b.history.add(at, directPath, 60000, 0)
		c.history.add(at, localPath, 2000000, 0)
		m.total.add(at, publicPath, 120000, 0)
		m.total.add(at, localPath, 2000000, 0)
	}
	r := watchReport{MovieID: "f", Reading: Reading{State: "buffering", Quality: "原画", Route: "direct"}}
	h := http.Header{}
	m.note("d", r, now, h)
	m.note("b", r, now, h)
	if h.Get("X-Video-Pressure") != "" {
		t.Fatal("pressure without reference")
	}
	m.reference.Store(1000)
	r.Quality, r.Route = "2 Mbps", "fallback"
	m.note("d", r, now, h)
	if h.Get("X-Video-Wait-Ms") != "900" || h.Get("X-Video-Sent-Bps") != "60000" || h.Get("X-Video-Pressure") != "1" {
		t.Fatal(h)
	}
	r.Limit = 250000
	m.note("b", r, now, http.Header{})
	if m.congested(a, now.Unix(), now) {
		t.Fatal("counted limited viewer")
	}
	m.reference.Store(5000)
	r.Limit = 0
	m.note("b", r, now, http.Header{})
	if m.congested(a, now.Unix(), now) {
		t.Fatal("local bytes caused pressure")
	}
	for _, f := range []struct {
		filter  string
		viewers int
		total   int64
	}{
		{"", 3, 6360000}, {"?user=a&room=r", 2, 360000}, {"?viewer=" + a.ID, 1, 180000}, {"?room=r&user=c", 0, 0},
	} {
		w := httptest.NewRecorder()
		m.dashboard(w, httptest.NewRequest("GET", "/traffic"+f.filter, nil))
		var data trafficSnapshot
		if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if len(data.Viewers) != f.viewers || len(data.Series) != 300 || data.Total.sum() != f.total {
			t.Fatalf("incorrect snapshot %v", f)
		}
		if f.viewers == 1 && (len(data.Markers) != 2 || data.Markers[0].Sample.Quality != "2 Mbps") {
			t.Fatal(data.Markers)
		}
	}
}

func TestTrafficReportPermissionsAndRetention(t *testing.T) {
	dir := t.TempDir()
	db, accounts := testAccounts(t, dir)
	admin, member := credentials{"owner", "owner-password"}, credentials{"viewer", "viewer-password"}
	if _, err := accounts.Bootstrap(admin.Username, admin.Password); err != nil {
		t.Fatal(err)
	}
	if _, err := accounts.CreateUser(member.Username, member.Password); err != nil {
		t.Fatal(err)
	}
	direct, err := NewDirectMedia(accounts, dir, "https://[::1]:9443")
	if err != nil {
		t.Fatal(err)
	}
	main, err := NewRoomHandler(db, accounts, dir, t.TempDir(), direct, "", false)
	if err != nil {
		t.Fatal(err)
	}
	req := accountRequest(t, main)
	login := func(creds credentials) *http.Cookie {
		w := req("POST", "/api/auth/login", creds, nil, nil)
		checkResponse(t, w, 200)
		return w.Result().Cookies()[0]
	}
	a, u := login(admin), login(member)
	const dash = "/api/admin/traffic"
	checkResponse(t, req("GET", dash, nil, nil, nil), 401)
	checkResponse(t, req("GET", dash, nil, u, nil), 403)
	checkResponse(t, req("PUT", dash, map[string]int{"reference": 5}, u, nil), 403)
	checkResponse(t, req("PUT", dash, map[string]int{"reference": -1}, a, nil), 400)
	checkResponse(t, req("PUT", dash, map[string]float64{"reference": 12.25}, a, nil), 200)
	m := direct.traffic.Load()
	view := strings.Repeat("d", 32)
	m.join("private-connection", view, member.Username, "room", "Room", "film")
	const post = "/api/rooms/room/incidents"
	event := incidentReport{Key: 1, Kind: "stall", Cause: "limit", Open: true}
	body := map[string]any{"movie": "film", "connection": "private-connection", "event": event}
	checkResponse(t, req("POST", post, body, a, nil), 409)
	checkResponse(t, req("POST", strings.Replace(post, "/room/", "/wrong/", 1), body, u, nil), 409)
	body["url"] = "not accepted"
	checkResponse(t, req("POST", post, body, u, nil), 400)
	delete(body, "url")
	for i := int64(1); i <= 21; i++ {
		event.Key = i
		body["event"] = event
		checkResponse(t, req("POST", post, body, u, nil), 204)
	}
	event.Open = false
	event.Duration = 1500
	event.Trace = []evidence{{At: 250}}
	body["event"] = event
	checkResponse(t, req("POST", post, body, u, nil), 204)
	w := req("GET", dash+"?compact=1", nil, a, nil)
	checkResponse(t, w, 200)
	var data trafficSnapshot
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data.Reference != 12.25 || len(data.Incidents) != 20 || data.Incidents[0].Open || data.Incidents[0].Duration != 1500 || data.Incidents[19].Key != 2 || data.Series != nil {
		t.Fatal("invalid retention or duplicate report")
	}
	if len(data.Incidents[0].Trace) != 1 {
		t.Fatal("full export missing measurements")
	}
	for _, detail := range []string{"none", data.Incidents[0].ID + "-21"} {
		row := req("GET", dash+"?compact=1&trace="+detail, nil, a, nil)
		if strings.Contains(row.Body.String(), `"trace":`) != (detail != "none") {
			t.Fatal("unexpected historical measurements in panel update")
		}
	}
	if strings.Contains(w.Body.String(), "private-connection") || strings.Contains(w.Body.String(), view) {
		t.Fatal("leaked private connection")
	}
}

func TestRecentEncodeSpeedRequiresThreeFragments(t *testing.T) {
	var j encodeJob
	for i := range j.recent {
		if j.recentSpeed() != 0 {
			t.Fatal("insufficient evidence")
		}
		j.recent[i].duration = 1
		j.recent[i].elapsed = 2
	}
	if j.recentSpeed() != .5 {
		t.Fatal(j.recentSpeed())
	}
}
