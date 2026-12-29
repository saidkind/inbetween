package settings

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"inbetween/internal/httpx"
)

// One movie file per upload. The administrator can raise or lower the limit
// within this range; the default keeps the documented 8 GiB.
const (
	DefaultMaxUploadBytes int64 = 8 << 30
	MinMaxUploadBytes     int64 = 1 << 30
	MaxMaxUploadBytes     int64 = 100 << 30
)

const maxUploadKey = "max_upload_bytes"

type Store struct{ db *sql.DB }

func Open(db *sql.DB) (*Store, error) {
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS settings (
		key TEXT PRIMARY KEY, value TEXT NOT NULL
	)`); err != nil {
		return nil, err
	}
	return &Store{db: db}, nil
}

// Describe renders a byte count for messages: "8 GiB", "1.5 GiB", "512 MiB".
func Describe(bytes int64) string {
	for _, unit := range []struct {
		size int64
		name string
	}{{1 << 30, "GiB"}, {1 << 20, "MiB"}, {1 << 10, "KiB"}} {
		if bytes >= unit.size {
			value := float64(bytes) / float64(unit.size)
			return strconv.FormatFloat(value, 'f', -1, 64) + " " + unit.name
		}
	}
	return strconv.FormatInt(bytes, 10) + " B"
}

// MaxUploadBytes is the administrator's limit for one movie file. A missing or
// unrecognised value falls back to the default instead of blocking uploads.
func (s *Store) MaxUploadBytes() (int64, error) {
	var raw string
	err := s.db.QueryRow("SELECT value FROM settings WHERE key=?", maxUploadKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultMaxUploadBytes, nil
	}
	if err != nil {
		return 0, err
	}
	limit, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || limit < MinMaxUploadBytes || limit > MaxMaxUploadBytes {
		return DefaultMaxUploadBytes, nil
	}
	return limit, nil
}

func (s *Store) SetMaxUploadBytes(limit int64) error {
	if limit < MinMaxUploadBytes || limit > MaxMaxUploadBytes {
		return httpx.InputError(fmt.Sprintf("上传上限需在 %s 到 %s 之间。", Describe(MinMaxUploadBytes), Describe(MaxMaxUploadBytes)))
	}
	_, err := s.db.Exec(`INSERT INTO settings(key,value) VALUES(?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, maxUploadKey, strconv.FormatInt(limit, 10))
	return err
}

const DefaultReserve = 10 << 30

func (s *Store) DiskReserve() (int64, error) {
	var n int64
	err := s.db.QueryRow("SELECT value FROM settings WHERE key='disk_reserve_bytes'").Scan(&n)
	if errors.Is(err, sql.ErrNoRows) {
		return DefaultReserve, nil
	}
	return n, err
}

func (s *Store) SetDiskReserve(n int64) error {
	if n < 0 || n > 1<<50 || n%(1<<30) != 0 {
		return httpx.InputError("请填写非负整数 GiB。")
	}
	_, err := s.db.Exec("INSERT INTO settings(key,value) VALUES('disk_reserve_bytes',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", strconv.FormatInt(n, 10))
	return err
}
