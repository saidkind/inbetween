package server

import (
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"

	"inbetween/internal/auth"
	"inbetween/internal/httpx"
)

// Only fixed diagnostic codes and numeric observations cross the wire.
// Never accept a log line, a media URL, or a client-supplied identity.
type evidence struct {
	At        int64    `json:"at"`
	Position  float64  `json:"position"`
	Ahead     float64  `json:"ahead"`
	Queued    float64  `json:"queued"`
	Download  *float64 `json:"download"`
	Upload    *float64 `json:"upload"`
	Rate      float64  `json:"rate"`
	Limit     int      `json:"limit"`
	Wait      int      `json:"wait"`
	Encode    float64  `json:"encode"`
	Dropped   *int     `json:"dropped"`
	Seq       int      `json:"seq"`
	Pending   int      `json:"pending"`
	First     int      `json:"first"`
	Received  int      `json:"received"`
	Append    int      `json:"append"`
	Generated int      `json:"generated"`
	Ready     int      `json:"ready"`
	Retries   int      `json:"retries"`
	Blocked   *int     `json:"blocked"`
	Offset    *int64   `json:"offset,omitempty"`
	Bytes     int64    `json:"bytes,omitempty"`
	Request   int      `json:"request"`
	Frame     *float64 `json:"frame"`
	Hidden    bool     `json:"hidden"`
	Pip       bool     `json:"pip"`
	Sync      bool     `json:"sync"`
	Pressure  bool     `json:"pressure"`
	Missing   bool     `json:"missing"`
	Held      bool     `json:"held"`
	Reused    bool     `json:"reused"`
}
type incidentReport struct {
	Key      int64      `json:"key"`
	Age      int64      `json:"age"`
	Kind     string     `json:"kind"`
	Cause    string     `json:"cause"`
	Duration int64      `json:"duration"`
	Open     bool       `json:"open"`
	Synced   bool       `json:"synced"`
	Sample   evidence   `json:"sample"`
	Trace    []evidence `json:"trace,omitempty"`
}
type trafficIncident struct {
	viewerKey
	incidentReport
	At int64 `json:"at"`
}

func validReport(r incidentReport) bool {
	if r.Age < 0 || r.Age > 24*3600000 || r.Key <= 0 || r.Duration < 0 || len(r.Trace) > 48 {
		return false
	}
	switch r.Kind {
	case "stall", "manual", "seek", "switch", "offline", "failure":
	default:
		return false
	}
	switch r.Cause {
	case "limit", "encoding", "cache", "busy", "expired", "pressure", "network", "timeout", "offline", "append", "quota", "sequence", "decode", "frames", "unknown", "switch", "seek", "interrupted", "waiting":
	default:
		return false
	}
	return true
}

