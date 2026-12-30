package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"sync"
	"time"

	"inbetween/internal/media"
	"inbetween/shared/formats"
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
	Owner      int64       `json:"-"`
	SourceSize int64       `json:"sourceBytes,omitempty"`
	Digest     string      `json:"-"`
	Stage      string      `json:"stage,omitempty"`
	Attempt    int         `json:"attempt,omitempty"`
	Conversion *conversion `json:"conversion,omitempty"`
	Duplicate  string      `json:"duplicateOf,omitempty"`

	subtitleInfo
	AudioTracks []media.AudioTrack `json:"audioTracks,omitempty"`
	Tracks      []subtitleTrack    `json:"subtitleTracks,omitempty"`
	ID          string             `json:"id"`
	VideoName   string             `json:"videoName"`
	// Jobs saved before this option was introduced always produced H.264.
	KeepHEVC bool   `json:"keepHEVC,omitempty"`
	Status   string `json:"status,omitempty"`
	Error    string `json:"error,omitempty"`
	// The storage layout, including legacy per-fragment stream states.
	SourceDetails *media.FileDetails `json:"sourceDetails,omitempty"`
	DirectType    string             `json:"directType,omitempty"`
	Stream        string             `json:"stream,omitempty"`
	StreamError   string             `json:"streamError,omitempty"`
	CreatedAt     time.Time          `json:"createdAt"`
}

// Movies uploaded before this field existed are ready, not processing.
func (m movie) playable() bool { return m.Status == "" || m.Status == movieReady }

// The movie upload limit comes from the administrator's server settings.
type uploadLimits interface {
	MaxUploadBytes() (int64, error)
}

type library struct {
	storage  *storage
	traffic  *trafficMonitor
	dir      string
	settings uploadLimits
}

var validID = regexp.MustCompile("^[a-f0-9]{32}$")

// Subtitle uploads and background preparation both update movie.json.
var movieUpdateMu sync.Mutex

// Upload provenance stays in the catalog. SSE events and API responses
// only expose the matching movie ID or the viewer's retry permission.
type movieRecord struct {
	movie
	OwnerID    int64  `json:"ownerId,omitempty"`
	SourceHash string `json:"sourceHash,omitempty"`
}

func readMovie(dir string) (movie, error) {
	var m movie
	data, err := os.ReadFile(filepath.Join(dir, "movie.json"))
	if err == nil {
		var record movieRecord
		err = json.Unmarshal(data, &record)
		m = record.movie
		m.Owner, m.Digest = record.OwnerID, record.SourceHash
		m.includeOriginalSubtitle()
	}
	return m, err
}

type subtitleTrack struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// Existing libraries and combined movie uploads keep their first track in the movie directory.
func (m *movie) includeOriginalSubtitle() {
	if len(m.Tracks) == 0 && m.SubtitleName != "" {
		kind := m.SubtitleKind
		if kind == "" {
			kind = formats.Subtitle(m.SubtitleName)
		}
		if kind == "" {
			kind = "vtt"
		}
		m.Tracks = []subtitleTrack{{ID: "original", Name: m.SubtitleName, Kind: kind}}
	}
}

func (m movie) track(id string) (subtitleTrack, bool) {
	for _, t := range m.Tracks {
		if t.ID == id {
			return t, true
		}
	}
	return subtitleTrack{}, false
}

// Readers may list the library while a conversion updates the status, so the
// file is replaced atomically instead of being truncated in place.
func writeMovie(dir string, m movie) error {
	m.Conversion = nil
	m.Duplicate = ""
	data, err := json.Marshal(movieRecord{m, m.Owner, m.Digest})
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
