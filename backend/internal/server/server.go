// Package server menyediakan API HTTP lokal untuk extension.
package server

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"gmapscraper/internal/export"
	"gmapscraper/internal/importer"
	"gmapscraper/internal/scraper"
	"gmapscraper/internal/web"
)

// StartRequest adalah body POST /api/jobs.
type StartRequest struct {
	Queries     []string `json:"queries"`
	Lat         *float64 `json:"lat"`
	Lng         *float64 `json:"lng"`
	Zoom        int      `json:"zoom"`
	Max         int      `json:"max"`
	Concurrency int      `json:"concurrency"`
	ShowBrowser bool     `json:"showBrowser"`
}

const (
	defaultMax         = 50
	limitMax           = 500
	defaultConcurrency = 2
	limitConcurrency   = 5
	limitQueries       = 50
	limitQueryLength   = 200
	maxImportBytes     = 20 << 20
)

// cleanQueries merapikan spasi serta membuang baris kosong dan kata kunci
// yang sama (tanpa membedakan huruf besar/kecil).
func cleanQueries(raw []string) ([]string, error) {
	var out []string
	seen := make(map[string]bool)
	for _, q := range raw {
		q = strings.Join(strings.Fields(q), " ")
		key := strings.ToLower(q)
		if q == "" || seen[key] {
			continue
		}
		if utf8.RuneCountInString(q) > limitQueryLength {
			return nil, fmt.Errorf("kata kunci maksimal %d karakter", limitQueryLength)
		}
		seen[key] = true
		out = append(out, q)
	}
	switch {
	case len(out) == 0:
		return nil, errors.New("kata kunci wajib diisi")
	case len(out) > limitQueries:
		return nil, fmt.Errorf("maksimal %d kata kunci sekaligus", limitQueries)
	}
	return out, nil
}

func (r StartRequest) options() (scraper.Options, error) {
	var zero scraper.Options
	queries, err := cleanQueries(r.Queries)
	if err != nil {
		return zero, err
	}
	switch {
	case (r.Lat == nil) != (r.Lng == nil):
		return zero, errors.New("lat dan lng harus diisi berpasangan")
	case r.Lat != nil && (*r.Lat < -90 || *r.Lat > 90 || *r.Lng < -180 || *r.Lng > 180):
		return zero, errors.New("koordinat tidak valid")
	case r.Zoom != 0 && (r.Zoom < 3 || r.Zoom > 21):
		return zero, errors.New("zoom harus 3-21")
	case r.Max < 0 || r.Max > limitMax:
		return zero, fmt.Errorf("maksimal hasil harus 1-%d", limitMax)
	case r.Concurrency < 0 || r.Concurrency > limitConcurrency:
		return zero, fmt.Errorf("tab paralel harus 1-%d", limitConcurrency)
	}
	opt := scraper.Options{
		Queries: queries, Lat: r.Lat, Lng: r.Lng, Zoom: r.Zoom,
		Max: r.Max, Concurrency: r.Concurrency, ShowBrowser: r.ShowBrowser,
	}
	if opt.Max == 0 {
		opt.Max = defaultMax
	}
	if opt.Concurrency == 0 {
		opt.Concurrency = defaultConcurrency
	}
	return opt, nil
}

// Config mengatur handler API.
type Config struct {
	ChromePath string // diteruskan ke scraper
	NoSandbox  bool   // diteruskan ke scraper (perlu di dalam Docker)
	// Token kosong berarti mode lokal: hanya boleh diakses lewat loopback.
	// Kalau diisi, API selain health dan login wajib memakai token (extension)
	// atau sesi login (dashboard).
	Token string
	// AdminUser dan AdminPassword untuk login dashboard. Password yang lebih
	// pendek dari MinPasswordLength menonaktifkan login.
	AdminUser     string
	AdminPassword string
}

// MinTokenLength adalah panjang minimal token mode server.
const MinTokenLength = 24

