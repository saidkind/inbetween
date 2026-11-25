package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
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

// The movie upload limit comes from the administrator's server settings.
type uploadLimits interface {
	MaxUploadBytes() (int64, error)
}

type library struct {
	dir      string
	settings uploadLimits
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
