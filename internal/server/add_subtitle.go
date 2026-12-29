package server

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	needed := r.ContentLength
	if needed < 0 {
		needed = media.MaxPGSBytes
	}
	hold, err := s.storage.claim(min(needed, media.MaxPGSBytes))
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	defer hold.release()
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
	track, err := decodeTrack(r.Context(), stage, name, part)
	if err != nil {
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
	m, err := publishSubtitle(stage, dir, track)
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
	s.storage.invalidate()
	httpx.JSON(w, http.StatusCreated, m)
}

// The metadata rename publishes an already-complete track to library readers.
func publishSubtitle(stage, dir string, track subtitleTrack) (movie, error) {
	movieUpdateMu.Lock()
	defer movieUpdateMu.Unlock()
	m, err := readMovie(dir)
	if err != nil {
		return m, err
	}
	dest, err := m.installTrack(stage, dir, track)
	if err != nil || dest == "" {
		return m, err
	}
	if err := writeMovie(dir, m); err != nil {
		os.Remove(dest)
		return m, err
	}
	return m, nil
}

func decodeTrack(ctx context.Context, stage, name string, src io.Reader) (subtitleTrack, error) {
	digest := sha256.New()
	io.WriteString(digest, name+"\x00")
	if err := media.SaveSubtitle(ctx, stage, name, io.TeeReader(src, digest)); err != nil {
		return subtitleTrack{}, err
	}
	return subtitleTrack{ID: hex.EncodeToString(digest.Sum(nil)[:16]), Name: name, Kind: formats.Subtitle(name)}, nil
}

func (m *movie) installTrack(stage, dir string, track subtitleTrack) (string, error) {
	if _, exists := m.track(track.ID); exists {
		return "", nil
	}
	folder := dir
	if len(m.Tracks) > 0 {
		folder = filepath.Join(dir, "tracks", track.ID)
		if err := os.MkdirAll(folder, 0700); err != nil {
			return "", err
		}
	}
	file, _ := subtitleResource(track.Kind)
	dest := filepath.Join(folder, file)
	if err := os.Rename(filepath.Join(stage, file), dest); err != nil {
		return "", err
	}
	if len(m.Tracks) == 0 {
		m.subtitleInfo = subtitleInfo{SubtitleName: track.Name, SubtitleKind: track.Kind}
	}
	m.Tracks = append(m.Tracks, track)
	return dest, nil
}

func subtitleResource(kind string) (string, string) {
	switch kind {
	case "vtt":
		return "subtitles.vtt", "text/vtt; charset=utf-8"
	case "ass":
		return "subtitles.ass", "text/plain; charset=utf-8"
	case "pgs":
		return "subtitles.sup", "application/octet-stream"
	}
	return "", ""
}

func (l library) subtitleFile(w http.ResponseWriter, r *http.Request) {
	id, trackID := r.PathValue("id"), r.PathValue("track")
	if !validID.MatchString(id) || (trackID != "original" && !validID.MatchString(trackID)) {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(l.dir, id)
	m, err := readMovie(dir)
	if err != nil {
		if os.IsNotExist(err) {
			http.NotFound(w, r)
		} else {
			httpx.Failure(w, err)
		}
		return
	}
	track, ok := m.track(trackID)
	if !ok {
		http.NotFound(w, r)
		return
	}
	file, mime := subtitleResource(track.Kind)
	if file == "" {
		http.NotFound(w, r)
		return
	}
	if track.ID != m.Tracks[0].ID {
		dir = filepath.Join(dir, "tracks", track.ID)
	}
	w.Header().Set("Content-Type", mime)
	http.ServeFile(streamWriter{w, r.Context()}, r, filepath.Join(dir, file))
}
