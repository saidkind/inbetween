package settings

import (
	"errors"
	"testing"

	"inbetween/internal/database"
	"inbetween/internal/httpx"
)

func openStore(t *testing.T) (*Store, func(string) error) {
	t.Helper()
	db, err := database.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store, err := Open(db)
	if err != nil {
		t.Fatal(err)
	}
	return store, func(query string) error {
		_, err := db.Exec(query)
		return err
	}
}

func TestMaxUploadBytesDefaultsPersistsAndFallsBack(t *testing.T) {
	store, exec := openStore(t)
	limit, err := store.MaxUploadBytes()
	if err != nil || limit != DefaultMaxUploadBytes {
		t.Fatalf("default limit: %d, %v", limit, err)
	}
	if err := store.SetMaxUploadBytes(2 << 30); err != nil {
		t.Fatal(err)
	}
	if limit, err = store.MaxUploadBytes(); err != nil || limit != 2<<30 {
		t.Fatalf("stored limit: %d, %v", limit, err)
	}
	// A value that no longer parses must not block uploads.
	if err := exec("UPDATE settings SET value='nonsense' WHERE key='max_upload_bytes'"); err != nil {
		t.Fatal(err)
	}
	if limit, err = store.MaxUploadBytes(); err != nil || limit != DefaultMaxUploadBytes {
		t.Fatalf("unreadable limit: %d, %v", limit, err)
	}
}

func TestMaxUploadBytesRejectsValuesOutsideTheRange(t *testing.T) {
	store, _ := openStore(t)
	for _, limit := range []int64{0, MinMaxUploadBytes - 1, MaxMaxUploadBytes + 1, 1 << 40} {
		var bad httpx.InputError
		if err := store.SetMaxUploadBytes(limit); !errors.As(err, &bad) {
			t.Fatalf("limit %d should be rejected, got %v", limit, err)
		}
	}
	if err := store.SetMaxUploadBytes(MinMaxUploadBytes); err != nil {
		t.Fatal(err)
	}
	if err := store.SetMaxUploadBytes(MaxMaxUploadBytes); err != nil {
		t.Fatal(err)
	}
}

func TestDescribe(t *testing.T) {
	for _, c := range []struct {
		bytes int64
		want  string
	}{
		{8 << 30, "8 GiB"},
		{2 << 30, "2 GiB"},
		{1536 << 20, "1.5 GiB"},
		{512 << 20, "512 MiB"},
		{1024, "1 KiB"},
		{700, "700 B"},
	} {
		if got := Describe(c.bytes); got != c.want {
			t.Errorf("Describe(%d) = %q, want %q", c.bytes, got, c.want)
		}
	}
}
