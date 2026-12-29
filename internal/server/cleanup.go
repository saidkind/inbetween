package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"inbetween/internal/auth"
	"inbetween/internal/httpx"
)

const uploadMarker = "inbetween upload v1\n"

type cleanupItem struct {
	job    *encodeJob
	idle   time.Time
	path   string
	source os.FileInfo
	size   int64
}
type cleanupPlan struct {
	ID          string `json:"id"`
	CacheCount  int    `json:"cacheCount"`
	CacheBytes  int64  `json:"cacheBytes"`
	UploadCount int    `json:"uploadCount"`
	UploadBytes int64  `json:"uploadBytes"`
	expires     time.Time
	user        int64
	items       []cleanupItem
}

func (p *qualityPool) inactiveLocked(j *encodeJob) bool {
	if j.idle.IsZero() {
		return false
	}
	for _, s := range p.sessions {
		if s.job == j {
			return false
		}
	}
	return true
}

func (p *qualityPool) evictIdleLocked() {
	for _, j := range p.jobs {
		if p.inactiveLocked(j) {
			p.dropLocked(j)
		}
	}
}

// An upload directory name alone is never sufficient evidence. Only remove
// known files from a marked, inactive directory; leave everything else alone.
func (s *storage) staleUpload(path string) (cleanupItem, bool) {
	s.mu.Lock()
	active := s.uploads[path]
	s.mu.Unlock()
	if active {
		return cleanupItem{}, false
	}
	dir, err := os.Lstat(path)
	if err != nil || !dir.IsDir() || time.Since(dir.ModTime()) < 24*time.Hour {
		return cleanupItem{}, false
	}
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) != 2 {
		return cleanupItem{}, false
	}
	var src os.FileInfo
	for _, e := range entries {
		st, err := e.Info()
		if err != nil || !st.Mode().IsRegular() || time.Since(st.ModTime()) < 24*time.Hour {
			return cleanupItem{}, false
		}
		switch e.Name() {
		case ".uploading":
			if st.Size() != int64(len(uploadMarker)) {
				return cleanupItem{}, false
			}
			contents, err := os.ReadFile(filepath.Join(path, e.Name()))
			if err != nil || string(contents) != uploadMarker {
				return cleanupItem{}, false
			}
		case "source":
			src = st
		default:
			return cleanupItem{}, false
		}
	}
	if src == nil {
		return cleanupItem{}, false
	}
	return cleanupItem{path: path, source: src, size: src.Size()}, true
}

func (s *screenings) previewCleanup(w http.ResponseWriter, r *http.Request) {
	plan := cleanupPlan{ID: mediaID(), expires: time.Now().Add(2 * time.Minute), user: auth.CurrentUser(r).ID}
	d := s.storage
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	for _, e := range entries {
		if !e.IsDir() || !strings.HasPrefix(e.Name(), ".upload-") {
			continue
		}
		if item, ok := d.staleUpload(filepath.Join(s.dir, e.Name())); ok {
			plan.UploadCount++
			plan.UploadBytes += item.size
			plan.items = append(plan.items, item)
		}
	}
	p := s.pool
	p.mu.Lock()
	for _, job := range p.jobs {
		if !job.done || !p.inactiveLocked(job) {
			continue
		}
		var bytes int64
		for _, part := range job.parts {
			bytes += int64(part.Size)
		}
		if bytes == 0 {
			continue
		}
		plan.items = append(plan.items, cleanupItem{job: job, idle: job.idle, size: bytes})
		plan.CacheCount++
		plan.CacheBytes += bytes
	}
	p.mu.Unlock()
	d.mu.Lock()
	for id, old := range d.previews {
		if time.Now().After(old.expires) || old.user == plan.user {
			delete(d.previews, id)
		}
	}
	d.previews[plan.ID] = plan
	d.mu.Unlock()
	httpx.JSON(w, 200, plan)
}

func (s *screenings) cleanup(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID      string `json:"id"`
		Cache   bool   `json:"cache"`
		Uploads bool   `json:"uploads"`
	}
	if !httpx.ReadJSON(w, r, &req, "请重新预览清理内容。") {
		return
	}
	d := s.storage
	d.mu.Lock()
	plan, ok := d.previews[req.ID]
	valid := ok && plan.user == auth.CurrentUser(r).ID && time.Now().Before(plan.expires)
	if valid {
		delete(d.previews, req.ID)
	}
	d.mu.Unlock()
	if !valid {
		httpx.Error(w, 409, "预览已失效，请重新检查清理范围。")
		return
	}
	var freed, skipped, failed, cleaned int64
	for _, item := range plan.items {
		if j := item.job; j != nil {
			if !req.Cache {
				continue
			}
			p := s.pool
			p.mu.Lock()
			if p.jobs[j.id] != j || j.idle != item.idle || !j.done || !p.inactiveLocked(j) {
				skipped++
			} else {
				before := p.used
				p.dropLocked(j)
				freed += before - p.used
				if len(j.parts) > 0 {
					failed++
				} else {
					cleaned++
				}
			}
			p.mu.Unlock()
		} else if req.Uploads {
			cur, valid := d.staleUpload(item.path)
			if !valid || !os.SameFile(item.source, cur.source) || cur.size != item.size || !cur.source.ModTime().Equal(item.source.ModTime()) {
				skipped++
				continue
			}
			if os.Remove(filepath.Join(item.path, "source")) != nil {
				failed++
				continue
			}
			freed += item.size
			if os.Remove(filepath.Join(item.path, ".uploading")) != nil || os.Remove(item.path) != nil {
				failed++
			} else {
				cleaned++
			}
		}
	}
	d.invalidate()
	httpx.JSON(w, 200, map[string]int64{"removedBytes": freed, "cleaned": cleaned, "skipped": skipped, "failed": failed})
}