// New membuat handler API.
func New(m *Manager, cfg Config) http.Handler {
	mux := http.NewServeMux()
	// Di server tidak ada layar untuk menampilkan jendela browser.
	canShowBrowser := cfg.Token == ""

	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "ok", "app": "gmapscraper", "showBrowser": canShowBrowser,
		})
	})

	// Import CSV hasil export.
	mux.HandleFunc("POST /api/places/import", func(w http.ResponseWriter, r *http.Request) {
		if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "text/csv" {
			writeError(w, http.StatusUnsupportedMediaType, "Content-Type harus text/csv")
			return
		}
		body := http.MaxBytesReader(w, r.Body, maxImportBytes)
		sum, err := importer.Reader(m.store, r.URL.Query().Get("name"), body, time.Now())
		var tooBig *http.MaxBytesError
		switch {
		case errors.As(err, &tooBig):
			writeError(w, http.StatusRequestEntityTooLarge, "file terlalu besar (maksimal 20 MB)")
		case errors.Is(err, importer.ErrFormat):
			writeError(w, http.StatusBadRequest, err.Error())
		case err != nil:
			log.Printf("import gagal: %v", err)
			writeError(w, http.StatusInternalServerError, "import gagal, cek log server")
		default:
			log.Printf("import: %+v", sum)
			writeJSON(w, http.StatusOK, sum)
		}
	})

	mux.HandleFunc("POST /api/jobs", func(w http.ResponseWriter, r *http.Request) {
		if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, "Content-Type harus application/json")
			return
		}
		var req StartRequest
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "JSON tidak valid")
			return
		}
		opt, err := req.options()
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		opt.ChromePath = cfg.ChromePath
		opt.NoSandbox = cfg.NoSandbox
		opt.ShowBrowser = opt.ShowBrowser && canShowBrowser
		job, err := m.Start(opt)
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		log.Printf("job baru: %q (max %d per kata kunci, %d tab)", opt.Queries, opt.Max, opt.Concurrency)
		writeJSON(w, http.StatusAccepted, job)
	})

	mux.HandleFunc("GET /api/jobs/current", func(w http.ResponseWriter, _ *http.Request) {
		job, ok := m.Current()
		if !ok {
			writeError(w, http.StatusNotFound, "belum ada job")
			return
		}
		writeJSON(w, http.StatusOK, job)
	})

	mux.HandleFunc("POST /api/jobs/current/stop", func(w http.ResponseWriter, _ *http.Request) {
		if !m.Stop() {
			writeError(w, http.StatusConflict, "tidak ada proses yang berjalan")
			return
		}
		writeJSON(w, http.StatusAccepted, map[string]string{"status": "stopping"})
	})

	// Data baru dari job terakhir.
	mux.HandleFunc("GET /api/jobs/current/export", func(w http.ResponseWriter, r *http.Request) {
		job, ok := m.Current()
		if !ok {
			writeError(w, http.StatusNotFound, "belum ada job")
			return
		}
		sendExport(w, r, "gmaps-"+job.ID, job.Results)
	})

	// Ringkasan database.
	mux.HandleFunc("GET /api/places", func(w http.ResponseWriter, _ *http.Request) {
		total, err := m.store.Count()
		if err != nil {
			log.Printf("gagal baca database: %v", err)
			writeError(w, http.StatusInternalServerError, "gagal membaca database")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"total": total, "database": m.store.Name()})
	})

	// Seluruh isi database.
	mux.HandleFunc("GET /api/places/export", func(w http.ResponseWriter, r *http.Request) {
		places, err := m.store.All()
		if err != nil {
			log.Printf("gagal baca database: %v", err)
			writeError(w, http.StatusInternalServerError, "gagal membaca database")
			return
		}
		sendExport(w, r, "gmaps-semua-"+time.Now().Format("20060102-150405"), places)
	})

	registerLeads(mux, m.store)
	registerWhatsAppTemplates(mux, m.store)
	registerWhatsAppHistory(mux, m.store)
	login := newAuth(cfg.AdminUser, cfg.AdminPassword)
	login.db = m.store
	login.register(mux, cfg.Token == "")
	login.registerDashboardUsers(mux)
	// Halaman dashboard. Isinya publik; datanya hanya lewat API di atas.
	mux.Handle("GET /", web.Handler())

	return guard(cfg.Token, login, mux)
}

