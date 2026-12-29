package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"time"
)

const saveInterval = 10 * time.Second

// Only the room clock advances. A checkpoint never changes the clock, the
// revision, or the position sent to a viewer.
type playback struct {
	playing      bool
	position     float64
	updated      time.Time
	offset       float64
	audioID      int
	subtitleID   string
	offsets      map[string]float64
	resume       bool
	revision     uint64
	seekRevision uint64
}

func (p playback) positionAt(now time.Time) float64 {
	if p.playing {
		// During a synchronized recovery the leading viewers wait at the
		// pause point while the stalled player finishes its missed seconds.
		return p.position + max(0, now.Sub(p.updated).Seconds())
	}
	return p.position
}

// Keep older snapshots valid if a control fails to commit.
func (p *playback) rememberOffset(id string) {
	p.offsets = maps.Clone(p.offsets)
	if p.offsets == nil {
		p.offsets = make(map[string]float64)
	}
	p.offsets[id] = p.offset
}

func restorePlayback(m movie, position float64, subtitleID, offsets string, audio int) (playback, error) {
	p := playback{position: position, resume: position > 0, subtitleID: subtitleID}
	if err := json.Unmarshal([]byte(offsets), &p.offsets); err != nil {
		return playback{}, err
	}
	if _, ok := m.track(subtitleID); !ok {
		p.subtitleID = ""
		if len(m.Tracks) > 0 {
			p.subtitleID = m.Tracks[0].ID
		}
	}
	if audio > 0 && audio <= len(m.AudioTracks) {
		p.audioID = audio
	}
	p.offset = p.offsets[p.subtitleID]
	return p, nil
}

type playbackWriter interface {
	Exec(string, ...any) (sql.Result, error)
}

// Call with rm.mu held. Checking the catalog in the same statement prevents a
// late checkpoint from recreating a row for a removed film.
func (rm *room) savePlayback(db playbackWriter, now time.Time) error {
	if rm.deleted || rm.movie.ID == "" {
		return nil
	}
	offsets, err := json.Marshal(rm.offsets)
	if err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO room_playback(room_id,movie_id,position,subtitle_id,offsets,audio_id)
		SELECT id,movie_id,?,?,?,? FROM screening_rooms WHERE id=? AND movie_id=?
		ON CONFLICT(room_id,movie_id) DO UPDATE SET
			position=excluded.position, subtitle_id=excluded.subtitle_id, offsets=excluded.offsets,audio_id=excluded.audio_id`,
		rm.positionAt(now), rm.selectedSubtitle().ID, string(offsets), rm.selectedAudio(), rm.id, rm.movie.ID)
	return err
}

// One timer per playing room, independent of the number of open tabs.
func (s *screenings) scheduleSave(rm *room) {
	if rm.saveTimer != nil || !rm.playing || rm.deleted || len(rm.viewers) == 0 {
		return
	}
	rm.saveTimer = time.AfterFunc(saveInterval, func() {
		rm.mu.Lock()
		defer rm.mu.Unlock()
		rm.saveTimer = nil
		if !rm.deleted && rm.playing && len(rm.viewers) > 0 {
			if err := rm.savePlayback(s.db, time.Now()); err != nil {
				log.Printf("save room %s playback: %v", rm.id, err)
			}
			s.scheduleSave(rm)
		}
	})
}

func (s *screenings) switchMovie(rm *room, m movie) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := rm.savePlayback(tx, time.Now()); err != nil {
		return err
	}
	var pos float64
	var audio int
	var track, offsets string
	err = tx.QueryRow("SELECT position,subtitle_id,offsets,audio_id FROM room_playback WHERE room_id=? AND movie_id=?", rm.id, m.ID).Scan(&pos, &track, &offsets, &audio)
	if errors.Is(err, sql.ErrNoRows) {
		offsets = "{}"
	} else if err != nil {
		return err
	}
	p, err := restorePlayback(m, pos, track, offsets, audio)
	if err != nil {
		return err
	}
	if _, err := tx.Exec("UPDATE screening_rooms SET movie_id=?, subtitle_id=? WHERE id=?", m.ID, p.subtitleID, rm.id); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for connection := range rm.connections {
		s.pool.withdraw("", connection)
	}
	rm.setMovie(m, p)
	return nil
}
