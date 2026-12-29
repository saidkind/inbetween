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
	if version < 4 {
		if _, err := tx.Exec(`CREATE TABLE room_playback (
			room_id TEXT NOT NULL REFERENCES screening_rooms(id) ON DELETE CASCADE,
			movie_id TEXT NOT NULL,
			position REAL NOT NULL,
			subtitle_id TEXT NOT NULL,
			offsets TEXT NOT NULL,
			PRIMARY KEY(room_id,movie_id)
		)`); err != nil {
			return err
		}
		if _, err := tx.Exec("PRAGMA user_version=4"); err != nil {
			return err
		}
	}
	if version < 5 {
		if _, err := tx.Exec(`ALTER TABLE screening_rooms ADD COLUMN wait_enabled INTEGER NOT NULL DEFAULT 0;
			ALTER TABLE screening_rooms ADD COLUMN ready_enabled INTEGER NOT NULL DEFAULT 0;
			PRAGMA user_version=5;`); err != nil {
			return err
		}
	}
	if version < 6 {
		if _, err := tx.Exec(`ALTER TABLE room_playback ADD COLUMN audio_id INTEGER NOT NULL DEFAULT 0; PRAGMA user_version=6;`); err != nil {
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
	rows, err := db.Query(`SELECT r.id,r.name,r.movie_id,r.created_at,
		COALESCE(p.subtitle_id,r.subtitle_id),COALESCE(p.position,0),COALESCE(p.offsets,'{}'),COALESCE(p.audio_id,0),r.wait_enabled,r.ready_enabled
		FROM screening_rooms r LEFT JOIN room_playback p ON p.room_id=r.id AND p.movie_id=r.movie_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	s := &screenings{db: db, library: l, rooms: make(map[string]*room), chatHits: make(map[string][]time.Time)}
	for rows.Next() {
		rm := &room{viewers: make(map[chan struct{}]string), chatSubs: make(map[chan chatEvent]struct{})}
		var movieID, track, offsets string
		var position float64
		var audio int
		var ms int64
		if err = rows.Scan(&rm.id, &rm.name, &movieID, &ms, &track, &position, &offsets, &audio, &rm.watch.waitEnabled, &rm.watch.readyEnabled); err != nil {
			return nil, err
		}
		rm.createdAt = time.UnixMilli(ms).UTC()
		if movieID != "" {
			rm.movie, err = readMovie(filepath.Join(l.dir, movieID))
			if err != nil {
				return nil, err
			}
			rm.playback, err = restorePlayback(rm.movie, position, track, offsets, audio)
			if err != nil {
				return nil, err
			}
		}
		s.rooms[rm.id] = rm
	}
	return s, rows.Err()
}