// sendExport mengirim data sebagai file sesuai parameter ?format=.
func sendExport(w http.ResponseWriter, r *http.Request, name string, places []scraper.Place) {
	var (
		buf         bytes.Buffer
		err         error
		ext         = r.URL.Query().Get("format")
		contentType string
	)
	if len(places) == 0 {
		writeError(w, http.StatusNotFound, "belum ada data untuk diexport")
		return
	}
	switch ext {
	case "csv":
		contentType = "text/csv; charset=utf-8"
		err = export.CSV(&buf, places)
	case "xlsx":
		contentType = "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
		err = export.XLSX(&buf, places)
	default:
		writeError(w, http.StatusBadRequest, "format harus csv atau xlsx")
		return
	}
	if err != nil {
		log.Printf("export gagal: %v", err)
		writeError(w, http.StatusInternalServerError, "export gagal")
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.%s"`, name, ext))
	_, _ = w.Write(buf.Bytes())
}

func isLoopback(hostport string) bool {
	host := hostport
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	return host == "127.0.0.1" || host == "localhost"
}

// sameOrigin memeriksa apakah request datang dari halaman server ini sendiri.
// Di server, halaman itu harus dibuka lewat HTTPS.
func sameOrigin(r *http.Request) bool {
	u, err := url.Parse(r.Header.Get("Origin"))
	return err == nil && u.Host == r.Host &&
		(u.Scheme == "https" || (u.Scheme == "http" && isLoopback(r.Host)))
}

// publicAPI boleh diakses tanpa token maupun login.
var publicAPI = map[string]bool{
	"/api/health": true, "/api/auth/me": true, "/api/auth/login": true, "/api/auth/logout": true,
	"/api/auth/extension/login": true, "/api/auth/extension/logout": true,
}

// guard membatasi akses ke dashboard, extension, dan tool seperti curl. Tanpa
// ini, website mana pun yang sedang dibuka bisa menyuruh server scraping.
func guard(token string, login *auth, next *http.ServeMux) http.Handler {
	want := sha256.Sum256([]byte("Bearer " + token))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secureHeaders(w, r)
		// Mode lokal. Cegah DNS rebinding: hanya terima Host loopback.
		if token == "" && !isLoopback(r.Host) {
			writeError(w, http.StatusForbidden, "host tidak diizinkan")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && !sameOrigin(r) {
			if !strings.HasPrefix(origin, "chrome-extension://") {
				writeError(w, http.StatusForbidden, "origin tidak diizinkan")
				return
			}
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Methods", "GET, POST, PATCH, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			h.Set("Access-Control-Allow-Private-Network", "true")
			h.Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if token == "" || !strings.HasPrefix(r.URL.Path, "/api/") || publicAPI[r.URL.Path] {
			next.ServeHTTP(w, r)
			return
		}
		// Dibandingkan lewat hash dengan waktu konstan.
		got := sha256.Sum256([]byte(r.Header.Get("Authorization")))
		if subtle.ConstantTimeCompare(got[:], want[:]) == 1 {
			next.ServeHTTP(w, r)
			return
		}
		user := login.requestUser(r)
		if !user.Active {
			writeError(w, http.StatusUnauthorized, "token API salah, atau belum login")
			return
		}
		// Cookie terkirim otomatis oleh browser, jadi request yang mengubah data
		// wajib datang dari halaman ini sendiri. SameSite saja tidak cukup:
		// subdomain lain dianggap satu situs.
		if r.Method != http.MethodGet && r.Method != http.MethodHead && login.sessionUser(extensionSession(r), true) == "" && !sameOrigin(r) {
			writeError(w, http.StatusForbidden, "origin tidak diizinkan")
			return
		}
		_, pattern := next.Handler(r)
		if !roleAllowed(user.Role, r.Method, pattern) {
			writeError(w, http.StatusForbidden, "Peran akun tidak memiliki akses.")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func secureHeaders(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy",
		"default-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "no-referrer")
	if !isLoopback(r.Host) {
		h.Set("Strict-Transport-Security", "max-age=31536000")
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("gagal kirim JSON: %v", err)
	}
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}
