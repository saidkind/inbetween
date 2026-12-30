package server

import (
	"context"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"inbetween/internal/auth"
	"inbetween/internal/httpx"
	"inbetween/internal/media"
)

type movieSpace struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	Created    time.Time `json:"createdAt"`
	Video      int64     `json:"videoBytes"`
	Subtitles  int64     `json:"subtitleBytes"`
	Processing int64     `json:"processingBytes"`
	Tracks     int       `json:"subtitles"`
	Duplicate  string    `json:"duplicateOf,omitempty"`
	Rooms      []string  `json:"rooms"`
}

type inventory struct {
	revision   uint64
	Scanned    time.Time    `json:"scannedAt"`
	Video      int64        `json:"videoBytes"`
	Subtitles  int64        `json:"subtitleBytes"`
	Processing int64        `json:"processingBytes"`
	Cache      int64        `json:"cacheBytes"`
	Other      int64        `json:"otherBytes"`
	Partial    bool         `json:"partial,omitempty"`
	Movies     []movieSpace `json:"movies"`
}

func (s *storage) invalidate() {
	if s == nil {
		return
	}
	s.revision.Add(1)
}

func (l library) scan(force bool) (inventory, error) {
	s := l.storage
	s.scanMu.Lock()
	defer s.scanMu.Unlock()
	rev := s.revision.Load()
	if !force && s.inventory != nil && s.inventory.revision == rev && time.Since(s.inventory.Scanned) < time.Minute {
		return *s.inventory, nil
	}
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return inventory{}, err
	}
	inv := inventory{revision: rev, Scanned: time.Now(), Movies: []movieSpace{}}
	var movies []movie
	for _, entry := range entries {
		if !entry.IsDir() || !validID.MatchString(entry.Name()) {
			continue
		}
		m, err := readMovie(filepath.Join(l.dir, entry.Name()))
		if err != nil || m.ID != entry.Name() {
			inv.Partial = true
			continue
		}
		movies = append(movies, m)
	}
	peers := duplicates(movies)
	type folder struct {
		row   *movieSpace
		ready bool
	}
	folders := map[string]folder{}
	for _, m := range movies {
		inv.Movies = append(inv.Movies, movieSpace{ID: m.ID, Name: m.VideoName, Created: m.CreatedAt, Tracks: len(m.Tracks), Duplicate: peers[m.ID]})
	}
	for i, m := range movies {
		folders[m.ID] = folder{&inv.Movies[i], m.playable()}
	}
	err = filepath.WalkDir(l.dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			inv.Partial = true
			return nil
		}
		if d.IsDir() || !d.Type().IsRegular() {
			return nil
		}
		st, err := d.Info()
		if err != nil {
			inv.Partial = true
			return nil
		}
		if !st.Mode().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(l.dir, path)
		root, _, _ := strings.Cut(rel, string(os.PathSeparator))
		f := folders[root]
		n, name := st.Size(), d.Name()
		switch {
		case root == ".playback-cache" && strings.HasSuffix(name, ".part"):
			inv.Cache += n
		case strings.HasPrefix(root, ".upload-"):
			inv.Processing += n
		case f.row != nil && (name == "source" || name == ".migrating.mp4" || name == "video.mp4" && !f.ready || strings.Contains(rel, string(os.PathSeparator)+".subtitle-")):
			inv.Processing += n
			f.row.Processing += n
		case f.row != nil && (name == "video.mp4" || name == "video.webm" || name == originalFile):
			inv.Video += n
			f.row.Video += n
		case f.row != nil && strings.HasPrefix(name, "subtitles."):
			inv.Subtitles += n
			f.row.Subtitles += n
		default:
			inv.Other += n
		}
		return nil
	})
	if err != nil {
		return inventory{}, err
	}
	sort.Slice(inv.Movies, func(i, j int) bool {
		a, b := inv.Movies[i], inv.Movies[j]
		return a.Video+a.Subtitles+a.Processing > b.Video+b.Subtitles+b.Processing
	})
	s.inventory = &inv
	return inv, nil
}

func (s *screenings) registerStorage(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/storage", auth.RequireAdmin(s.storageOverview))
	mux.HandleFunc("GET /api/admin/storage/movies", auth.RequireAdmin(s.storageOverview))
	mux.HandleFunc("GET /api/admin/storage/movies/{id}", auth.RequireAdmin(s.storageDetails))
	mux.HandleFunc("PUT /api/admin/storage", auth.RequireAdmin(s.setReserve))
	mux.HandleFunc("POST /api/admin/storage/cleanup/preview", auth.RequireAdmin(s.previewCleanup))
	mux.HandleFunc("POST /api/admin/storage/cleanup", auth.RequireAdmin(s.cleanup))
}

func (s *screenings) storageOverview(w http.ResponseWriter, r *http.Request) {
	inv, err := s.scan(r.URL.Query().Get("refresh") == "1")
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	rooms := map[string][]string{}
	s.mu.Lock()
	for _, rm := range s.rooms {
		rm.mu.Lock()
		if rm.movie.ID != "" {
			rooms[rm.movie.ID] = append(rooms[rm.movie.ID], rm.name)
		}
		rm.mu.Unlock()
	}
	s.mu.Unlock()
	// The cached inventory is immutable. Room membership can change between scans.
	rows := make([]movieSpace, len(inv.Movies))
	copy(rows, inv.Movies)
	for i, m := range rows {
		rows[i].Rooms = rooms[m.ID]
		sort.Strings(rows[i].Rooms)
	}
	if strings.HasSuffix(r.URL.Path, "/movies") {
		httpx.JSON(w, 200, rows)
		return
	}
	inv.Movies = rows
	httpx.JSON(w, 200, struct {
		capacity
		inventory
	}{s.storage.capacity(), inv})
}

// Only probe the movie an administrator opened, never the entire catalog.
func (s *screenings) storageDetails(w http.ResponseWriter, r *http.Request) {
	m, err := s.libraryMovie(r.PathValue("id"))
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	var details media.FileDetails
	if m.Stream == streamOriginal {
		if m.SourceDetails != nil {
			details = *m.SourceDetails
		}
	} else {
		details, err = media.StoredDetails(ctx, filepath.Join(s.dir, m.ID))
	}
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	httpx.JSON(w, 200, details)
}

func (s *screenings) setReserve(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Bytes *int64 `json:"reserveBytes"`
	}
	if !httpx.ReadJSON(w, r, &body, "请检查保留空间。") {
		return
	}
	if body.Bytes == nil {
		httpx.Error(w, 400, "请填写保留空间。")
		return
	}
	d := s.storage
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := d.store.SetDiskReserve(*body.Bytes); err != nil {
		httpx.Failure(w, err)
		return
	}
	d.reserve = *body.Bytes
	httpx.JSON(w, 200, d.capacityLocked())
}
