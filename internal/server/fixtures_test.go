package server

import (
	"database/sql"
	"testing"

	"inbetween/internal/auth"
	"inbetween/internal/database"
	"inbetween/internal/settings"
)

type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func testAccounts(t *testing.T, dir string) (*sql.DB, *auth.Service) {
	t.Helper()
	db, err := database.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	service, err := auth.New(db)
	if err != nil {
		t.Fatal(err)
	}
	return db, service
}

// testLibrary needs a settings store because uploads read the size limit. The
// store keeps its database beside the library, not inside it, so tests can
// still assert that a failed upload leaves the media directory empty.
func testLibrary(t *testing.T, dir string) library {
	t.Helper()
	db, err := database.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store, err := settings.Open(db)
	if err != nil {
		t.Fatal(err)
	}
	return library{dir: dir, settings: store}
}

func seedUser(accounts *auth.Service, c credentials, first bool) (auth.User, error) {
	if first {
		return accounts.Bootstrap(c.Username, c.Password)
	}
	return accounts.CreateUser(c.Username, c.Password)
}
