package server

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"inbetween/internal/httpx"
)

func (s *screenings) deleteRoom(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s.mu.Lock()
	defer s.mu.Unlock()
	rm := s.rooms[id]
	if rm == nil {
		httpx.Error(w, 404, "房间已不存在。")
		return
	}
	rm.mu.Lock()
	defer rm.mu.Unlock()
	if _, err := s.db.ExecContext(r.Context(), "DELETE FROM screening_rooms WHERE id=?", id); err != nil {
		httpx.Failure(w, err)
		return
	}
	if _, err := s.db.ExecContext(r.Context(), "DELETE FROM room_messages WHERE room_id=?", id); err != nil {
		httpx.Failure(w, err)
		return
	}
	delete(s.rooms, id)
	rm.deleted = true
	rm.notify()
	rm.chatNotify(chatEvent{deleted: true})
	rm.voice.Close()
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
		if err = forgetMovie(db, id); err != nil {
			return err
		}
		cleanupDeletedMovie(filepath.Join(l.dir, entry.Name()))
	}
	return nil
}

func forgetMovie(db *sql.DB, id string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("UPDATE screening_rooms SET movie_id='',subtitle_id='' WHERE movie_id=?", id); err != nil {
		return err
	}
	if _, err := tx.Exec("DELETE FROM room_playback WHERE movie_id=?", id); err != nil {
		return err
	}
	return tx.Commit()
}

func cleanupDeletedMovie(path string) {
	if err := os.RemoveAll(path); err != nil {
		log.Printf("remove deleted movie (will retry on startup): %v", err)
	}
}

func (s *screenings) deleteMovie(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) {
		httpx.Error(w, 404, "影片已不存在。")
		return
	}
	dir := filepath.Join(s.dir, id)
	hidden := filepath.Join(s.dir, deletingPrefix+id)
	s.mu.Lock()
	movieUpdateMu.Lock()
	if d := s.storage; d != nil {
		d.mu.Lock()
		task := d.tasks[id]
		active := task != nil && !task.done() && !task.paused()
		d.mu.Unlock()
		if active {
			movieUpdateMu.Unlock()
			s.mu.Unlock()
			httpx.Error(w, 409, "影片正在处理，请等待处理结束后删除。")
			return
		}
	}
	err := os.Rename(dir, hidden)
	movieUpdateMu.Unlock()
	if err != nil {
		s.mu.Unlock()
		if os.IsNotExist(err) {
			httpx.Error(w, 404, "影片已不存在。")
		} else {
			httpx.Failure(w, err)
		}
		return
	}
	if err = forgetMovie(s.db, id); err != nil {
		restoreErr := os.Rename(hidden, dir)
		s.mu.Unlock()
		httpx.Failure(w, errors.Join(err, restoreErr))
		return
	}
	for _, rm := range s.rooms {
		rm.mu.Lock()
		if rm.movie.ID == id {
			rm.setMovie(movie{}, playback{})
		}
		rm.mu.Unlock()
	}
	s.mu.Unlock()
	s.pool.withdraw(id, "")
	cleanupDeletedMovie(hidden)
	if d := s.storage; d != nil {
		d.mu.Lock()
		delete(d.tasks, id)
		d.mu.Unlock()
		d.invalidate()
	}
	w.WriteHeader(http.StatusNoContent)
}
