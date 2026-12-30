package server

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"inbetween/internal/httpx"
	"inbetween/internal/media"
)

const cacheBudget = 2_000_000_000
const leaseTime = time.Minute

type qualityPool struct {
	storage  *storage
	mu       sync.Mutex
	dir      string
	info     map[string]media.QualityInfo
	probing  map[string]chan struct{}
	jobs     map[string]*encodeJob
	sessions map[string]*mediaSession
	budgets  map[string]*bandwidth
	used     int64
	sweeping bool
	disabled bool
}

type mediaSession struct {
	audio                                                int
	sid, movie, room, user, connection, version, request string
	quality                                              media.Quality
	job                                                  *encodeJob
	budget                                               *bandwidth
	sent                                                 atomic.Int64
	reused                                               bool
	expire                                               time.Time
	position                                             float64
	cancel                                               context.CancelFunc
	ctx                                                  context.Context
}

type cacheEntry struct {
	views map[int]*media.AudioView
	media.Fragment
	path    string
	used    time.Time
	ready   time.Time
	encoded time.Duration
}

func (e *cacheEntry) selected(audio int) media.Fragment {
	f := e.Fragment
	if v := e.views[audio]; v != nil {
		f.Size = int(v.Size)
	}
	return f
}

type encodeJob struct {
	id, movie, version       string
	transcoder               media.Transcoder
	profile                  media.Quality
	origin, produced, demand float64
	parts                    map[int]*cacheEntry
	last                     int
	cancel                   context.CancelFunc
	wake                     chan struct{}
	done, failed, busy       bool
	idle                     time.Time
	first                    time.Duration
	speed                    float64
	held                     bool
	failure                  string
	recent                   [3]struct{ duration, elapsed float64 }
}

func newQualityPool(dir string) *qualityPool {
	p := &qualityPool{
		dir:  filepath.Join(dir, ".playback-cache"),
		info: map[string]media.QualityInfo{}, probing: map[string]chan struct{}{}, jobs: map[string]*encodeJob{},
		sessions: map[string]*mediaSession{}, budgets: map[string]*bandwidth{},
	}
	// Nothing in this directory survives a process lifetime. Never walk the movie directories.
	files, _ := filepath.Glob(filepath.Join(p.dir, "*.part"))
	for _, file := range files {
		_ = os.Remove(file)
	}
	return p
}

func mediaID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

func (p *qualityPool) releaseLocked(s *mediaSession) {
	delete(p.sessions, s.sid)
	s.cancel()
	if s.quality.ID != "" {
		var firstMs int64
		var speed float64
		if s.job != nil {
			firstMs = s.job.first.Milliseconds()
			speed = s.job.speed
		}
		log.Printf("playback profile=%s sent=%d reused=%t first_ms=%d encode_speed=%.2f cache_bytes=%d",
			s.quality.ID, s.sent.Load(), s.reused, firstMs, speed, p.used)
	}
	if s.job != nil {
		for _, other := range p.sessions {
			if other.job == s.job {
				return
			}
		}
		s.job.idle = time.Now()
	}
}

func (p *qualityPool) withdraw(movie, connection string) {
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.sessions {
		if s.movie == movie || s.connection == connection {
			p.releaseLocked(s)
		}
	}
	if connection != "" {
		delete(p.budgets, connection)
	}
	if movie != "" {
		delete(p.info, movie)
		for _, j := range p.jobs {
			if j.movie == movie {
				p.dropLocked(j)
			}
		}
	}
}

func (p *qualityPool) removeLocked(j *encodeJob, i int) {
	part := j.parts[i]
	if err := os.Remove(part.path); err != nil && !os.IsNotExist(err) {
		return
	}
	p.used -= int64(part.Size)
	delete(j.parts, i)
}

func (p *qualityPool) dropLocked(j *encodeJob) {
	j.cancel()
	for i := range j.parts {
		p.removeLocked(j, i)
	}
	delete(p.jobs, j.id)
}

// Producers can outrun playback by minutes. Keep the unread part of each
// active window and a little history, never an entire second copy on disk.
func (p *qualityPool) protectedLocked(j *encodeJob, part *cacheEntry) bool {
	for _, s := range p.sessions {
		if s.job == j && (part.Seq == 0 || part.End > s.position-16) {
			return true
		}
	}
	return false
}

