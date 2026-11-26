package auth

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"golang.org/x/crypto/bcrypt"

	"inbetween/internal/httpx"
)

func RequireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if role := currentSession(r).User.Role; role != "admin" && role != "manager" {
			httpx.Error(w, http.StatusForbidden, "此操作需要管理员权限。")
			return
		}
		next(w, r)
	}
}

// Account changes and session revocation must become visible together. protect
// uses the same lock to register active downloads, SSE and WebSocket requests.
func (a *Service) updateAccess(ctx context.Context, id int64, revoke bool, change func(*sql.Tx) error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	tx, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = change(tx); err != nil {
		return err
	}
	if revoke {
		if _, err = tx.ExecContext(ctx, "DELETE FROM sessions WHERE user_id=?", id); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if revoke {
		for _, requests := range a.active {
			for _, req := range requests {
				if req.userID == id {
					req.cancel()
				}
			}
		}
	}
	return nil
}

func (a *Service) changePassword(w http.ResponseWriter, r *http.Request) {
	var form struct {
		Current string `json:"currentPassword"`
		New     string `json:"newPassword"`
	}
	if !httpx.ReadJSON(w, r, &form, "提交的账号信息无效。") {
		return
	}
	if !a.allowLogin(r.RemoteAddr) {
		w.Header().Set("Retry-After", "60")
		httpx.Error(w, 429, "密码验证过于频繁，请稍后重试。")
		return
	}
	select {
	case a.hashSlots <- struct{}{}:
		defer func() { <-a.hashSlots }()
	default:
		httpx.Error(w, 429, "密码服务繁忙，请稍后重试。")
		return
	}
	id := currentSession(r).User.ID
	var oldHash []byte
	if err := a.db.QueryRowContext(r.Context(), "SELECT password_hash FROM users WHERE id=?", id).Scan(&oldHash); err != nil {
		httpx.Failure(w, err)
		return
	}
	if len(form.Current) > 72 || bcrypt.CompareHashAndPassword(oldHash, []byte(form.Current)) != nil {
		httpx.Error(w, 400, "当前密码不正确。")
		return
	}
	newHash, err := hashPassword(form.New)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	err = a.updateAccess(r.Context(), id, true, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), "UPDATE users SET password_hash=? WHERE id=? AND password_hash=?", newHash, id, oldHash)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return httpx.InputError("账号密码已变更，请重新登录。")
		}
		return err
	})
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	http.SetCookie(w, cookieFor(r, "", -1))
	w.WriteHeader(http.StatusNoContent)
}

func targetID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		httpx.Error(w, 404, "找不到该用户。")
		return 0, false
	}
	return id, true
}

// Check the target in the same transaction as the change: another request
// may have promoted an ordinary user while a password was being hashed.
func (a *Service) updateManaged(r *http.Request, id int64, revoke bool, change func(*sql.Tx) error) error {
	return a.updateAccess(r.Context(), id, revoke, func(tx *sql.Tx) error {
		var role, actor string
		err := tx.QueryRowContext(r.Context(), `SELECT target.role, actor.role
			FROM account_access target JOIN account_access actor ON actor.id=?
			WHERE target.id=?`, currentSession(r).User.ID, id).Scan(&role, &actor)
		if errors.Is(err, sql.ErrNoRows) {
			return httpx.Problem{Status: 404, Message: "找不到该用户。"}
		}
		if err != nil {
			return err
		}
		if actor == "user" || role == "admin" || (role == "manager" && actor != "admin") {
			return httpx.Problem{Status: 403, Message: "没有权限修改该账号。"}
		}
		return change(tx)
	})
}

func (a *Service) setUserRole(w http.ResponseWriter, r *http.Request) {
	if currentSession(r).User.Role != "admin" {
		httpx.Error(w, 403, "只有超管可以授予或收回管理员权限。")
		return
	}
	id, ok := targetID(w, r)
	if !ok {
		return
	}
	var form struct {
		Role string `json:"role"`
	}
	if !httpx.ReadJSON(w, r, &form, "提交的账号信息无效。") {
		return
	}
	if form.Role != "manager" && form.Role != "user" {
		httpx.Error(w, 400, "请选择普通用户或管理员。")
		return
	}
	err := a.updateManaged(r, id, false, func(tx *sql.Tx) error {
		if form.Role == "manager" {
			_, err := tx.ExecContext(r.Context(), "INSERT INTO delegated_admins(user_id) VALUES(?) ON CONFLICT DO NOTHING", id)
			return err
		}
		_, err := tx.ExecContext(r.Context(), "DELETE FROM delegated_admins WHERE user_id=?", id)
		return err
	})
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Service) resetPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := targetID(w, r)
	if !ok {
		return
	}
	var form struct {
		New string `json:"newPassword"`
	}
	if !httpx.ReadJSON(w, r, &form, "提交的账号信息无效。") {
		return
	}
	hash, err := hashPassword(form.New)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	err = a.updateManaged(r, id, true, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(r.Context(), "UPDATE users SET password_hash=? WHERE id=?", hash, id)
		return err
	})
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Service) setUserStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := targetID(w, r)
	if !ok {
		return
	}
	var form struct {
		Disabled *bool `json:"disabled"`
	}
	if !httpx.ReadJSON(w, r, &form, "提交的账号信息无效。") {
		return
	}
	if form.Disabled == nil {
		httpx.Error(w, 400, "请选择账号状态。")
		return
	}
	disabled := *form.Disabled
	err := a.updateManaged(r, id, disabled, func(tx *sql.Tx) error {
		if disabled {
			_, err := tx.ExecContext(r.Context(), "INSERT INTO disabled_users(user_id) VALUES(?) ON CONFLICT(user_id) DO NOTHING", id)
			return err
		}
		_, err := tx.ExecContext(r.Context(), "DELETE FROM disabled_users WHERE user_id=?", id)
		return err
	})
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *Service) users(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		var c credentials
		if !httpx.ReadJSON(w, r, &c, "提交的账号信息无效。") {
			return
		}
		u, err := a.CreateUser(c.Username, c.Password)
		if err != nil {
			httpx.Failure(w, err)
			return
		}
		httpx.JSON(w, 201, u)
		return
	}
	rows, err := a.db.QueryContext(r.Context(), `SELECT u.id,u.username,u.role,u.id IN (SELECT user_id FROM disabled_users),COALESCE(p.nickname,''),COALESCE(p.avatar_url,'')
        FROM account_access u LEFT JOIN user_profiles p ON p.user_id=u.id ORDER BY u.id`)
	if err != nil {
		httpx.Failure(w, err)
		return
	}
	defer rows.Close()
	list := []User{}
	for rows.Next() {
		var u User
		if err = rows.Scan(&u.ID, &u.Username, &u.Role, &u.Disabled, &u.Nickname, &u.AvatarURL); err != nil {
			httpx.Failure(w, err)
			return
		}
		list = append(list, u)
	}
	if err = rows.Err(); err != nil {
		httpx.Failure(w, err)
		return
	}
	httpx.JSON(w, 200, list)
}
