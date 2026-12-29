package server

import (
	"context"
	"errors"
	"log"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"inbetween/internal/auth"
	"inbetween/internal/httpx"
	"inbetween/internal/media"
)

type conversion struct {
	media.Progress
	MovieID   string    `json:"movieId"`
	RunID     string    `json:"runId"`
	UpdatedAt time.Time `json:"updatedAt"`
	Reason    string    `json:"reason,omitempty"`
	CanRetry  bool      `json:"canRetry,omitempty"`
	owner     int64
}

func (c conversion) paused() bool { return c.Stage == "waiting_space" || c.Stage == "retry" }
func (c conversion) done() bool   { return c.Stage == movieReady || c.Stage == movieFailed }

func (c conversion) view(user auth.User) conversion {
	c.CanRetry = c.paused() && (user.Role == "admin" || user.Role == "manager" || user.ID == c.owner && c.owner != 0)
	if time.Since(c.UpdatedAt) > 5*time.Second {
		c.Speed, c.FPS = 0, 0
		c.ETA = nil
	}
	return c
}

func (l library) waiting(m movie) {
	if l.storage == nil {
		return
	}
	s := l.storage
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tasks[m.ID] = &conversion{MovieID: m.ID, owner: m.Owner, UpdatedAt: time.Now(), Reason: m.Error, Progress: media.Progress{Stage: m.Stage, Attempt: m.Attempt}}
}

func (l library) conversions(w http.ResponseWriter, r *http.Request) {
	s := l.storage
	user := auth.CurrentUser(r)
	s.mu.Lock()
	result := make([]conversion, 0, len(s.tasks))
	for _, task := range s.tasks {
		result = append(result, task.view(user))
	}
	s.mu.Unlock()
	httpx.JSON(w, 200, result)
}

// Group completed uploads by the original byte stream, even when the
// chosen codecs or filenames differ. Never infer equality from file size.
func duplicates(movies []movie) map[string]string {
	first := map[string]string{}
	peers := map[string]string{}
	for _, m := range movies {
		if m.Digest == "" || m.Status == movieFailed {
			continue
		}
		if other := first[m.Digest]; other != "" {
			peers[m.ID] = other
			peers[other] = m.ID
		} else {
			first[m.Digest] = m.ID
		}
	}
	return peers
}

func (l library) decorate(movies []movie, r *http.Request) {
	s := l.storage
	if s == nil {
		return
	}
	peers := duplicates(movies)
	user := auth.CurrentUser(r)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range movies {
		m := &movies[i]
		m.Duplicate = peers[m.ID]
		if task := s.tasks[m.ID]; task != nil && m.Status == movieProcessing {
			view := task.view(user)
			m.Conversion = &view
		}
	}
}

func (l library) retryConversion(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(l.dir, id)
	movieUpdateMu.Lock()
	defer movieUpdateMu.Unlock()
	m, err := readMovie(dir)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s := l.storage
	s.mu.Lock()
	task := s.tasks[id]
	var c conversion
	if task != nil {
		c = task.view(auth.CurrentUser(r))
	}
	s.mu.Unlock()
	if !c.paused() || m.Status != movieProcessing {
		httpx.Error(w, 409, "任务状态已变化，请刷新片库。")
		return
	}
	if !c.CanRetry {
		httpx.Error(w, 403, "仅上传者或管理员可以重试。")
		return
	}
	st, err := os.Stat(filepath.Join(dir, "source"))
	if err != nil {
		httpx.Error(w, 409, "无法读取原始文件，请检查片库。")
		return
	}
	m.SourceSize = st.Size()
	booking, err := s.claim(m.SourceSize)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	m.Stage, m.Error = "", ""
	if err = writeMovie(dir, m); err != nil {
		booking.release()
		httpx.Failure(w, err)
		return
	}
	l.convert(dir, m, booking)
	w.WriteHeader(http.StatusAccepted)
}

