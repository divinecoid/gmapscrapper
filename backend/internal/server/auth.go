package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"slices"
	"sync"
	"time"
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
	sessions map[[32]byte]time.Time // hash token -> kedaluwarsa
	attempts map[string][]time.Time // IP -> waktu percobaan yang belum berhasil
}

func newAuth(user, password string) *auth {
	return &auth{
		user: user, password: password, now: time.Now,
		sessions: make(map[[32]byte]time.Time),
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

func (a *auth) createSession(ip string) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)

	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.attempts, ip)
	for key, expires := range a.sessions {
		if a.now().After(expires) {
			delete(a.sessions, key)
		}
	}
	a.sessions[sha256.Sum256([]byte(token))] = a.now().Add(sessionTTL)
	return token, nil
}

// loggedIn memeriksa cookie sesi.
func (a *auth) loggedIn(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	expires, ok := a.sessions[sha256.Sum256([]byte(cookie.Value))]
	return ok && a.now().Before(expires)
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
		writeJSON(w, http.StatusOK, map[string]bool{
			"authenticated": local || a.loggedIn(r),
			"loginEnabled":  a.enabled(),
			"local":         local,
		})
	})

	mux.HandleFunc("POST /api/auth/login", func(w http.ResponseWriter, r *http.Request) {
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
		if !a.matches(req.Username, req.Password) {
			log.Printf("login gagal dari %s", ip)
			writeError(w, http.StatusUnauthorized, "Username atau password salah.")
			return
		}
		token, err := a.createSession(ip)
		if err != nil {
			log.Printf("gagal membuat sesi: %v", err)
			writeError(w, http.StatusInternalServerError, "gagal membuat sesi")
			return
		}
		log.Printf("login berhasil dari %s", ip)
		a.setCookie(w, r, token, int(sessionTTL.Seconds()))
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})

	mux.HandleFunc("POST /api/auth/logout", func(w http.ResponseWriter, r *http.Request) {
		if cookie, err := r.Cookie(sessionCookie); err == nil {
			a.mu.Lock()
			delete(a.sessions, sha256.Sum256([]byte(cookie.Value)))
			a.mu.Unlock()
		}
		a.setCookie(w, r, "", -1)
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
}