func (p *qualityPool) reserveLocked(size int64) bool {
	for p.used+size > cacheBudget {
		var victim *encodeJob
		var oldest *cacheEntry
		for _, j := range p.jobs {
			for _, part := range j.parts {
				if (oldest == nil || part.used.Before(oldest.used)) && !p.protectedLocked(j, part) {
					victim, oldest = j, part
				}
			}
		}
		if oldest == nil {
			return false
		}
		if !victim.idle.IsZero() {
			p.dropLocked(victim)
		} else {
			p.removeLocked(victim, oldest.Seq)
			if victim.parts[oldest.Seq] != nil {
				return false
			}
		}
	}
	return true
}

func (p *qualityPool) sweep() {
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	for _, s := range p.sessions {
		if !s.expire.After(now) {
			p.releaseLocked(s)
		}
	}
	for key := range p.budgets {
		found := false
		for _, s := range p.sessions {
			if s.connection == key {
				found = true
				break
			}
		}
		if !found {
			delete(p.budgets, key)
		}
	}
	for _, j := range p.jobs {
		if !j.idle.IsZero() {
			expiry := 10 * time.Minute
			if !j.done || p.info[j.movie].OnDemand {
				expiry = 15 * time.Second
			}
			if j.failed || now.Sub(j.idle) >= expiry {
				p.dropLocked(j)
			}
			continue
		}
		for i, part := range j.parts {
			if now.Sub(part.used) >= 10*time.Minute && !p.protectedLocked(j, part) {
				p.removeLocked(j, i)
			}
		}
	}
	p.sweeping = len(p.jobs)+len(p.sessions) > 0
	if p.sweeping {
		time.AfterFunc(3*time.Second, p.sweep)
	}
}

func (j *encodeJob) contains(pos float64) bool {
	if pos < j.origin || j.failed {
		return false
	}
	if pos >= j.produced {
		return !j.done && pos < j.produced+8
	}
	for i := j.last; i > 0; i-- {
		part := j.parts[i]
		if part == nil {
			return false
		}
		if part.Start <= pos {
			return true
		}
	}
	return false
}

func (p *qualityPool) acquireLocked(movie, path string, info media.QualityInfo, q media.Quality, pos float64) (*encodeJob, error) {
	if q.ID == "original" && !info.OnDemand {
		return nil, nil
	}
	var active int
	var idle *encodeJob
	for _, j := range p.jobs {
		if j.movie == movie && j.version == info.Version && j.profile == q && j.contains(pos) {
			j.idle = time.Time{}
			j.advance(pos)
			return j, nil
		}
		if !j.done && (j.transcoder.Encoder == "copy") == (info.Encoder == "copy") {
			active++
			if !j.idle.IsZero() {
				idle = j
			}
		}
	}
	limit := 2
	if info.Encoder == "copy" {
		limit = 4
	}
	if info.Encoder == "libx264" {
		limit = 1
	}
	if active >= limit {
		if idle == nil {
			return nil, httpx.Problem{Status: 429, Message: "服务器转码繁忙，请稍后重试。"}
		}
		p.dropLocked(idle)
	}
	if err := os.MkdirAll(p.dir, 0700); err != nil {
		return nil, err
	}
	origin := math.Max(0, pos-1)
	ctx, cancel := context.WithCancel(context.Background())
	j := &encodeJob{
		id: mediaID(), movie: movie, version: info.Version, transcoder: info.Transcoder, profile: q,
		origin: origin, produced: origin, demand: pos + 12, parts: map[int]*cacheEntry{},
		cancel: cancel, wake: make(chan struct{}, 1),
	}
	p.jobs[j.id] = j
	go p.encode(ctx, j, path, info)
	return j, nil
}

func (j *encodeJob) recentSpeed() float64 {
	var d, t float64
	for _, f := range j.recent {
		if f.duration <= 0 {
			return 0
		}
		d += f.duration
		t += f.elapsed
	}
	if t <= 0 {
		return 0
	}
	return d / t
}
func (j *encodeJob) advance(position float64) {
	j.demand = max(j.demand, position+12)
	select {
	case j.wake <- struct{}{}:
	default:
	}
}

