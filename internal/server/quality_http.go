package server

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"inbetween/internal/auth"
	"inbetween/internal/httpx"
	"inbetween/internal/media"
)

// Shared by both sources during a handoff, every retry and every range.
type bandwidth struct {
	mu        sync.Mutex
	rate      int
	remaining float64
	at        time.Time
	revision  uint64
}

func (b *bandwidth) set(rate int, revision uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if revision < b.revision || (revision == b.revision && b.rate != rate && revision != 0) {
		return false
	}
	b.revision = revision
	if rate != b.rate {
		b.rate = rate
		b.remaining = 0
		b.at = time.Now()
	}
	return true
}

func (b *bandwidth) wait(ctx context.Context, n int) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.mu.Lock()
		rate := float64(b.rate)
		if rate == 0 {
			b.mu.Unlock()
			return nil
		}
		now := time.Now()
		b.remaining = min(rate/4, b.remaining+now.Sub(b.at).Seconds()*rate)
		b.at = now
		if b.remaining >= float64(n) {
			b.remaining -= float64(n)
			b.mu.Unlock()
			return nil
		}
		delay := time.Duration((float64(n) - b.remaining) / rate * float64(time.Second))
		b.mu.Unlock()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
}

type limitedResponse struct {
	http.ResponseWriter
	ctx     context.Context
	session *mediaSession
}

func (w limitedResponse) Write(data []byte) (int, error) {
	written := 0
	for len(data) > 0 {
		size := min(len(data), 32*1024)
		started := time.Now()
		if err := w.session.budget.wait(w.ctx, size); err != nil {
			return written, err
		}
		if meter, ok := w.ResponseWriter.(*meteredVideo); ok && meter.viewer != nil {
			if elapsed := time.Since(started); elapsed >= time.Millisecond {
				meter.viewer.history.add(time.Now().Unix(), meter.path, 0, elapsed)
			}
		}
		n, err := w.ResponseWriter.Write(data[:size])
		written += n
		w.session.sent.Add(int64(n))
		if err != nil {
			return written, err
		}
		if n != size {
			return written, io.ErrShortWrite
		}
		data = data[size:]
	}
	return written, nil
}

type playbackRequest struct {
	Audio      int     `json:"audioId,omitempty"`
	Room       string  `json:"room"`
	Connection string  `json:"connection"`
	Profile    string  `json:"profile"`
	Version    string  `json:"version"`
	Position   float64 `json:"position"`
	Limit      int     `json:"limit"`
	Request    string  `json:"request"`
	Revision   uint64  `json:"revision"`
}

func validLimit(rate int) bool {
	switch rate {
	case 0, 250000, 500000, 1000000, 2000000, 4000000:
		return true
	}
	return false
}

func (s *screenings) registerQuality(mux *http.ServeMux) {
	if s.storage != nil {
		s.pool = s.storage.pool
	} else {
		s.pool = newQualityPool(s.dir)
	}
	mux.HandleFunc("GET /api/movies/{id}/qualities", s.qualities)
	mux.HandleFunc("POST /api/movies/{id}/playbacks", s.createPlayback)
	const path = "/api/movies/{id}/playbacks/{sid}"
	for _, suffix := range []string{"/manifest", "/status", "/init", "/source", "/segments/{seq}"} {
		mux.HandleFunc("GET "+path+suffix, s.servePlayback)
	}
	mux.HandleFunc("PATCH "+path, s.servePlayback)
	mux.HandleFunc("DELETE "+path, s.servePlayback)
}