func (s *screenings) reportIncident(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Connection string         `json:"connection"`
		Movie      string         `json:"movie"`
		Event      incidentReport `json:"event"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&body) != nil || !errors.Is(decoder.Decode(&struct{}{}), io.EOF) || !validReport(body.Event) {
		httpx.Error(w, 400, "诊断记录无效。")
		return
	}
	t := s.traffic
	t.mu.Lock()
	v := t.live[body.Connection]
	if v == nil || v.User != auth.CurrentUser(r).Username || v.Room != r.PathValue("id") || v.movie != body.Movie {
		t.mu.Unlock()
		httpx.Error(w, 409, "观影连接已更新。")
		return
	}
	ev := trafficIncident{v.viewerKey, body.Event, time.Now().UnixMilli() - body.Event.Age}
	// A retry after reconnection updates the same event. The observation
	// window may grow until ten seconds after playback resumes.
	found := false
	for i, prev := range t.incidents {
		if prev.ID == v.ID && prev.Key == ev.Key {
			found = true
			ev.At = prev.At
			if (!ev.Open || prev.Open) && len(ev.Trace) >= len(prev.Trace) {
				t.incidents[i] = ev
			}
			break
		}
	}
	if !found {
		t.incidents = append(t.incidents, ev)
		if len(t.incidents) > 20 {
			t.incidents = t.incidents[1:]
		}
	}
	t.mu.Unlock()
	w.WriteHeader(204)
}

type trafficLine struct {
	viewerKey
	viewerSample
	Path    int        `json:"path"`
	Live    bool       `json:"live"`
	Fresh   bool       `json:"fresh"`
	Current wireTotals `json:"current"`
	Total   wireTotals `json:"total"`
}
type trafficSnapshot struct {
	Now       int64             `json:"now"`
	Reference float64           `json:"reference"`
	Viewers   []trafficLine     `json:"viewers"`
	Incidents []trafficIncident `json:"incidents"`
	Markers   []trafficMarker   `json:"markers"`
	// Each bucket contains bytes in the order public, IPv6, loopback,
	// LAN, unclassified. Exclude the current incomplete second.
	Series  []wireTotals `json:"series,omitempty"`
	Total   wireTotals   `json:"total"`
	Current wireTotals   `json:"current"`
}

func (t *trafficMonitor) dashboard(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	room, user, viewer := q.Get("room"), q.Get("user"), q.Get("viewer")
	compact := q.Get("compact") == "1"
	trace := q.Get("trace")
	match := func(v viewerKey) bool {
		return (room == "" || room == v.Room) && (user == "" || user == v.User) && (viewer == "" || viewer == v.ID)
	}
	now := time.Now()
	at := now.Unix()
	out := trafficSnapshot{Now: at * 1000, Reference: float64(t.reference.Load()) / 1000, Viewers: []trafficLine{}, Markers: []trafficMarker{}, Incidents: []trafficIncident{}}
	// Copy references under lock, then do all history reads and JSON work
	// independently of playback handlers and incoming observation requests.
	t.mu.Lock()
	histories := map[string]*transferHistory{}
	for _, v := range t.viewers {
		if !match(v.viewerKey) {
			continue
		}
		histories[v.ID] = &v.history
		out.Viewers = append(out.Viewers, trafficLine{viewerKey: v.viewerKey, viewerSample: v.sample, Path: int(v.lastPath.Load()) - 1, Live: v.connection != "", Fresh: now.Sub(v.seen) < 5*time.Second})
	}
	for _, ev := range t.incidents {
		if match(ev.viewerKey) {
			// The live panel only needs the expanded row's trace. A full
			// export includes all pre- and post-event samples.
			if trace != "" && trace != ev.ID+"-"+strconv.FormatInt(ev.Key, 10) {
				ev.Trace = nil
			}
			out.Incidents = append(out.Incidents, ev)
		}
	}
	for _, m := range t.markers {
		if !compact && m.At >= (at-windowSeconds)*1000 && histories[m.ID] != nil {
			out.Markers = append(out.Markers, m)
		}
	}
	t.mu.Unlock()
	slices.Reverse(out.Incidents)
	sort.Slice(out.Viewers, func(i, j int) bool { return out.Viewers[i].ID < out.Viewers[j].ID })
	if !compact {
		out.Series = make([]wireTotals, windowSeconds)
	}
	all := room == "" && user == "" && viewer == ""
	accumulate := func(h *transferHistory) {
		out.Total.merge(h.total.read())
		for i := range out.Series {
			data, _ := h.sample(at - windowSeconds + int64(i))
			out.Series[i].merge(data)
		}
		current, _ := h.sample(at - 1)
		out.Current.merge(current)
	}
	if all {
		accumulate(&t.total)
	}
	for i, line := range out.Viewers {
		h := histories[line.ID]
		out.Viewers[i].Current, _ = h.sample(at - 1)
		out.Viewers[i].Total = h.total.read()
		if !all {
			accumulate(h)
		}
	}
	httpx.JSON(w, 200, out)
}
func (s *screenings) registerTraffic(mux *http.ServeMux) {
	t := s.traffic
	var kbps int64
	if s.db.QueryRow("SELECT value FROM settings WHERE key='uplink_kbps'").Scan(&kbps) == nil && kbps > 0 {
		t.reference.Store(kbps)
	}
	mux.HandleFunc("POST /api/rooms/{id}/incidents", s.reportIncident)
	mux.HandleFunc("GET /api/admin/traffic", auth.RequireAdmin(t.dashboard))
	mux.HandleFunc("PUT /api/admin/traffic", auth.RequireAdmin(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Reference *float64 `json:"reference"`
		}
		if !httpx.ReadJSON(w, r, &body, "上行带宽参考值无效。") {
			return
		}
		if body.Reference == nil || *body.Reference < 0 || *body.Reference > 1000000 {
			httpx.Error(w, 400, "请输入有效的上行带宽。")
			return
		}
		n := int64(math.Round(*body.Reference * 1000))
		if _, err := s.db.Exec(`INSERT INTO settings(key,value) VALUES('uplink_kbps',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, n); err != nil {
			httpx.Failure(w, err)
			return
		}
		t.reference.Store(n)
		httpx.JSON(w, 200, map[string]float64{"reference": float64(n) / 1000})
	}))
}
