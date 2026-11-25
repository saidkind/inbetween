package main

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"golang.org/x/crypto/bcrypt"
)

func adminOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if role := currentSession(r).User.Role; role != "admin" && role != "manager" {
			authError(w, http.StatusForbidden, "此操作需要管理员权限。")
			return
		}
		next(w, r)
	}
}

// Account changes and session revocation must become visible together. protect
// uses the same lock to register active downloads, SSE and WebSocket requests.
func (a *accounts) updateAccess(ctx context.Context, id int64, revoke bool, change func(*sql.Tx) error) error {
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

func (a *accounts) changePassword(w http.ResponseWriter, r *http.Request) {
	var form struct {
		Current string `json:"currentPassword"`
		New     string `json:"newPassword"`
	}
	if !readAccountInput(w, r, &form) {
		return
	}
	if !a.allowLogin(r.RemoteAddr) {
		w.Header().Set("Retry-After", "60")
		authError(w, 429, "密码验证过于频繁，请稍后重试。")
		return
	}
	select {
	case a.hashSlots <- struct{}{}:
		defer func() { <-a.hashSlots }()
	default:
		authError(w, 429, "密码服务繁忙，请稍后重试。")
		return
	}
	id := currentSession(r).User.ID
	var oldHash []byte
	if err := a.db.QueryRowContext(r.Context(), "SELECT password_hash FROM users WHERE id=?", id).Scan(&oldHash); err != nil {
		failure(w, err)
		return
	}
	if len(form.Current) > 72 || bcrypt.CompareHashAndPassword(oldHash, []byte(form.Current)) != nil {
		authError(w, 400, "当前密码不正确。")
		return
	}
	newHash, err := hashPassword(form.New)
	if err != nil {
		failure(w, err)
		return
	}
	err = a.updateAccess(r.Context(), id, true, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(r.Context(), "UPDATE users SET password_hash=? WHERE id=? AND password_hash=?", newHash, id, oldHash)
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if err == nil && n != 1 {
			return inputError{"账号密码已变更，请重新登录。"}
		}
		return err
	})
	if err != nil {
		failure(w, err)
		return
	}
	http.SetCookie(w, cookieFor(r, "", -1))
	w.WriteHeader(http.StatusNoContent)
}

func targetID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id < 1 {
		authError(w, 404, "找不到该用户。")
		return 0, false
	}
	return id, true
}

// Check the target in the same transaction as the change: another request
// may have promoted an ordinary user while a password was being hashed.
func (a *accounts) updateManaged(r *http.Request, id int64, revoke bool, change func(*sql.Tx) error) error {
	return a.updateAccess(r.Context(), id, revoke, func(tx *sql.Tx) error {
		var role, actor string
		err := tx.QueryRowContext(r.Context(), `SELECT target.role, actor.role
			FROM account_access target JOIN account_access actor ON actor.id=?
			WHERE target.id=?`, currentSession(r).User.ID, id).Scan(&role, &actor)
		if errors.Is(err, sql.ErrNoRows) {
			return httpProblem{404, "找不到该用户。"}
		}
		if err != nil {
			return err
		}
		if actor == "user" || role == "admin" || (role == "manager" && actor != "admin") {
			return httpProblem{403, "没有权限修改该账号。"}
		}
		return change(tx)
	})
}

func (a *accounts) setUserRole(w http.ResponseWriter, r *http.Request) {
	if currentSession(r).User.Role != "admin" {
		authError(w, 403, "只有超管可以授予或收回管理员权限。")
		return
	}
	id, ok := targetID(w, r)
	if !ok {
		return
	}
	var form struct {
		Role string `json:"role"`
	}
	if !readAccountInput(w, r, &form) {
		return
	}
	if form.Role != "manager" && form.Role != "user" {
		authError(w, 400, "请选择普通用户或管理员。")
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
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *accounts) resetPassword(w http.ResponseWriter, r *http.Request) {
	id, ok := targetID(w, r)
	if !ok {
		return
	}
	var form struct {
		New string `json:"newPassword"`
	}
	if !readAccountInput(w, r, &form) {
		return
	}
	hash, err := hashPassword(form.New)
	if err != nil {
		failure(w, err)
		return
	}
	err = a.updateManaged(r, id, true, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(r.Context(), "UPDATE users SET password_hash=? WHERE id=?", hash, id)
		return err
	})
	if err != nil {
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *accounts) setUserStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := targetID(w, r)
	if !ok {
		return
	}
	var form struct {
		Disabled *bool `json:"disabled"`
	}
	if !readAccountInput(w, r, &form) {
		return
	}
	if form.Disabled == nil {
		authError(w, 400, "请选择账号状态。")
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
		failure(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
