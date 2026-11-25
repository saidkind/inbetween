package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	maxVideo    = 8 << 30
	maxSubtitle = 16 << 20
	maxPGS      = 128 << 20
)

type subtitleInfo struct {
	SubtitleName string `json:"subtitleName"`
	SubtitleKind string `json:"subtitleKind,omitempty"`
}

type movie struct {
	subtitleInfo
	ID        string    `json:"id"`
	VideoName string    `json:"videoName"`
	CreatedAt time.Time `json:"createdAt"`
}

type library struct{ dir string }

type inputError struct{ message string }

func (e inputError) Error() string { return e.message }

func jsonResponse(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(value)
}

type httpProblem struct {
	status  int
	message string
}

func (e httpProblem) Error() string { return e.message }

func failure(w http.ResponseWriter, err error) {
	status, message := http.StatusInternalServerError, "服务器未能保存或读取文件，请检查存储空间后重试。"
	var problem httpProblem
	var bad inputError
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &problem):
		status, message = problem.status, problem.message
	case errors.As(err, &tooLarge):
		status, message = http.StatusRequestEntityTooLarge, "上传内容超过大小限制。"
	case errors.Is(err, io.ErrUnexpectedEOF):
		status, message = http.StatusBadRequest, "上传中断，请重新上传。"
	case errors.As(err, &bad):
		status, message = http.StatusBadRequest, bad.Error()
	default:
		log.Printf("movie library: %v", err)
	}
	jsonResponse(w, status, map[string]string{"error": message})
}

var validID = regexp.MustCompile("^[a-f0-9]{32}$")

func readMovie(dir string) (movie, error) {
	var m movie
	data, err := os.ReadFile(filepath.Join(dir, "movie.json"))
	if err == nil {
		err = json.Unmarshal(data, &m)
	}
	return m, err
}

func writeMovie(dir string, m movie) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "movie.json"), data, 0600)
}

func (l library) movies() ([]movie, error) {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return nil, err
	}
	movies := []movie{}
	for _, entry := range entries {
		if !entry.IsDir() || !validID.MatchString(entry.Name()) {
			continue
		}
		m, err := readMovie(filepath.Join(l.dir, entry.Name()))
		if os.IsNotExist(err) {
			if _, statErr := os.Stat(filepath.Join(l.dir, entry.Name())); os.IsNotExist(statErr) {
				continue
			}
		}
		if err != nil {
			return nil, err
		}
		movies = append(movies, m)
	}
	sort.Slice(movies, func(i, j int) bool { return movies[i].CreatedAt.After(movies[j].CreatedAt) })
	return movies, nil
}

func (l library) list(w http.ResponseWriter, r *http.Request) {
	movies, err := l.movies()
	if err != nil {
		failure(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonResponse(w, http.StatusOK, movies)
}

func (l library) upload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxVideo+maxPGS+(128<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		failure(w, inputError{"请使用表单上传电影，可附带一份字幕。"})
		return
	}
	stage, err := os.MkdirTemp(l.dir, ".upload-")
	if err != nil {
		failure(w, err)
		return
	}
	defer os.RemoveAll(stage)
	m := movie{}
	for {
		part, err := reader.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			var tooLarge *http.MaxBytesError
			if !errors.As(err, &tooLarge) {
				err = inputError{"上传中断，请重新上传。"}
			}
			failure(w, err)
			return
		}
		name := filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
		switch {
		case part.FormName() == "video" && m.VideoName == "" && name != ".":
			m.VideoName = name
			err = saveMovie(filepath.Join(stage, "source"), name, part)
		case part.FormName() == "subtitle" && m.SubtitleName == "" && name != ".":
			m.SubtitleName = name
			m.SubtitleKind = formats.Subtitle[extension(name)]
			err = saveSubtitle(r.Context(), stage, name, part)
		default:
			err = inputError{"每次可上传一部电影和最多一份字幕。"}
		}
		if err != nil {
			failure(w, err)
			return
		}
	}
	if m.VideoName == "" {
		failure(w, inputError{"创建放映室需要一部电影。已有电影请在片库中打开后补传字幕。"})
		return
	}
	if err := prepareVideo(r.Context(), stage, formats.Video[extension(m.VideoName)]); err != nil {
		failure(w, err)
		return
	}
	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		failure(w, err)
		return
	}
	m.ID, m.CreatedAt = hex.EncodeToString(id[:]), time.Now().UTC()
	err = writeMovie(stage, m)
	if err == nil {
		err = os.Rename(stage, filepath.Join(l.dir, m.ID))
	}
	if err != nil {
		failure(w, err)
		return
	}
	jsonResponse(w, http.StatusCreated, m)
}

