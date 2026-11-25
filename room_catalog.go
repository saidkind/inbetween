package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type roomInfo struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	Movie     *movie    `json:"movie"`
	Viewers   int       `json:"viewers"`
	Playing   bool      `json:"playing"`
}

func (rm *room) currentMovie() *movie {
	if rm.movie.ID == "" {
		return nil
	}
	m := rm.movie
	return &m
}

// The caller holds rm.mu, or owns a new room that has not yet been published.
func (rm *room) info() roomInfo {
	return roomInfo{ID: rm.id, Name: rm.name, CreatedAt: rm.createdAt, Movie: rm.currentMovie(), Viewers: len(rm.viewers), Playing: rm.playing}
}

func initializeRoomCatalog(db *sql.DB, l library) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var version int
	if err := tx.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return err
	}
	if version >= 1 {
		return nil
	}
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='screening_rooms')").Scan(&exists); err != nil {
		return err
	}
	if !exists {
		_, err = tx.Exec("CREATE TABLE screening_rooms (id TEXT PRIMARY KEY, name TEXT NOT NULL, movie_id TEXT NOT NULL, created_at INTEGER NOT NULL)")
		if err != nil {
			return err
		}
	}
	movies, err := l.movies()
	if err != nil {
		return err
	}
	for i, m := range movies {
		if !exists {
			_, err = tx.Exec("INSERT INTO screening_rooms(id,name,movie_id,created_at) VALUES(?,?,?,?)", m.ID, fmt.Sprintf("%d 号放映室", i+1), m.ID, m.CreatedAt.UnixMilli())
		} else {
			// The original import copied the film's ID, timestamp and filename stem.
			// Match against that original film even when another one is now selected.
			oldName := strings.TrimSuffix(m.VideoName, filepath.Ext(m.VideoName))
			_, err = tx.Exec(`UPDATE screening_rooms SET name=printf('%d 号放映室',rowid)
				WHERE id=? AND created_at=? AND name=?`, m.ID, m.CreatedAt.UnixMilli(), oldName)
		}
		if err != nil {
			return err
		}
	}
	if _, err := tx.Exec("PRAGMA user_version=1"); err != nil {
		return err
	}
	return tx.Commit()
}

func openScreenings(db *sql.DB, l library) (*screenings, error) {
	if err := initializeRoomCatalog(db, l); err != nil {
		return nil, err
	}
	if err := recoverMovieDeletions(db, l); err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT id,name,movie_id,created_at FROM screening_rooms")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	s := &screenings{db: db, library: l, rooms: make(map[string]*room)}
	for rows.Next() {
		rm := &room{viewers: make(map[chan struct{}]struct{})}
		var movieID string
		var ms int64
		if err = rows.Scan(&rm.id, &rm.name, &movieID, &ms); err != nil {
			return nil, err
		}
		rm.createdAt = time.UnixMilli(ms).UTC()
		if movieID != "" {
			rm.movie, err = readMovie(filepath.Join(l.dir, movieID))
			if err != nil {
				return nil, err
			}
		}
		s.rooms[rm.id] = rm
	}
	return s, rows.Err()
}

func (s *screenings) listRooms(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	list := make([]roomInfo, 0, len(s.rooms))
	for _, rm := range s.rooms {
		rm.mu.Lock()
		list = append(list, rm.info())
		rm.mu.Unlock()
	}
	s.mu.Unlock()
	sort.Slice(list, func(i, j int) bool {
		if list[i].CreatedAt.Equal(list[j].CreatedAt) {
			return list[i].ID < list[j].ID
		}
		return list[i].CreatedAt.After(list[j].CreatedAt)
	})
	jsonResponse(w, 200, list)
}

func (s *screenings) detail(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	rm.mu.Lock()
	if rm.deleted {
		rm.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	info := rm.info()
	rm.mu.Unlock()
	jsonResponse(w, 200, info)
}

func readRoomInput(w http.ResponseWriter, r *http.Request, value any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if err := d.Decode(value); err != nil || !errors.Is(d.Decode(&struct{}{}), io.EOF) {
		authError(w, 400, "请检查房间信息。")
		return false
	}
	return true
}

func (s *screenings) libraryMovie(id string) (movie, error) {
	if !validID.MatchString(id) {
		return movie{}, inputError{"请选择片库中已有的电影。"}
	}
	m, err := readMovie(filepath.Join(s.dir, id))
	if os.IsNotExist(err) {
		return movie{}, inputError{"所选影片已不存在。"}
	}
	return m, err
}

func (s *screenings) createRoom(w http.ResponseWriter, r *http.Request) {
	var form struct {
		Name    string `json:"name"`
		MovieID string `json:"movieId"`
	}
	if !readRoomInput(w, r, &form) {
		return
	}
	name := strings.TrimSpace(form.Name)
	if name == "" || utf8.RuneCountInString(name) > 80 {
		authError(w, 400, "请输入 1 至 80 个字符的房间名。")
		return
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		failure(w, err)
		return
	}
	rm := &room{id: hex.EncodeToString(id[:]), name: name, createdAt: time.Now().UTC(), viewers: make(map[chan struct{}]struct{})}
	s.mu.Lock()
	if form.MovieID != "" {
		m, err := s.libraryMovie(form.MovieID)
		if err != nil {
			s.mu.Unlock()
			failure(w, err)
			return
		}
		rm.movie = m
	}
	_, err := s.db.ExecContext(r.Context(), "INSERT INTO screening_rooms(id,name,movie_id,created_at) VALUES(?,?,?,?)", rm.id, rm.name, rm.movie.ID, rm.createdAt.UnixMilli())
	if err != nil {
		s.mu.Unlock()
		failure(w, err)
		return
	}
	info := rm.info()
	s.rooms[rm.id] = rm
	s.mu.Unlock()
	jsonResponse(w, 201, info)
}

func (s *screenings) selectMovie(w http.ResponseWriter, r *http.Request) {
	rm, ok := s.find(r.PathValue("id"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	var form struct {
		MovieID  string `json:"movieId"`
		Previous string `json:"previousMovieId"`
	}
	if !readRoomInput(w, r, &form) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, err := s.libraryMovie(form.MovieID)
	if err != nil {
		failure(w, err)
		return
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if rm.deleted {
		http.NotFound(w, r)
		return
	}
	if rm.movie.ID != m.ID {
		if form.Previous != rm.movie.ID {
			authError(w, 409, "房间已换片，请重新选择。")
			return
		}
		if _, err = s.db.ExecContext(r.Context(), "UPDATE screening_rooms SET movie_id=? WHERE id=?", m.ID, rm.id); err != nil {
			failure(w, err)
			return
		}
		rm.setMovie(m)
	}
	jsonResponse(w, 200, rm.info())
}

func (rm *room) setMovie(m movie) {
	rm.movie = m
	rm.position, rm.offset, rm.playing = 0, 0, false
	rm.revision++
	rm.notify()
}
