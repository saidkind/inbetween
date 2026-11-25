package main

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (s *screenings) deleteRoom(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	rm := s.rooms[id]
	if rm == nil {
		authError(w, 404, "房间已不存在。")
		return
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if _, err := s.db.ExecContext(r.Context(), "DELETE FROM screening_rooms WHERE id=?", id); err != nil {
		failure(w, err)
		return
	}
	delete(s.rooms, id)
	rm.deleted = true
	rm.notify()
	rm.voice.close()
	w.WriteHeader(http.StatusNoContent)
}

const deletingPrefix = ".deleting-"

// Renaming first withdraws all media URLs together. The hidden directory is
// also a durable marker if the process stops before SQLite is updated.
func recoverMovieDeletions(db *sql.DB, l library) error {
	entries, err := os.ReadDir(l.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id, ok := strings.CutPrefix(entry.Name(), deletingPrefix)
		if !ok || !validID.MatchString(id) || !entry.IsDir() {
			continue
		}
		if _, err = db.Exec("UPDATE screening_rooms SET movie_id='' WHERE movie_id=?", id); err != nil {
			return err
		}
		cleanupDeletedMovie(filepath.Join(l.dir, entry.Name()))
	}
	return nil
}

func cleanupDeletedMovie(path string) {
	if err := os.RemoveAll(path); err != nil {
		log.Printf("remove deleted movie (will retry on startup): %v", err)
	}
}

func (s *screenings) deleteMovie(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		authError(w, 404, "影片已不存在。")
		return
	}
	dir := filepath.Join(s.dir, id)
	hidden := filepath.Join(s.dir, deletingPrefix+id)
	s.mu.Lock()
	err := os.Rename(dir, hidden)
	if err != nil {
		s.mu.Unlock()
		if os.IsNotExist(err) {
			authError(w, 404, "影片已不存在。")
		} else {
			failure(w, err)
		}
		return
	}
	if _, err = s.db.ExecContext(r.Context(), "UPDATE screening_rooms SET movie_id='' WHERE movie_id=?", id); err != nil {
		restoreErr := os.Rename(hidden, dir)
		s.mu.Unlock()
		failure(w, errors.Join(err, restoreErr))
		return
	}
	for _, rm := range s.rooms {
		rm.mu.Lock()
		if rm.movie.ID == id {
			rm.setMovie(movie{})
		}
		rm.mu.Unlock()
	}
	s.mu.Unlock()
	cleanupDeletedMovie(hidden)
	w.WriteHeader(http.StatusNoContent)
}
