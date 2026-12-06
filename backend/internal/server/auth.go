package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"gmapscraper/internal/store"
	"golang.org/x/crypto/bcrypt"
)

// MinPasswordLength adalah panjang minimal password dashboard.
const MinPasswordLength = 10

const (
	sessionCookie = "gmaps_session"
	sessionTTL    = 7 * 24 * time.Hour
	// Batas percobaan login gagal dalam satu jendela waktu.
	loginWindow      = 15 * time.Minute
	maxFailuresPerIP = 5
	maxFailures      = 100
)

// auth mengurus login dashboard. Sesi disimpan di memori, jadi server yang
// dijalankan ulang meminta login lagi (misalnya setelah password diganti).
type auth struct {
	user, password string
	now            func() time.Time

	mu       sync.Mutex
	sessions map[[32]byte]dashboardSession
	db       *store.Store
	attempts map[string][]time.Time // IP -> waktu percobaan yang belum berhasil
}

type dashboardSession struct {
	username string
	expires  time.Time
}

func newAuth(user, password string) *auth {
	return &auth{
		user: user, password: password, now: time.Now,
		sessions: make(map[[32]byte]dashboardSession),
		attempts: make(map[string][]time.Time),
	}
}

func (a *auth) enabled() bool { return a.user != "" && len(a.password) >= MinPasswordLength }

// reserve mencatat satu percobaan login. false berarti sudah terlalu banyak.
// Dicatat sebelum password diperiksa supaya request serentak ikut terhitung.
func (a *auth) reserve(ip string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	cutoff := a.now().Add(-loginWindow)
	total := 0
	for key, times := range a.attempts {
		times = slices.DeleteFunc(times, func(t time.Time) bool { return t.Before(cutoff) })
		if len(times) == 0 {
			delete(a.attempts, key)
			continue
		}
		a.attempts[key] = times
		total += len(times)
	}
	if len(a.attempts[ip]) >= maxFailuresPerIP || total >= maxFailures {
		return false
	}
	a.attempts[ip] = append(a.attempts[ip], a.now())
	return true
}

func (a *auth) matches(user, password string) bool {
	equal := func(got, want string) int {
		g, w := sha256.Sum256([]byte(got)), sha256.Sum256([]byte(want))
		return subtle.ConstantTimeCompare(g[:], w[:])
	}
	// Keduanya selalu diperiksa supaya waktunya tidak membocorkan mana yang salah.
	return equal(user, a.user)&equal(password, a.password) == 1
}

func sessionKey(token string, extension bool) [32]byte {
	if extension {
		token = "extension:" + token
	}
	return sha256.Sum256([]byte(token))
}

func (a *auth) createSession(ip, username string, extension bool) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)

	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.attempts, ip)
	for key, session := range a.sessions {
		if a.now().After(session.expires) {
			delete(a.sessions, key)
		}
	}
	a.sessions[sessionKey(token, extension)] = dashboardSession{username, a.now().Add(sessionTTL)}
	return token, nil
}

func (a *auth) sessionUser(token string, extension bool) string {
	if token == "" {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	session := a.sessions[sessionKey(token, extension)]
	if a.now().Before(session.expires) {
		return session.username
	}
	return ""
}

func (a *auth) requestUser(r *http.Request) store.DashboardUser {
	username := a.sessionUser(extensionSession(r), true)
	if username == "" {
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			username = a.sessionUser(cookie.Value, false)
		}
	}
	if username == "" {
		return store.DashboardUser{}
	}
	if username == a.user {
		return store.DashboardUser{Username: username, Role: roleAdmin, Active: true}
	}
	if a.db == nil {
		return store.DashboardUser{}
	}
	user, _, err := a.db.DashboardUser(r.Context(), username)
	if err != nil || !user.Active {
		return store.DashboardUser{}
	}
	return user
}

func (a *auth) revokeUser(username string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for key, session := range a.sessions {
		if session.username == username {
			delete(a.sessions, key)
		}
	}
}

func extensionSession(r *http.Request) string {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Session ")
	if !ok || len(token) != 64 {
		return ""
	}
	return token
}

func (a *auth) revoke(token string, extension bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, sessionKey(token, extension))
}

func (a *auth) setCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: sessionCookie, Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true,
		// Di server, cookie hanya boleh dikirim lewat HTTPS.
		Secure:   !isLoopback(r.Host),
		SameSite: http.SameSiteStrictMode,
	})
}

// clientIP memakai X-Real-IP dari reverse proxy, yang hanya dipercaya kalau
// koneksinya datang dari jaringan lokal.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if ip := net.ParseIP(host); ip != nil && (ip.IsLoopback() || ip.IsPrivate()) {
		if real := net.ParseIP(r.Header.Get("X-Real-IP")); real != nil {
			return real.String()
		}
	}
	return host
}

// register memasang endpoint login. local berarti server mode lokal, yang
// tidak memerlukan login.
func (a *auth) register(mux *http.ServeMux, local bool) {
	mux.HandleFunc("GET /api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		user := a.requestUser(r)
		if local {
			user = store.DashboardUser{Username: "lokal", Role: roleAdmin, Active: true}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"authenticated":  user.Active,
			"role":           user.Role,
			"username":       user.Username,
			"extensionLogin": true,
			"leadTypes":      true,
			"leadTypeFilter": true,
			"loginEnabled":   a.enabled(),
			"local":          local,
		})
	})

	mux.HandleFunc("POST /api/auth/login", a.loginHandler(false))
	mux.HandleFunc("POST /api/auth/extension/login", a.loginHandler(true))
	mux.HandleFunc("POST /api/auth/extension/logout", func(w http.ResponseWriter, r *http.Request) {
		a.revoke(extensionSession(r), true)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			a.revoke(cookie.Value, false)
		}
		a.setCookie(w, r, "", -1)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
}

func (a *auth) loginHandler(extension bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, "Content-Type harus application/json")
			return
		}
		if !a.enabled() {
			writeError(w, http.StatusServiceUnavailable, "Login belum dikonfigurasi di server (ADMIN_PASSWORD).")
			return
		}
		var req struct{ Username, Password string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "JSON tidak valid")
			return
		}
		ip := clientIP(r)
		if !a.reserve(ip) {
			log.Printf("login diblokir sementara untuk %s", ip)
			writeError(w, http.StatusTooManyRequests, "Terlalu banyak percobaan. Coba lagi 15 menit lagi.")
			return
		}
		username := a.user
		matched := a.matches(req.Username, req.Password)
		if !matched && a.db != nil {
			username = strings.ToLower(strings.TrimSpace(req.Username))
			user, hash, err := a.db.DashboardUser(r.Context(), username)
			if err == sql.ErrNoRows {
				hash = "$2a$10$9BPQSNofMNH4E1gKjZf50.gOEWTZ3U9pe6CqiM3DbZj40eU3m.3ki"
			}
			valid := bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) == nil
			matched = err == nil && valid && user.Active
		}
		if !matched {
			log.Printf("login gagal dari %s", ip)
			writeError(w, http.StatusUnauthorized, "Username atau password salah.")
			return
		}
		token, err := a.createSession(ip, username, extension)
		if err != nil {
			log.Printf("gagal membuat sesi: %v", err)
			writeError(w, http.StatusInternalServerError, "gagal membuat sesi")
			return
		}
		log.Printf("login berhasil dari %s", ip)
		if extension {
			writeJSON(w, http.StatusOK, map[string]string{"session": token})
			return
		}
		a.setCookie(w, r, token, int(sessionTTL.Seconds()))
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}
}
