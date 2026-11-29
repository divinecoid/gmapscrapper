// Package server menyediakan API HTTP lokal untuk extension.
package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"gmapscraper/internal/export"
	"gmapscraper/internal/scraper"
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

// New membuat handler API. chromePath diteruskan ke scraper.
func New(m *Manager, chromePath string) http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok", "app": "gmapscraper"})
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
		opt.ChromePath = chromePath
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

	return guard(mux)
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

// guard membatasi akses ke extension browser dan tool lokal. Tanpa ini,
// website mana pun yang sedang dibuka bisa menyuruh server lokal scraping.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Cegah DNS rebinding: hanya terima Host loopback.
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		if host != "127.0.0.1" && host != "localhost" {
			writeError(w, http.StatusForbidden, "host tidak diizinkan")
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" {
			if !strings.HasPrefix(origin, "chrome-extension://") {
				writeError(w, http.StatusForbidden, "origin tidak diizinkan")
				return
			}
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", origin)
			h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			h.Set("Access-Control-Allow-Headers", "Content-Type")
			h.Set("Access-Control-Allow-Private-Network", "true")
			h.Set("Vary", "Origin")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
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
