package server

import (
	"database/sql"
	"testing"

	"inbetween/internal/auth"
	"inbetween/internal/database"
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
func seedUser(accounts *auth.Service, c credentials, first bool) (auth.User, error) {
	if first {
		return accounts.Bootstrap(c.Username, c.Password)
	}
	return accounts.CreateUser(c.Username, c.Password)
}
