package server

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"

	"inbetween/internal/auth"
	"inbetween/internal/httpx"
)

// Served on an IPv6-only TLS listener. Login, room controls and invitations stay on the main origin.
type DirectMedia struct {
	Origin  string
	tickets *auth.MediaTickets
	handler http.Handler
	traffic atomic.Pointer[trafficMonitor]
}

// HTTPSOrigin accepts the public address of a listener, without a path or credentials.
func HTTPSOrigin(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" ||
		strings.Contains(u.Hostname(), "%") {
		return nil, errors.New("入口地址须为 HTTPS 域名或 IP 地址，可含端口")
	}
	u.Path = ""
	return u, nil
}

func NewDirectMedia(accounts *auth.Service, dir, address string) (*DirectMedia, error) {
	u, err := HTTPSOrigin(address)
	if err != nil || net.ParseIP(u.Hostname()).To4() != nil {
		return nil, errors.New("直连地址须为 HTTPS 域名或带方括号的 IPv6 地址，可含端口")
	}
	tickets, err := auth.NewMediaTickets(accounts)
	if err != nil {
		return nil, err
	}
	d := &DirectMedia{Origin: "https://" + u.Host, tickets: tickets}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("IPv6 直连入口已连接。请返回原邀请链接观看电影。"))
	})
	mux.Handle("GET /api/movies/{id}/video", tickets.Protect(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("kind", "video")
		l := library{dir: dir}
		if t := d.traffic.Load(); t != nil {
			w = t.wrap(w, r, true, "")
		}
		l.media(w, r)
	})))
	d.handler = mux
	return d, nil
}

func (d *DirectMedia) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Vary", "Origin")
	// Every media response additionally requires a signed ticket for this exact origin.
	if origin := r.Header.Get("Origin"); origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Expose-Headers", "Content-Range")
	}
	d.handler.ServeHTTP(w, r)
}

func (d *DirectMedia) issue(w http.ResponseWriter, r *http.Request) {
	if d == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	id, origin := r.PathValue("id"), r.Header.Get("Origin")
	if !validID.MatchString(id) || origin == "" || origin == "null" {
		httpx.Error(w, http.StatusBadRequest, "缺少影片或页面来源。")
		return
	}
	ticket, expires := d.tickets.Issue(r, id, origin)
	httpx.JSON(w, http.StatusOK, map[string]any{"origin": d.Origin, "ticket": ticket, "expires": expires})
}
