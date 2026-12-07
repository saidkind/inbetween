package server

import (
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"inbetween/internal/httpx"
	"inbetween/internal/media"
	"inbetween/shared/formats"
)

func (s *screenings) addSubtitle(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(s.dir, id)
	if _, err := readMovie(dir); errors.Is(err, os.ErrNotExist) {
		http.NotFound(w, r)
		return
	} else if err != nil {
		httpx.Failure(w, err)
		return
	}
	stage, err := os.MkdirTemp(dir, ".subtitle-")
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	defer os.RemoveAll(stage)

	r.Body = http.MaxBytesReader(w, r.Body, media.MaxPGSBytes+(128<<10))
	reader, err := r.MultipartReader()
	if err != nil {
		httpx.Failure(w, httpx.InputError("请选择一份字幕文件。"))
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "subtitle" || part.FileName() == "" {
		httpx.Failure(w, httpx.InputError("请选择一份字幕文件。"))
		return
	}
	name := filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
	if err := media.SaveSubtitle(r.Context(), stage, name, part); err != nil {
		httpx.Failure(w, err)
		return
	}
	if _, err := reader.NextPart(); err != io.EOF {
		var tooLarge *http.MaxBytesError
		if !errors.As(err, &tooLarge) {
			err = httpx.InputError("每次只能补传一份完整的字幕。")
		}
		httpx.Failure(w, err)
		return
	}

	// Decode outside the lock. Publish once for the film and notify each room showing it.
	s.mu.Lock()
	m, err := publishSubtitle(stage, dir, name)
	if err != nil {
		s.mu.Unlock()
		if os.IsNotExist(err) {
			http.NotFound(w, r)
			return
		}
		httpx.Failure(w, err)
		return
	}
	for _, rm := range s.rooms {
		rm.mu.Lock()
		if rm.movie.ID == id {
			rm.movie = m
			rm.revision++
			rm.notify()
		}
		rm.mu.Unlock()
	}
	s.mu.Unlock()
	httpx.JSON(w, http.StatusCreated, m)
}

// The metadata rename publishes an already-complete track to library readers.
func publishSubtitle(stage, dir, name string) (movie, error) {
	movieUpdateMu.Lock()
	defer movieUpdateMu.Unlock()
	m, err := readMovie(dir)
	if err != nil {
		return m, err
	}
	if m.SubtitleName != "" {
		return m, httpx.Problem{Status: http.StatusConflict, Message: "这部电影已有字幕。"}
	}
	m.subtitleInfo = subtitleInfo{SubtitleName: name, SubtitleKind: formats.Subtitle(name)}
	if err := writeMovie(stage, m); err != nil {
		return m, err
	}
	file := map[string]string{"vtt": "subtitles.vtt", "ass": "subtitles.ass", "pgs": "subtitles.sup"}[m.SubtitleKind]
	track := filepath.Join(dir, file)
	if err := os.Rename(filepath.Join(stage, file), track); err != nil {
		return m, err
	}
	if err := os.Rename(filepath.Join(stage, "movie.json"), filepath.Join(dir, "movie.json")); err != nil {
		os.Remove(track)
		return m, err
	}
	return m, nil
}