func (p *qualityPool) encode(ctx context.Context, j *encodeJob, path string, info media.QualityInfo) {
	started := time.Now()
	p.mu.Lock()
	start := j.origin
	p.mu.Unlock()
	origin, err := info.Origin(ctx, path, start)
	if err == nil {
		p.mu.Lock()
		j.origin = origin
		j.produced = origin
		p.mu.Unlock()
		// Measure actual encoding time, excluding waits on the download window.
		var busy time.Duration
		last := time.Now()
		publish := func(f media.Fragment, data []byte) error {
			var views map[int]*media.AudioView
			if info.AudioCount > 1 {
				views = make(map[int]*media.AudioView, info.AudioCount)
				for id := 1; id <= info.AudioCount; id++ {
					view, err := media.AudioPart(data, f.Seq, id)
					if err != nil {
						return err
					}
					views[id] = view
				}
			}
			elapsed := time.Since(last)
			busy += elapsed
			defer func() { last = time.Now() }()
			// Block the FFmpeg stdout pipe instead of queuing the rest of the film.
			for {
				p.mu.Lock()
				if ctx.Err() != nil {
					p.mu.Unlock()
					return ctx.Err()
				}
				if f.Start < j.demand || f.Seq == 0 {
					j.held = false
					break
				}
				j.held = true
				p.mu.Unlock()
				select {
				case <-ctx.Done():
					return ctx.Err()
				case <-j.wake:
				}
			}
			size := int64(len(data))
			var booking *reservation
			if p.storage != nil {
				booking = &reservation{owner: p.storage}
			}
			spaceErr := booking.tryResize(size)
			if errors.Is(spaceErr, errSpace) {
				p.evictIdleLocked()
				spaceErr = booking.tryResize(size)
			}
			if spaceErr != nil || !p.reserveLocked(size) {
				booking.release()
				j.failure = "cache"
				p.mu.Unlock()
				return errors.New("playback cache full")
			}
			p.used += size
			p.mu.Unlock()
			filename := filepath.Join(p.dir, fmt.Sprintf("%s-%d.part", j.id, f.Seq))
			err := os.WriteFile(filename, data, 0600)
			booking.release()
			p.mu.Lock()
			defer p.mu.Unlock()
			if err != nil || ctx.Err() != nil {
				p.used -= size
				_ = os.Remove(filename)
				if err != nil {
					j.failure = "cache"
					return err
				}
				return ctx.Err()
			}
			if f.Seq == 1 {
				j.first = time.Since(started)
			}
			if f.Seq > 0 && busy > 0 {
				j.speed = (f.End - origin) / busy.Seconds()
				sample := &j.recent[f.Seq%len(j.recent)]
				sample.duration = f.End - f.Start
				sample.elapsed = elapsed.Seconds()
			}
			// Readers only access the file via this map, after a complete write.
			j.parts[f.Seq] = &cacheEntry{views: views, Fragment: f, path: filename, used: time.Now(), ready: time.Now(), encoded: elapsed}
			j.last = f.Seq
			j.produced = max(j.produced, f.End)
			return nil
		}
		for {
			err = media.EncodeStream(ctx, path, info, j.profile, origin, publish)
			if err == nil || info.Encoder == "copy" || errors.Is(err, media.ErrEncoderBusy) {
				break
			}
			next, ok := p.fallback(ctx, j)
			if !ok || (next.Encoder == "libx264" && !media.SoftwareLiveAvailable()) || ctx.Err() != nil {
				break
			}
			info.Transcoder = next
			busy = 0
			last = time.Now()
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	j.done = true
	if err != nil && ctx.Err() == nil {
		j.failed = true
		j.busy = errors.Is(err, media.ErrEncoderBusy)
		log.Printf("playback transcode %s: %v", j.transcoder.Encoder, err)
	}
	j.cancel()
}

// Never splice a new clock into an announced stream. A driver that rejects
// the input or the output size may still support hardware encoding.
func (p *qualityPool) fallback(ctx context.Context, j *encodeJob) (media.Transcoder, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if j.last != 0 || ctx.Err() != nil || j.transcoder.Encoder == "libx264" {
		return media.Transcoder{}, false
	}
	next := j.transcoder
	if next.Acceleration == "d3d11" && p.info[j.movie].OnDemand && p.info[j.movie].BitDepth == 10 {
		next.Acceleration = "d3d11-cpu"
	} else if next.Acceleration != "" {
		next.Acceleration = ""
	} else {
		for _, other := range p.jobs {
			if other != j && !other.done && other.transcoder.Encoder == "libx264" {
				return media.Transcoder{}, false
			}
		}
		next.Encoder = "libx264"
	}
	if j.parts[0] != nil {
		p.removeLocked(j, 0)
		if j.parts[0] != nil {
			return media.Transcoder{}, false
		}
	}
	j.failure = ""
	j.transcoder = next
	return next, true
}
