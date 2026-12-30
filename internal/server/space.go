package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"inbetween/internal/httpx"
	"inbetween/internal/settings"
)

type capacity struct {
	Total     int64 `json:"totalBytes"`
	Free      int64 `json:"freeBytes"`
	Reserve   int64 `json:"reserveBytes"`
	Pending   int64 `json:"pendingBytes"`
	Available int64 `json:"availableBytes"`
	Unknown   bool  `json:"unknown"`
}

type storage struct {
	dir       string
	store     *settings.Store
	measure   func(string) (int64, int64, error)
	mu        sync.Mutex
	reserve   int64
	pending   map[*reservation]int64
	uploads   map[string]bool
	tasks     map[string]*conversion
	pool      *qualityPool
	revision  atomic.Uint64
	scanMu    sync.Mutex
	inventory *inventory
	previews  map[string]cleanupPlan
}

func newStorage(dir string, store *settings.Store) (*storage, error) {
	reserve, err := store.DiskReserve()
	if err != nil {
		return nil, err
	}
	s := &storage{
		dir: dir, store: store, measure: diskSpace, reserve: reserve,
		pending: make(map[*reservation]int64), uploads: make(map[string]bool),
		tasks: make(map[string]*conversion), previews: make(map[string]cleanupPlan),
	}
	s.pool = newQualityPool(dir)
	s.pool.storage = s
	return s, nil
}

var errSpace = httpx.Problem{Status: http.StatusInsufficientStorage, Message: "磁盘空间不足，请释放空间后重试。"}
var errCapacity = httpx.Problem{Status: http.StatusServiceUnavailable, Message: "暂时无法读取磁盘空间，请稍后重试。"}

func (s *storage) capacityLocked() capacity {
	t, f, err := s.measure(s.dir)
	c := capacity{Total: t, Free: f, Reserve: s.reserve, Unknown: err != nil}
	for _, v := range s.pending {
		c.Pending += v
	}
	c.Available = max(0, c.Free-c.Reserve-c.Pending)
	return c
}

func (s *storage) capacity() capacity {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.capacityLocked()
}

// Only the part still to be written is reserved. Moving from upload to
// conversion updates the same reservation, leaving no gap for a second writer.
type reservation struct{ owner *storage }

func (s *storage) claim(n int64) (*reservation, error) {
	if s == nil {
		return nil, nil
	}
	r := &reservation{owner: s}
	return r, r.resize(n)
}

func (r *reservation) resize(n int64) error {
	err := r.tryResize(n)
	if errors.Is(err, errSpace) && r.owner.pool != nil {
		// Never acquire the playback lock while holding the disk lock.
		p := r.owner.pool
		p.mu.Lock()
		p.evictIdleLocked()
		p.mu.Unlock()
		return r.tryResize(n)
	}
	return err
}

func (r *reservation) tryResize(n int64) error {
	if r == nil {
		return nil
	}
	s := r.owner
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.capacityLocked()
	if c.Unknown {
		return errCapacity
	}
	if max(0, n) > c.Free-c.Reserve-(c.Pending-s.pending[r]) {
		return errSpace
	}
	s.pending[r] = max(0, n)
	return nil
}

func (r *reservation) release() {
	if r == nil {
		return
	}
	s := r.owner
	s.mu.Lock()
	delete(s.pending, r)
	s.mu.Unlock()
}

// The multipart length and the client's file size are only hints. Grow
// admission before a read can exceed the budget, including chunked requests.
type uploadReader struct {
	io.Reader
	booking                 *reservation
	expected, read, allowed int64
	deferred                bool
	checked                 time.Time
}

func (u *uploadReader) Read(b []byte) (int, error) {
	// Inspect each chunk before allowing the file writer to receive it. At
	// EOF a short final read must not require a whole extra megabyte.
	n, err := u.Reader.Read(b)
	next := u.read + int64(n)
	if n > 0 && (next > u.allowed || time.Since(u.checked) > time.Second) {
		target := max(u.expected, next)
		if next > u.expected {
			target = max(target, u.read+(1<<20))
		}
		reserve := func(end int64) error {
			required := end - u.read
			if !u.deferred {
				required += end
			}
			return u.booking.resize(required)
		}
		if e := reserve(target); e != nil {
			if next <= u.expected || !errors.Is(e, errSpace) {
				return 0, e
			}
			target = next
			if e = reserve(target); e != nil {
				return 0, e
			}
		}
		u.allowed = target
		u.checked = time.Now()
	}
	u.read = next
	return n, err
}

func (l library) preflight(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name      string `json:"name"`
		Size      int64  `json:"size"`
		Subtitles int64  `json:"subtitleBytes"`
		HEVC      string `json:"hevc"`
	}
	if !httpx.ReadJSON(w, r, &in, "请检查文件信息。") {
		return
	}
	limit, err := l.settings.MaxUploadBytes()
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	if in.Size <= 0 || in.Subtitles < 0 || in.Subtitles > 1<<40 {
		httpx.Error(w, 400, "请选择有效的电影和字幕文件。")
		return
	}
	if in.Size > limit {
		httpx.Error(w, 413, uploadLimitNote(limit))
		return
	}
	c := l.storage.capacity()
	if c.Unknown {
		httpx.Failure(w, errCapacity)
		return
	}
	peak := 2*in.Size + in.Subtitles
	if in.HEVC == "" || in.HEVC == "original" {
		peak = in.Size + in.Subtitles
	}
	var possible bool
	if movies, err := l.movies(); err == nil {
		for _, m := range movies {
			if m.SourceSize == in.Size && m.VideoName == in.Name && m.Status != movieFailed {
				possible = true
				break
			}
		}
	}
	httpx.JSON(w, 200, map[string]any{"peakBytes": peak, "canUpload": c.Available >= in.Size+in.Subtitles, "canProcess": c.Available >= peak, "possibleDuplicate": possible})
}

func (l library) migrate(dir string, m movie) {
	if m.Stream == streamIndexed {
		return
	}
	st, err := os.Stat(filepath.Join(dir, "video.mp4"))
	if err != nil {
		return
	}
	r, err := l.storage.claim(st.Size())
	if err != nil {
		return
	}
	defer r.release()
	migrateMovie(dir, m)
}

func spaceFailure(err error) bool {
	return errors.Is(err, errSpace) || errors.Is(err, errCapacity)
}
