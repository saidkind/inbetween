package server

import (
	"database/sql"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"

	"inbetween/internal/auth"
	"inbetween/internal/httpx"
	"inbetween/internal/settings"
)

func NewHandler(db *sql.DB, accounts *auth.Service, dataDir, web string) (http.Handler, error) {
	return NewRoomHandler(db, accounts, dataDir, web, nil, "", false)
}

func NewRoomHandler(db *sql.DB, accounts *auth.Service, dataDir, web string, direct *DirectMedia, publicOrigin string, disableQuality bool) (http.Handler, error) {
	store, err := settings.Open(db)
	if err != nil {
		return nil, err
	}
	traffic := newTraffic(publicOrigin)
	disk, err := newStorage(dataDir, store)
	if err != nil {
		return nil, err
	}
	l := library{dir: dataDir, settings: store, traffic: traffic, storage: disk}
	if direct != nil {
		direct.traffic.Store(traffic)
	}
	// A conversion that was running when the server stopped is resumed before
	// the library is served, so no movie stays stuck as "processing".
	l.resumeConversions()
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/movies/{id}/direct", direct.issue)
	mux.HandleFunc("GET /api/movies", l.list)
	mux.HandleFunc("POST /api/movies", l.upload)
	mux.HandleFunc("POST /api/movies/preflight", l.preflight)
	mux.HandleFunc("GET /api/conversions", l.conversions)
	mux.HandleFunc("POST /api/movies/{id}/conversion/retry", l.retryConversion)
	mux.HandleFunc("GET /api/movies/{id}/{kind}", l.media)
	mux.HandleFunc("GET /api/movies/{id}/subtitles/{track}", l.subtitleFile)
	mux.HandleFunc("GET /api/movies/{id}/stream", l.streamInfo)
	mux.HandleFunc("GET /api/movies/{id}/preview", l.preview)
	settingsAPI := serverSettings{store: store, roomOrigin: publicOrigin}
	mux.HandleFunc("GET /api/settings", settingsAPI.read)
	mux.HandleFunc("PUT /api/admin/settings", auth.RequireAdmin(settingsAPI.update))
	rooms, err := openScreenings(db, l)
	if err != nil {
		return nil, err
	}
	rooms.registerQuality(mux)
	rooms.registerStorage(mux)
	rooms.registerTraffic(mux)
	rooms.pool.disabled = disableQuality
	mux.HandleFunc("DELETE /api/rooms/{id}", auth.RequireAdmin(rooms.deleteRoom))
	mux.HandleFunc("DELETE /api/movies/{id}", auth.RequireAdmin(rooms.deleteMovie))
	mux.HandleFunc("GET /api/rooms", rooms.listRooms)
	mux.HandleFunc("POST /api/rooms", rooms.createRoom)
	mux.HandleFunc("GET /api/rooms/{id}", rooms.detail)
	mux.HandleFunc("PUT /api/rooms/{id}/movie", rooms.selectMovie)
	mux.HandleFunc("GET /api/rooms/{id}/events", rooms.events)
	mux.HandleFunc("GET /api/rooms/{id}/chat", rooms.chatStream)
	mux.HandleFunc("GET /api/rooms/{id}/messages", rooms.listMessages)
	mux.HandleFunc("POST /api/rooms/{id}/messages", rooms.postMessage)
	mux.HandleFunc("DELETE /api/rooms/{id}/messages/{message}", auth.RequireAdmin(rooms.deleteMessage))
	mux.HandleFunc("GET /api/rooms/{id}/voice", rooms.voice)
	mux.HandleFunc("POST /api/rooms/{id}/control", rooms.control)
	mux.HandleFunc("POST /api/rooms/{id}/watch", rooms.reportWatch)
	mux.HandleFunc("GET /api/movies/{id}/events", rooms.events)
	mux.HandleFunc("GET /api/movies/{id}/voice", rooms.voice)
	mux.HandleFunc("POST /api/movies/{id}/control", rooms.control)
	mux.HandleFunc("POST /api/movies/{id}/subtitles", rooms.addSubtitle)
	mux.HandleFunc("GET /api/connection", connection)
	mux.HandleFunc("PUT /api/auth/profile", rooms.updateProfile)
	mux.HandleFunc("GET /api/users/{id}/avatar/{hash}", rooms.avatar)
	accounts.RegisterRoutes(mux)
	mux.Handle("GET /assets/", http.FileServer(http.Dir(web)))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, filepath.Join(web, "index.html")) })
	mux.HandleFunc("GET /index.html", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/", http.StatusSeeOther) })

	all := http.NewServeMux()
	all.HandleFunc("POST /api/auth/login", accounts.Login)
	all.Handle("GET /login/", http.StripPrefix("/login", http.FileServer(http.Dir(filepath.Join(web, "login")))))
	all.Handle("/", accounts.Protect(mux))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != "GET" && r.Method != "HEAD" {
			origin := r.Header.Get("Origin")
			u, err := url.Parse(origin)
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" || (origin != "" && (err != nil || !strings.EqualFold(u.Host, r.Host) || (u.Scheme != "http" && u.Scheme != "https"))) {
				httpx.Error(w, http.StatusForbidden, "请从放映室页面提交请求。")
				return
			}
		}
		all.ServeHTTP(w, r)
	}), nil
}
