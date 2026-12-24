package server

import (
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"inbetween/internal/auth"
)

// Writers only touch atomic counters. There is no sampling goroutine and no
// telemetry lock on a Write, including when a dashboard is being serialized.
const windowSeconds = 300
const (
	publicPath = iota
	directPath
	localPath
	lanPath
	unknownPath
	pathCount
)

type wireTotals [pathCount]int64
type byteCounts struct {
	bytes [pathCount]atomic.Int64
	wait  atomic.Int64
}
type secondCounts struct {
	at int64
	byteCounts
}
type transferHistory struct {
	total byteCounts
	ring  [windowSeconds + 1]atomic.Pointer[secondCounts]
}

func (h *transferHistory) add(at int64, path int, n int64, wait time.Duration) {
	h.total.bytes[path].Add(n)
	slot := &h.ring[at%int64(len(h.ring))]
	for {
		bucket := slot.Load()
		if bucket != nil && bucket.at > at {
			return
		}
		if bucket == nil || bucket.at != at {
			fresh := &secondCounts{at: at}
			if !slot.CompareAndSwap(bucket, fresh) {
				continue
			}
			bucket = fresh
		}
		bucket.bytes[path].Add(n)
		if wait > 0 {
			bucket.wait.Add(wait.Milliseconds())
		}
		return
	}
}
func (b *byteCounts) read() (v wireTotals) {
	for i := range v {
		v[i] = b.bytes[i].Load()
	}
	return
}
func (h *transferHistory) sample(at int64) (wireTotals, int64) {
	b := h.ring[at%int64(len(h.ring))].Load()
	if b != nil && b.at == at {
		return b.read(), b.wait.Load()
	}
	return wireTotals{}, 0
}
func (v wireTotals) remote() int64 { return v[publicPath] + v[directPath] }
func (v wireTotals) sum() int64    { return v.remote() + v[localPath] + v[lanPath] + v[unknownPath] }
func (v *wireTotals) merge(w wireTotals) {
	for i := range v {
		v[i] += w[i]
	}
}

type trafficMonitor struct {
	host      string
	total     transferHistory
	reference atomic.Int64 // thousandths of a megabit per second
	mu        sync.Mutex
	viewers   map[string]*trafficViewer
	live      map[string]*trafficViewer
	markers   []trafficMarker
	incidents []trafficIncident
}
type viewerKey struct {
	ID   string `json:"id"`
	User string `json:"user"`
	Room string `json:"room"`
	Name string `json:"name"`
}
type trafficViewer struct {
	viewerKey
	movie, view, connection string
	seen                    time.Time
	history                 transferHistory
	sample                  viewerSample
	lastPath                atomic.Int32 // 1-based. Zero means no video written yet.
	expiry                  *time.Timer
}
type viewerSample struct {
	State    string   `json:"state"`
	Quality  string   `json:"quality"`
	Route    string   `json:"route"`
	Position float64  `json:"position"`
	Ahead    float64  `json:"ahead"`
	Queued   float64  `json:"queued"`
	Limit    int      `json:"limit"`
	Speed    *float64 `json:"speed"`
}
type trafficMarker struct {
	ID     string       `json:"id"`
	At     int64        `json:"at"`
	Kind   string       `json:"kind"`
	Value  string       `json:"value"`
	Sample viewerSample `json:"sample"`
}

func newTraffic(origin string) *trafficMonitor {
	t := &trafficMonitor{viewers: map[string]*trafficViewer{}, live: map[string]*trafficViewer{}}
	if u, err := url.Parse(origin); err == nil {
		t.host = u.Host
	}
	return t
}

func (t *trafficMonitor) path(r *http.Request, direct bool) int {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return unknownPath
	}
	ip := net.ParseIP(strings.SplitN(host, "%", 2)[0])
	if ip == nil {
		return unknownPath
	}
	// TCP forwarding from the configured room origin can arrive over loopback.
	if !direct && r.TLS != nil && t.host != "" && strings.EqualFold(r.Host, t.host) {
		return publicPath
	}
	if ip.IsLoopback() {
		if direct {
			return localPath
		}
		h := r.URL.Hostname()
		if r.Host != "" {
			h = (&url.URL{Host: r.Host}).Hostname()
		}
		if strings.EqualFold(h, "localhost") || net.ParseIP(h).IsLoopback() {
			return localPath
		}
		return unknownPath
	}
	if ip.IsPrivate() || ip.IsLinkLocalUnicast() {
		return lanPath
	}
	if !ip.IsGlobalUnicast() {
		return unknownPath
	}
	if direct {
		return directPath
	}
	return publicPath
}

