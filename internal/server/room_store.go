package server

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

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
	if version < 1 {
		if err := migrateRoomCatalog(tx, l); err != nil {
			return err
		}
		if _, err := tx.Exec("PRAGMA user_version=1"); err != nil {
			return err
		}
	}
	if version < 2 {
		if _, err := tx.Exec(`CREATE TABLE IF NOT EXISTS room_messages (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			room_id TEXT NOT NULL,
			user_id INTEGER NOT NULL,
			username TEXT NOT NULL,
			body TEXT NOT NULL,
			created_at INTEGER NOT NULL
		)`); err != nil {
			return err
		}
		if _, err := tx.Exec("CREATE INDEX IF NOT EXISTS room_messages_room ON room_messages(room_id, id)"); err != nil {
			return err
		}
		if _, err := tx.Exec("PRAGMA user_version=2"); err != nil {
			return err
		}
	}
	if version < 3 {
		if _, err := tx.Exec("ALTER TABLE screening_rooms ADD COLUMN subtitle_id TEXT NOT NULL DEFAULT ''"); err != nil {
			return err
		}
		if _, err := tx.Exec("PRAGMA user_version=3"); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func migrateRoomCatalog(tx *sql.Tx, l library) error {
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='screening_rooms')").Scan(&exists); err != nil {
		return err
	}
	if !exists {
		_, err := tx.Exec("CREATE TABLE screening_rooms (id TEXT PRIMARY KEY, name TEXT NOT NULL, movie_id TEXT NOT NULL, created_at INTEGER NOT NULL)")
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
	return nil
}

func openScreenings(db *sql.DB, l library) (*screenings, error) {
	if err := initializeRoomCatalog(db, l); err != nil {
		return nil, err
	}
	if err := recoverMovieDeletions(db, l); err != nil {
		return nil, err
	}
	rows, err := db.Query("SELECT id,name,movie_id,created_at,subtitle_id FROM screening_rooms")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	s := &screenings{db: db, library: l, rooms: make(map[string]*room), chatHits: make(map[string][]time.Time)}
	for rows.Next() {
		rm := &room{viewers: make(map[chan struct{}]string), chatSubs: make(map[chan chatEvent]struct{})}
		var movieID string
		var ms int64
		if err = rows.Scan(&rm.id, &rm.name, &movieID, &ms, &rm.subtitleID); err != nil {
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