func (l library) media(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(l.dir, id)
	var file, mime string
	switch r.PathValue("kind") {
	case "video":
		file, mime = "video.mp4", "video/mp4"
		if _, err := os.Stat(filepath.Join(dir, file)); errors.Is(err, os.ErrNotExist) {
			file, mime = "video.webm", "video/webm"
		}
	case "subtitles":
		file, mime = "subtitles.vtt", "text/vtt; charset=utf-8"
	case "styled":
		file, mime = "subtitles.ass", "text/plain; charset=utf-8"
	case "pgs":
		file, mime = "subtitles.sup", "application/octet-stream"
	default:
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(streamWriter{w, r.Context()}, r, filepath.Join(dir, file))
}

// Stop sending protected files if the session expires or is revoked during a download.
type streamWriter struct {
	http.ResponseWriter
	ctx context.Context
}

func (w streamWriter) Write(b []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.ResponseWriter.Write(b)
}

func main() {
	addr := flag.String("addr", ":8787", "HTTP listen address")
	dir := flag.String("data", "data", "movie library directory")
	web := flag.String("web", "frontend/dist", "built Vue frontend directory")
	admin := flag.String("init-admin", "", "initialize the first admin locally and exit (password on stdin)")
	flag.Parse()
	if err := os.MkdirAll(*dir, 0700); err != nil {
		log.Fatal(err)
	}
	auth, err := openAccounts(*dir)
	if err != nil {
		log.Fatal(err)
	}
	defer auth.db.Close()
	if *admin != "" {
		if err := auth.initAdmin(*admin); err != nil {
			log.Fatal(err)
		}
		fmt.Println("超管账号已创建。")
		return
	}
	var adminCount int
	if err := auth.db.QueryRow("SELECT COUNT(*) FROM users WHERE role='admin'").Scan(&adminCount); err != nil {
		log.Fatal(err)
	}
	if adminCount == 0 {
		log.Fatal("请先使用相同的数据目录执行 -init-admin admin，设置首个超管账号。")
	}

	for _, tool := range []string{"ffmpeg", "ffprobe"} {
		if _, err := exec.LookPath(tool); err != nil {
			log.Fatalf("请安装包含 ffmpeg 和 ffprobe 的 FFmpeg，并将 %s 加入 PATH", tool)
		}
	}
	if _, err := os.Stat(filepath.Join(*web, "index.html")); err != nil {
		log.Fatal("找不到前端构建，请先运行 npm --prefix frontend ci 和 npm --prefix frontend run build")
	}
	if _, err := os.Stat(filepath.Join(*web, "login", "index.html")); err != nil {
		log.Fatal("找不到登录页，请重新构建前端。")
	}
	handler, err := appHandler(auth, library{*dir}, *web)
	if err != nil {
		log.Fatal(err)
	}
	server := &http.Server{Addr: *addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	fmt.Printf("同步放映室监听 %s\n", *addr)
	log.Fatal(server.ListenAndServe())
}

func appHandler(auth *accounts, l library, web string) (http.Handler, error) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/movies", l.list)
	mux.HandleFunc("POST /api/movies", l.upload)
	mux.HandleFunc("GET /api/movies/{id}/{kind}", l.media)
	rooms, err := openScreenings(auth.db, l)
	if err != nil {
		return nil, err
	}
	mux.HandleFunc("DELETE /api/rooms/{id}", adminOnly(rooms.deleteRoom))
	mux.HandleFunc("DELETE /api/movies/{id}", adminOnly(rooms.deleteMovie))
	mux.HandleFunc("GET /api/rooms", rooms.listRooms)
	mux.HandleFunc("POST /api/rooms", rooms.createRoom)
	mux.HandleFunc("GET /api/rooms/{id}", rooms.detail)
	mux.HandleFunc("PUT /api/rooms/{id}/movie", rooms.selectMovie)
	mux.HandleFunc("GET /api/rooms/{id}/events", rooms.events)
	mux.HandleFunc("GET /api/rooms/{id}/voice", rooms.voice)
	mux.HandleFunc("POST /api/rooms/{id}/control", rooms.control)
	mux.HandleFunc("GET /api/movies/{id}/events", rooms.events)
	mux.HandleFunc("GET /api/movies/{id}/voice", rooms.voice)
	mux.HandleFunc("POST /api/movies/{id}/control", rooms.control)
	mux.HandleFunc("POST /api/movies/{id}/subtitles", rooms.addSubtitle)
	mux.HandleFunc("GET /api/connection", connection)
	mux.HandleFunc("GET /api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		s := currentSession(r)
		jsonResponse(w, 200, struct {
			account
			Expires int64 `json:"expires"`
		}{s.User, s.expires.Unix()})
	})
	mux.HandleFunc("POST /api/auth/logout", auth.logout)
	mux.HandleFunc("POST /api/auth/password", auth.changePassword)
	mux.HandleFunc("GET /api/admin/users", adminOnly(auth.users))
	mux.HandleFunc("POST /api/admin/users", adminOnly(auth.users))
	mux.HandleFunc("PUT /api/admin/users/{id}/password", adminOnly(auth.resetPassword))
	mux.HandleFunc("PUT /api/admin/users/{id}/role", auth.setUserRole)
	mux.HandleFunc("PUT /api/admin/users/{id}/status", adminOnly(auth.setUserStatus))
	mux.Handle("GET /assets/", http.FileServer(http.Dir(web)))
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, filepath.Join(web, "index.html")) })
	mux.HandleFunc("GET /index.html", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/", http.StatusSeeOther) })

	all := http.NewServeMux()
	all.HandleFunc("POST /api/auth/login", auth.login)
	all.Handle("GET /login/", http.StripPrefix("/login", http.FileServer(http.Dir(filepath.Join(web, "login")))))
	all.Handle("/", auth.protect(mux))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if r.Method != "GET" && r.Method != "HEAD" {
			origin := r.Header.Get("Origin")
			u, err := url.Parse(origin)
			if r.Header.Get("Sec-Fetch-Site") == "cross-site" || (origin != "" && (err != nil || !strings.EqualFold(u.Host, r.Host) || (u.Scheme != "http" && u.Scheme != "https"))) {
				authError(w, http.StatusForbidden, "请从放映室页面提交请求。")
				return
			}
		}
		all.ServeHTTP(w, r)
	}), nil
}