func (s *screenings) inspect(r *http.Request) (media.QualityInfo, string, error) {
	id := r.PathValue("id")
	m, err := s.libraryMovie(id)
	if err != nil {
		return media.QualityInfo{}, "", err
	}
	if s.pool.disabled && m.Stream != streamOriginal {
		return media.QualityInfo{}, "", httpx.Problem{Status: 503, Message: "服务器已关闭画质切换与下载限速。"}
	}
	path := filepath.Join(s.dir, id, "video.mp4")
	if m.Stream == streamOriginal {
		path = filepath.Join(s.dir, id, originalFile)
	}
	stat, err := os.Stat(path)
	if err != nil {
		return media.QualityInfo{}, "", httpx.InputError("这部影片目前仅支持普通播放。")
	}
	version := fmt.Sprintf("%x-%x", stat.Size(), stat.ModTime().UnixNano())
	p := s.pool
	// Opening the panel in several browsers must not launch competing
	// benchmarks of the same file. Waiters retry if the first viewer leaves.
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	for {
		p.mu.Lock()
		if info, found := p.info[id]; found && info.Version == version {
			p.mu.Unlock()
			return info, path, nil
		}
		if wait := p.probing[id]; wait != nil {
			p.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				return media.QualityInfo{}, "", httpx.Problem{Status: 503, Message: "画质检测超时，请稍后重试。"}
			}
		}
		wait := make(chan struct{})
		p.probing[id] = wait
		p.mu.Unlock()
		var info media.QualityInfo
		if m.Stream == streamOriginal {
			info, err = media.InspectOriginal(ctx, path, m.VideoName, version)
			if err == nil && info.AudioCount != len(m.AudioTracks) {
				err = httpx.InputError("原片音轨发生变化，请重新导入影片。")
			}
			if p.disabled && err == nil {
				info.Locked = true
				for i, q := range info.Options {
					if q.ID == "compatible" {
						info.Options = info.Options[:i+1]
						break
					}
				}
			}
		} else {
			info, err = media.InspectQuality(ctx, path, version)
		}
		p.mu.Lock()
		if err == nil {
			p.info[id] = info
		}
		delete(p.probing, id)
		close(wait)
		p.mu.Unlock()
		if err != nil && ctx.Err() != nil {
			err = httpx.Problem{Status: 503, Message: "画质检测超时，请稍后重试。"}
		}
		return info, path, err
	}
}

func (s *screenings) qualities(w http.ResponseWriter, r *http.Request) {
	info, _, err := s.inspect(r)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	httpx.JSON(w, 200, info)
}

func (rm *room) ownsMedia(connection, user, movie string) bool {
	peer := rm.connections[connection]
	return !rm.deleted && peer != nil && peer.name == user && rm.movie.ID == movie
}

