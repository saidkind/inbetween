package auth

import (
	"net/http"

	"inbetween/internal/httpx"
)

func (a *Service) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		s := currentSession(r)
		httpx.JSON(w, 200, struct {
			User
			Expires int64 `json:"expires"`
		}{s.User, s.expires.Unix()})
	})
	mux.HandleFunc("POST /api/auth/logout", a.logout)
	mux.HandleFunc("POST /api/auth/password", a.changePassword)
	mux.HandleFunc("GET /api/admin/users", RequireAdmin(a.users))
	mux.HandleFunc("POST /api/admin/users", RequireAdmin(a.users))
	mux.HandleFunc("PUT /api/admin/users/{id}/password", RequireAdmin(a.resetPassword))
	mux.HandleFunc("PUT /api/admin/users/{id}/role", a.setUserRole)
	mux.HandleFunc("PUT /api/admin/users/{id}/status", RequireAdmin(a.setUserStatus))
}
