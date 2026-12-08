package server

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"golang.org/x/crypto/bcrypt"

	"gmapscraper/internal/store"
)

const (
	roleAdmin      = "admin"
	roleConsultant = "consultant"
	roleViewer     = "viewer"
)

var dashboardUsername = regexp.MustCompile(`^[a-z0-9][a-z0-9._@+-]{2,79}$`)

func roleAllowed(role, method, pattern string) bool {
	if role == roleAdmin {
		return true
	}
	if role != roleViewer && role != roleConsultant {
		return false
	}

	switch pattern {
	case "GET /api/leads", "GET /api/whatsapp-history/stats":
		return method == http.MethodGet || method == http.MethodHead
	}
	if role != roleConsultant {
		return false
	}
	switch pattern {
	case "GET /api/leads/{id}/conversation", "POST /api/leads", "PATCH /api/leads/{id}", "POST /api/leads/{id}/complete-whatsapp-intro", "POST /api/leads/{id}/record-contact",
		"GET /api/whatsapp-templates", "GET /api/whatsapp-history/settings", "POST /api/whatsapp-history/messages",
		"GET /api/places", "GET /api/jobs/current", "GET /api/jobs/stream":
		return true
	}
	return false
}

func validDashboardRole(role string) bool {
	return role == roleAdmin || role == roleConsultant || role == roleViewer
}

func (a *auth) registerDashboardUsers(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/users", func(w http.ResponseWriter, r *http.Request) {
		users, err := a.db.DashboardUsers(r.Context())
		if err != nil {
			writeError(w, 500, "Gagal memuat pengguna.")
			return
		}
		writeJSON(w, http.StatusOK, users)
	})
	mux.HandleFunc("POST /api/users", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Username, Password, Role string }
		if !decodeJSONBody(w, r, &req, 2048) {
			return
		}
		username := strings.ToLower(strings.TrimSpace(req.Username))
		if !dashboardUsername.MatchString(username) || strings.EqualFold(username, a.user) ||
			!validDashboardRole(req.Role) || len(req.Password) < MinPasswordLength || len(req.Password) > 72 {
			writeError(w, http.StatusBadRequest, "Isi username yang valid, password 10–72 byte, dan peran pengguna.")
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
		if err != nil {
			writeError(w, 500, "Gagal menyiapkan akun.")
			return
		}
		added, err := a.db.AddDashboardUser(r.Context(), username, string(hash), req.Role)
		if err != nil {
			writeError(w, 500, "Gagal menyimpan pengguna.")
			return
		}
		if !added {
			writeError(w, http.StatusConflict, "Username sudah digunakan.")
			return
		}
		writeJSON(w, http.StatusCreated, store.DashboardUser{Username: username, Role: req.Role, Active: true})
	})
	mux.HandleFunc("PATCH /api/users/{username}", func(w http.ResponseWriter, r *http.Request) {
		username := r.PathValue("username")
		var req struct {
			Role   string `json:"role"`
			Active *bool  `json:"active"`
		}
		if !decodeJSONBody(w, r, &req, 1024) {
			return
		}
		if !dashboardUsername.MatchString(username) || !validDashboardRole(req.Role) || req.Active == nil {
			writeError(w, http.StatusBadRequest, "Peran dan status akun wajib diisi.")
			return
		}
		if a.requestUser(r).Username == username {
			writeError(w, http.StatusBadRequest, "Gunakan akun admin lain untuk mengubah akses akun ini.")
			return
		}
		user := store.DashboardUser{Username: username, Role: req.Role, Active: *req.Active}
		err := a.db.UpdateDashboardUser(r.Context(), user)
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusNotFound, "Pengguna tidak ditemukan.")
			return
		}
		if err != nil {
			writeError(w, 500, "Gagal mengubah akses.")
			return
		}
		a.revokeUser(username)
		writeJSON(w, http.StatusOK, user)
	})
}