func (s *screenings) createPlayback(w http.ResponseWriter, r *http.Request) {
	var req playbackRequest
	if !httpx.ReadJSON(w, r, &req, "播放设置无效。") {
		return
	}
	if !validLimit(req.Limit) || req.Request == "" || len(req.Request) > 80 || req.Revision == 0 {
		httpx.Error(w, 400, "限速或请求编号无效。")
		return
	}
	id := r.PathValue("id")
	name := auth.CurrentUser(r).Username
	rm, ok := s.find(req.Room)
	if !ok {
		http.NotFound(w, r)
		return
	}
	info, path, err := s.inspect(r)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	if info.Version != req.Version || req.Position < 0 || req.Position > info.Duration+.1 {
		httpx.Error(w, 409, "片源或播放位置已变化，请重新选择。")
		return
	}
	if info.Locked && req.Limit != 0 {
		httpx.Error(w, 422, "服务器已关闭下载限速。")
		return
	}
	var q media.Quality
	for _, option := range info.Options {
		if option.ID == req.Profile {
			q = option
		}
	}
	if q.ID == "" {
		httpx.Error(w, 422, "此影片不支持所选档位。")
		return
	}
	if err := info.SelectEncoder(r.Context(), q.ID); err != nil {
		httpx.Failure(w, err)
		return
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if !rm.ownsMedia(req.Connection, name, id) {
		httpx.Error(w, 409, "房间连接已更新，请重试。")
		return
	}
	if req.Audio != rm.selectedAudio() {
		httpx.Error(w, 409, "房间音轨已更新，请重试。")
		return
	}
	p := s.pool
	p.mu.Lock()
	defer p.mu.Unlock()
	count := 0
	for _, session := range p.sessions {
		if session.connection != req.Connection {
			continue
		}
		if session.request == req.Request && session.movie == id {
			httpx.JSON(w, 200, map[string]string{"id": session.sid})
			return
		}
		count++
	}
	if count >= 2 {
		httpx.Error(w, 429, "正在切换画质，请稍后重试。")
		return
	}
	budget := p.budgets[req.Connection]
	if budget == nil {
		budget = &bandwidth{}
		p.budgets[req.Connection] = budget
	}
	// Admission and PATCH both hold p.mu. Reject a stale operation before
	// acquiring a worker, and change the active budget only on success.
	if req.Revision <= budget.revision {
		httpx.Error(w, 409, "限速设置已更新。")
		return
	}
	job, err := p.acquireLocked(id, path, info, q, req.Position)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	budget.set(req.Limit, req.Revision)
	ctx, cancel := context.WithCancel(context.Background())
	session := &mediaSession{
		audio: req.Audio, sid: mediaID(), movie: id, room: req.Room, connection: req.Connection, user: name,
		version: info.Version, quality: q, job: job, budget: budget, position: req.Position,
		request: req.Request, ctx: ctx, cancel: cancel, expire: time.Now().Add(leaseTime),
		reused: job != nil && job.last > 0,
	}
	p.sessions[session.sid] = session
	if !p.sweeping {
		p.sweeping = true
		time.AfterFunc(3*time.Second, p.sweep)
	}
	httpx.JSON(w, 201, map[string]string{"id": session.sid})
}

func (s *screenings) servePlayback(w http.ResponseWriter, r *http.Request) {
	p := s.pool
	p.mu.Lock()
	sess := p.sessions[r.PathValue("sid")]
	p.mu.Unlock()
	if sess == nil && r.Method == "DELETE" {
		w.WriteHeader(204)
		return
	}
	if sess == nil || sess.movie != r.PathValue("id") || sess.user != auth.CurrentUser(r).Username {
		httpx.Error(w, 410, "播放连接已失效，请重试。")
		return
	}
	rm, ok := s.find(sess.room)
	if !ok {
		http.NotFound(w, r)
		return
	}
	rm.mu.Lock()
	valid := rm.ownsMedia(sess.connection, sess.user, sess.movie)
	rm.mu.Unlock()
	if !valid {
		httpx.Error(w, 409, "房间状态已变化。")
		return
	}
	var change struct {
		Limit    *int     `json:"limit"`
		Revision uint64   `json:"revision"`
		Position *float64 `json:"position"`
	}
	if r.Method == "PATCH" && !httpx.ReadJSON(w, r, &change, "播放设置无效。") {
		return
	}
	p.mu.Lock()
	if p.sessions[sess.sid] != sess || time.Now().After(sess.expire) || p.info[sess.movie].Version != sess.version {
		p.mu.Unlock()
		httpx.Error(w, 410, "播放连接已过期。")
		return
	}
	sess.expire = time.Now().Add(leaseTime)
	j := sess.job
	switch r.Method {
	case "DELETE":
		p.releaseLocked(sess)
		p.mu.Unlock()
		w.WriteHeader(204)
		return
	case "PATCH":
		if p.disabled && change.Limit != nil && *change.Limit != 0 {
			p.mu.Unlock()
			httpx.Error(w, 422, "服务器已关闭下载限速。")
			return
		}
		if change.Limit != nil && (!validLimit(*change.Limit) || change.Revision == 0 || !sess.budget.set(*change.Limit, change.Revision)) {
			p.mu.Unlock()
			httpx.Error(w, 409, "限速设置已更新。")
			return
		}
		if change.Position != nil && *change.Position >= 0 && *change.Position <= p.info[sess.movie].Duration+.1 {
			sess.position = *change.Position
		}
		p.mu.Unlock()
		w.WriteHeader(204)
		return
	}
	action := filepath.Base(r.URL.Path)
	if action == "status" && j != nil {
		fields := map[string]any{"run": j.id, "recentSpeed": j.recentSpeed(), "produced": j.produced, "held": j.held, "finished": j.done && !j.failed, "failed": j.failed, "reused": sess.reused}
		p.mu.Unlock()
		httpx.JSON(w, 200, fields)
		return
	}
	if action == "manifest" && j != nil {
		if j.busy {
			p.mu.Unlock()
			httpx.Error(w, 429, "服务器正在处理其他影片，请稍后重试。")
			return
		}
		if j.failed {
			failure := j.failure
			p.mu.Unlock()
			if failure != "" {
				w.Header().Set("X-Video-Failure", failure)
			}
			httpx.Error(w, 503, "转码中断或时间轴异常，请重试或选择其他档位。")
			return
		}
		from, _ := strconv.Atoi(r.URL.Query().Get("from"))
		from = max(1, from)
		parts := make([]media.Fragment, 0, 12)
		if from > j.last+1 || (r.URL.Query().Has("from") && from <= j.last && j.parts[from] == nil) {
			p.mu.Unlock()
			httpx.Error(w, 410, "视频分片已过期，请重试。")
			return
		}
		for i := from; i <= j.last && len(parts) < 12; i++ {
			if part := j.parts[i]; part != nil && (r.URL.Query().Has("from") || part.End > sess.position-.25) {
				parts = append(parts, part.selected(sess.audio))
			}
		}
		var init media.Fragment
		if j.parts[0] != nil {
			init = j.parts[0].selected(sess.audio)
		}
		done := j.done && (j.last < from || len(parts) == 0)
		if len(parts) > 0 {
			done = j.done && parts[len(parts)-1].Seq == j.last
		}
		response := map[string]any{
			"run": j.id, "origin": j.origin, "init": init, "segments": parts, "finished": done,
			"encoder": j.transcoder.Encoder, "acceleration": j.transcoder.Acceleration,
			"recentSpeed": j.recentSpeed(), "produced": j.produced, "held": j.held, "reused": sess.reused,
			"hardware": j.transcoder.Encoder != "copy" && j.transcoder.Encoder != "libx264", "firstMs": j.first.Milliseconds(), "speed": j.speed,
		}
		p.mu.Unlock()
		httpx.JSON(w, 200, response)
		return
	}
	var file *os.File
	var view *media.AudioView
	var err error
	if j == nil && action == "source" {
		if r.Header.Get("Range") == "" {
			p.mu.Unlock()
			httpx.Error(w, 416, "请按影片索引读取分片。")
			return
		}
		file, err = os.Open(filepath.Join(s.dir, sess.movie, "video.mp4"))
	} else if j != nil {
		seq := 0
		if action != "init" {
			seq, err = strconv.Atoi(r.PathValue("seq"))
			if err != nil || seq < 1 {
				p.mu.Unlock()
				http.NotFound(w, r)
				return
			}
		}
		part := j.parts[seq]
		if part == nil {
			p.mu.Unlock()
			httpx.Error(w, 410, "分片已过期，请重试。")
			return
		}
		part.used = time.Now()
		j.advance(part.End)
		w.Header().Set("X-Video-Encode-Ms", strconv.FormatInt(part.encoded.Milliseconds(), 10))
		w.Header().Set("X-Video-Ready-Ms", strconv.FormatInt(time.Since(part.ready).Milliseconds(), 10))
		view = part.views[sess.audio]
		file, err = os.Open(part.path)
		if err != nil {
			w.Header().Set("X-Video-Failure", "cache")
		}
		w.Header().Set("X-Playback-Run", j.id)
		w.Header().Set("X-Playback-Seq", strconv.Itoa(seq))
	} else {
		p.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	p.mu.Unlock()
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	defer file.Close()
	if j == nil && sess.audio > 0 {
		view, err = cachedAudio(file, sess.audio)
		if err != nil {
			httpx.Failure(w, err)
			return
		}
	}
	var content io.ReadSeeker = file
	if view != nil {
		content = view.Reader(file)
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(sess.ctx, cancel)
	defer stop()
	w.Header().Set("Content-Type", "video/mp4")
	w.Header().Set("X-Accel-Buffering", "no")
	if s.traffic != nil {
		w = s.traffic.wrap(w, r, false, sess.connection)
	}
	http.ServeContent(limitedResponse{w, ctx, sess}, r, "video.mp4", time.Time{}, content)
}