// The browser's per-page hint is not a credential. Bind it only after an
// authenticated room SSE join. A video request never creates an identity.
func (t *trafficMonitor) join(connection, view, user, room, name, movie string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if old := t.live[connection]; old != nil {
		if old.movie == movie {
			return
		}
		t.leaveLocked(old)
	}
	if movie == "" {
		return
	}
	if !validID.MatchString(view) {
		view = ""
	}
	if view != "" {
		for _, v := range t.viewers {
			if v.view == view && v.User == user && v.Room == room && v.movie == movie && v.connection == "" {
				v.connection = connection
				v.expiry.Stop()
				v.expiry = nil
				t.live[connection] = v
				return
			}
		}
	}
	v := &trafficViewer{viewerKey: viewerKey{mediaID(), user, room, name}, connection: connection, view: view, movie: movie}
	t.viewers[v.ID] = v
	t.live[connection] = v
}
func (t *trafficMonitor) leaveLocked(v *trafficViewer) {
	delete(t.live, v.connection)
	v.connection = ""
	// A previous expiry can already be running while the viewer reconnects.
	var expiry *time.Timer
	expiry = time.AfterFunc(windowSeconds*time.Second, func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if v.connection == "" && v.expiry == expiry {
			delete(t.viewers, v.ID)
		}
	})
	v.expiry = expiry
}
func (t *trafficMonitor) leave(connection string) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if v := t.live[connection]; v != nil {
		t.leaveLocked(v)
	}
}

type meteredVideo struct {
	http.ResponseWriter
	all    *transferHistory
	viewer *trafficViewer
	path   int
	status int
}

func (t *trafficMonitor) wrap(w http.ResponseWriter, r *http.Request, direct bool, connection string) *meteredVideo {
	m := &meteredVideo{ResponseWriter: w, status: 200}
	if t == nil {
		return m
	}
	m.all = &t.total
	m.path = t.path(r, direct)
	user, movie := auth.CurrentUser(r).Username, r.PathValue("id")
	view := r.URL.Query().Get("view")
	t.mu.Lock()
	defer t.mu.Unlock()
	v := t.live[connection]
	if connection == "" && validID.MatchString(view) {
		for _, row := range t.live {
			if row.view == view && row.User == user && row.movie == movie {
				if v != nil {
					return m
				} // ambiguous association
				v = row
			}
		}
	}
	if v != nil && v.User == user && v.movie == movie {
		m.viewer = v
	}
	return m
}
func (w *meteredVideo) WriteHeader(status int) {
	w.status = status
	w.ResponseWriter.WriteHeader(status)
}
func (w *meteredVideo) Write(b []byte) (int, error) {
	n, err := w.ResponseWriter.Write(b)
	if n > 0 && w.all != nil && (w.status == 200 || w.status == 206) {
		at := time.Now().Unix()
		w.all.add(at, w.path, int64(n), 0)
		if w.viewer != nil {
			w.viewer.history.add(at, w.path, int64(n), 0)
			w.viewer.lastPath.Store(int32(w.path + 1))
		}
	}
	return n, err
}

var qualityLabel = regexp.MustCompile(`^(原画|[0-9]+(\.[0-9]+)? Mbps)$`)

func (t *trafficMonitor) note(connection string, input watchReport, now time.Time, h http.Header) {
	if t == nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	v := t.live[connection]
	if v == nil || v.movie != input.MovieID {
		return
	}
	mark := func(kind, value string) {
		t.markers = append(t.markers, trafficMarker{v.ID, now.UnixMilli(), kind, value, v.sample})
		if len(t.markers) > 256 {
			t.markers = t.markers[1:]
		}
	}
	if !qualityLabel.MatchString(input.Quality) {
		input.Quality = ""
	}
	old := v.sample
	route := input.Route
	switch route {
	case "server", "direct", "fallback", "checking":
	default:
		route = ""
	}
	v.seen = now
	v.sample = viewerSample{input.State, input.Quality, route, input.Position, input.Ahead, min(31536000, max(0, input.Queued)), input.Limit, input.Speed}
	if old.Quality != "" && input.Quality != "" && old.Quality != input.Quality {
		mark("quality", input.Quality)
	}
	if old.Route != "" && old.Route != "checking" && route != "checking" && old.Route != route {
		mark("route", route)
	}
	// Private response headers are returned only to the sending tab. No event
	// is broadcast and no observation triggers a room state update.
	at := now.Unix()
	var wait, sent int64
	for i := int64(1); i <= 3; i++ {
		b, ms := v.history.sample(at - i)
		wait += ms
		sent += b.sum()
	}
	h.Set("X-Video-Wait-Ms", strconv.FormatInt(wait, 10))
	h.Set("X-Video-Sent-Bps", strconv.FormatInt(sent/3, 10))
	if t.congested(v, at, now) {
		h.Set("X-Video-Pressure", "1")
	}
}
func (t *trafficMonitor) congested(v *trafficViewer, at int64, now time.Time) bool {
	limit := t.reference.Load() * 1000
	if limit == 0 {
		return false
	}
	for i := int64(1); i <= 3; i++ {
		totals, _ := t.total.sample(at - i)
		if totals.remote()*8 < limit*9/10 {
			return false
		}
	}
	slow := 0
	own := false
	for _, row := range t.live {
		if now.Sub(row.seen) > 5*time.Second || row.sample.Limit > 0 || row.sample.Ahead >= 2 || row.sample.State != "buffering" {
			continue
		}
		for i := int64(1); i <= 5; i++ {
			totals, _ := row.history.sample(at - i)
			if totals.remote() > 0 {
				slow++
				own = own || row == v
				break
			}
		}
	}
	return own && slow >= 2
}
