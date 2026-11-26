package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/bcrypt"

	"inbetween/internal/httpx"
)

type Profile struct {
	Nickname  string `json:"nickname"`
	AvatarURL string `json:"avatarUrl"`
}

type User struct {
	Profile
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Role     string `json:"role"`
	Disabled bool   `json:"disabled"`
}
type credentials struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type activeRequest struct {
	userID int64
	cancel context.CancelFunc
}

type Service struct {
	db          *sql.DB
	dummyHash   []byte
	mu          sync.Mutex
	active      map[[32]byte]map[*http.Request]activeRequest
	loginMu     sync.Mutex
	loginWindow time.Time
	attempts    map[string]int
	hashSlots   chan struct{}
}

func New(db *sql.DB) (*Service, error) {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS users (
		id INTEGER PRIMARY KEY, username TEXT NOT NULL COLLATE NOCASE UNIQUE,
		password_hash BLOB NOT NULL, role TEXT NOT NULL CHECK(role IN ('admin','user'))
	);
	CREATE TABLE IF NOT EXISTS user_profiles (
        user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
        nickname TEXT NOT NULL DEFAULT '', avatar_url TEXT NOT NULL DEFAULT '', avatar BLOB
    );
    CREATE TABLE IF NOT EXISTS sessions (
		token_hash BLOB PRIMARY KEY, user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
		expires INTEGER NOT NULL
	);
	CREATE INDEX IF NOT EXISTS sessions_expires ON sessions(expires);
	CREATE TABLE IF NOT EXISTS delegated_admins (
        user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
    );
    CREATE VIEW IF NOT EXISTS account_access AS SELECT u.id, u.username, u.password_hash,
        CASE WHEN u.role='admin' THEN 'admin' WHEN d.user_id IS NOT NULL THEN 'manager' ELSE 'user' END AS role
        FROM users u LEFT JOIN delegated_admins d ON d.user_id=u.id;
    CREATE TABLE IF NOT EXISTS disabled_users (
		user_id INTEGER PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE
	);`)
	if err != nil {
		return nil, err
	}
	dummy, err := bcrypt.GenerateFromPassword([]byte("unused password for timing"), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}
	return &Service{db: db, dummyHash: dummy, active: make(map[[32]byte]map[*http.Request]activeRequest), attempts: make(map[string]int), hashSlots: make(chan struct{}, 4)}, nil
}

var validName = regexp.MustCompile(`^[\p{L}\p{N}_.-]{1,48}$`)

func (a *Service) create(c credentials, first bool) (User, error) {
	u := User{Username: strings.TrimSpace(c.Username), Role: "user"}
	if !validName.MatchString(u.Username) {
		return u, httpx.InputError("用户名可使用 1 至 48 个字母、汉字、数字、点、横线或下划线。")
	}
	hash, err := hashPassword(c.Password)
	if err != nil {
		return u, err
	}
	query := "INSERT INTO users(username,password_hash,role) VALUES(?,?,?)"
	if first {
		u.Role = "admin"
		query = "INSERT INTO users(username,password_hash,role) SELECT ?,?,? WHERE NOT EXISTS (SELECT 1 FROM users)"
	}
	result, err := a.db.Exec(query, u.Username, hash, u.Role)
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) && sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique {
		return u, httpx.InputError("这个用户名已被使用。")
	}
	if err != nil {
		return u, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return u, err
	}
	if n == 0 {
		return u, httpx.InputError("已有用户，无法再次初始化超管。")
	}
	u.ID, err = result.LastInsertId()
	return u, err
}

func (a *Service) HasAdmin() (bool, error) {
	var count int
	err := a.db.QueryRow("SELECT COUNT(*) FROM users WHERE role='admin'").Scan(&count)
	return count > 0, err
}

func (a *Service) Bootstrap(username, password string) (User, error) {
	return a.create(credentials{Username: username, Password: password}, true)
}

func (a *Service) CreateUser(username, password string) (User, error) {
	return a.create(credentials{Username: username, Password: password}, false)
}

func hashPassword(password string) ([]byte, error) {
	if utf8.RuneCountInString(password) < 8 || len(password) > 72 {
		return nil, httpx.InputError("密码至少 8 个字符，最多 72 字节。")
	}
	return bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
}