func (l library) convert(dir string, m movie, booking *reservation) {
	s := l.storage
	task := &conversion{MovieID: m.ID, RunID: mediaID(), UpdatedAt: time.Now(), owner: m.Owner, Progress: media.Progress{Stage: "queued", Attempt: m.Attempt + 1}}
	if booking == nil {
		task.Reason = "服务重启，正在从头处理。"
	}
	if s != nil {
		s.mu.Lock()
		s.tasks[m.ID] = task
		s.mu.Unlock()
	}
	go func() {
		var err error
		if booking == nil {
			booking, err = s.claim(m.SourceSize)
		} else {
			err = booking.resize(m.SourceSize)
		}
		defer booking.release()
		if err == nil {
			err = l.prepare(dir, &m, task, booking)
		}
		if err != nil {
			log.Printf("conversion of %s: %v", m.ID, err)
		}
		movieUpdateMu.Lock()
		defer movieUpdateMu.Unlock()
		current, readErr := readMovie(dir)
		if readErr != nil {
			if s != nil {
				s.mu.Lock()
				if os.IsNotExist(readErr) {
					delete(s.tasks, m.ID)
				} else {
					task.Stage = "retry"
					task.Reason = "影片信息读取失败，请检查磁盘后重试。"
				}
				s.mu.Unlock()
			}
			return
		}
		// All reporting has stopped. Read the latest metadata under the same
		// lock as subtitle uploads; never overwrite tracks added during encoding.
		current.Attempt = task.Attempt
		current.SourceSize = m.SourceSize
		status, reason := movieReady, ""
		if err == nil {
			current.Status, current.Error, current.Stream, current.StreamError = movieReady, "", streamIndexed, ""
			current.AudioTracks = m.AudioTracks
			current.Stage = ""
			if writeErr := writeMovie(dir, current); writeErr != nil {
				err = media.ErrOutput
			}
		}
		if err == nil {
			if e := os.Remove(filepath.Join(dir, "source")); e != nil {
				log.Printf("removing prepared source for %s: %v", m.ID, e)
			}
		} else {
			var bad httpx.InputError
			switch {
			case spaceFailure(err):
				status, reason = "waiting_space", "可用空间不足。已保留源文件，释放空间后可重新处理。"
				if errors.Is(err, errCapacity) {
					reason = "无法读取可用空间，已保留源文件。"
				}
			case errors.As(err, &bad):
				status, reason = movieFailed, bad.Error()
			default:
				status, reason = "retry", "处理或写入失败。已保留源文件，请检查磁盘和 FFmpeg 后重试。"
			}
			_ = os.Remove(filepath.Join(dir, "video.mp4"))
			current.Status, current.Stage, current.Error = movieProcessing, status, reason
			if status == movieFailed {
				current.Status, current.Stage = movieFailed, ""
			}
			if writeErr := writeMovie(dir, current); writeErr != nil {
				status, reason = "retry", "影片信息保存失败，已保留源文件。请检查磁盘后重试。"
			} else if status == movieFailed {
				_ = os.Remove(filepath.Join(dir, "source"))
			}
		}
		if s != nil {
			s.mu.Lock()
			task.Stage, task.Reason, task.UpdatedAt = status, reason, time.Now()
			task.Speed, task.FPS, task.ETA, task.Percent = 0, 0, nil, nil
			complete := task.done()
			s.mu.Unlock()
			if complete {
				time.AfterFunc(time.Minute, func() {
					s.mu.Lock()
					if s.tasks[m.ID] == task {
						delete(s.tasks, m.ID)
					}
					s.mu.Unlock()
				})
			}
			s.invalidate()
		}
	}()
}

func (l library) prepare(dir string, m *movie, task *conversion, booking *reservation) error {
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	s := l.storage
	if s == nil {
		var err error
		m.AudioTracks, err = media.ImportVideo(ctx, dir, m.VideoName, m.KeepHEVC, func(media.Progress) {})
		return err
	}
	output := filepath.Join(dir, "video.mp4")
	report := func(p media.Progress) {
		p.Attempt = m.Attempt + max(1, p.Attempt)
		s.mu.Lock()
		task.Progress = p
		task.UpdatedAt = time.Now()
		if p.Attempt > m.Attempt+1 {
			switch {
			case p.Encoder == "libx264":
				task.Reason = "硬件编码失败，已改用软件重新处理。"
			case p.Acceleration != "":
				task.Reason = "已更换 GPU 加速方式重新处理。"
			default:
				task.Reason = "GPU 解码或格式转换失败，已改用软件解码，继续硬件编码。"
			}
		}
		s.mu.Unlock()
	}
	// Poll the actual output even while FFmpeg is silent or finalizing sidx.
	// The callback only publishes measurements; it never blocks the pipe on I/O.
	stopped := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for {
			select {
			case <-finished:
				return
			case <-tick.C:
				s.mu.Lock()
				p := task.Progress
				s.mu.Unlock()
				var written int64
				if st, err := os.Stat(output); err == nil {
					written = st.Size()
				}
				target := m.SourceSize
				if (p.Stage == "transcoding" || p.Stage == "remuxing") && p.Processed > 2 && p.Duration > 0 && written > 0 {
					estimate := float64(written) * p.Duration / p.Processed
					target = int64(math.Min(estimate*1.05, 1<<50))
				}
				if p.Stage == "verifying" {
					target = written
				}
				if err := booking.resize(max(0, target-written)); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	var err error
	m.AudioTracks, err = media.ImportVideo(ctx, dir, m.VideoName, m.KeepHEVC, report)
	close(finished)
	<-stopped
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	if check := booking.resize(0); check != nil {
		return check
	}
	return err
}
