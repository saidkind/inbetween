package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"
)

type subtitleInfo struct {
	SubtitleName string `json:"subtitleName"`
	SubtitleKind string `json:"subtitleKind,omitempty"`
}

// A movie is listed as soon as its upload is complete; the picture only becomes
// playable once the background conversion finishes.
const (
	movieProcessing = "processing"
	movieReady      = "ready"
	movieFailed     = "failed"
)

type movie struct {
	subtitleInfo
	ID        string `json:"id"`
	VideoName string `json:"videoName"`
	// Jobs saved before this option was introduced always produced H.264.
	KeepHEVC  bool      `json:"keepHEVC,omitempty"`
	Status    string    `json:"status,omitempty"`
	Error     string    `json:"error,omitempty"`
	// The fragmented rendition used for ahead-of-playhead buffering.
	Stream      string    `json:"stream,omitempty"`
	StreamError string    `json:"streamError,omitempty"`
	CreatedAt   time.Time `json:"createdAt"`
}

// Movies uploaded before this field existed are ready, not processing.
func (m movie) playable() bool { return m.Status == "" || m.Status == movieReady }

// The movie upload limit comes from the administrator's server settings.
type uploadLimits interface {
	MaxUploadBytes() (int64, error)
}

type library struct {
	dir      string
	settings uploadLimits
}

var validID = regexp.MustCompile("^[a-f0-9]{32}$")

// Subtitle uploads and background preparation both update movie.json.
var movieUpdateMu sync.Mutex

func readMovie(dir string) (movie, error) {
	var m movie
	data, err := os.ReadFile(filepath.Join(dir, "movie.json"))
	if err == nil {
		err = json.Unmarshal(data, &m)
	}
	return m, err
}

// Readers may list the library while a conversion updates the status, so the
// file is replaced atomically instead of being truncated in place.
func writeMovie(dir string, m movie) error {
	data, err := json.Marshal(m)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, "movie.json")
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, data, 0600); err != nil {
		return err
	}
	if err := os.Rename(temporary, path); err != nil {
		os.Remove(temporary)
		return err
	}
	return nil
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
