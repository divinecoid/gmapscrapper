package server

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store"
)

const leadsPageSize = 50

// leadFilter membaca ?status= dan ?q=.
func leadFilter(r *http.Request) (store.Filter, error) {
	f := store.Filter{
		Status: r.URL.Query().Get("status"),
		Search: strings.TrimSpace(r.URL.Query().Get("q")),
	}
	switch f.Status {
	case "all":
		f.Status = store.StatusAll
	case store.StatusAll, store.StatusContacted, store.StatusNew:
	default:
		return f, errors.New("status harus all, contacted, atau new")
	}
	if !utf8.ValidString(f.Search) || strings.ContainsRune(f.Search, 0) || utf8.RuneCountInString(f.Search) > 200 {
		return f, errors.New("kata pencarian tidak valid")
	}
	return f, nil
}

func registerLeads(mux *http.ServeMux, db *store.Store) {
	fail := func(w http.ResponseWriter, err error) {
		log.Printf("database: %v", err)
		writeError(w, http.StatusInternalServerError, "gagal mengakses database")
	}

	mux.HandleFunc("GET /api/leads", func(w http.ResponseWriter, r *http.Request) {
		filter, err := leadFilter(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		page := 1
		if raw := r.URL.Query().Get("page"); raw != "" {
			if page, err = strconv.Atoi(raw); err != nil || page < 1 || page > 1_000_000 {
				writeError(w, http.StatusBadRequest, "halaman tidak valid")
				return
			}
		}
		all, contacted, err := db.Counts(filter.Search)
		if err != nil {
			fail(w, err)
			return
		}
		filter.Limit, filter.Offset = leadsPageSize, (page-1)*leadsPageSize
		items, err := db.List(filter)
		if err != nil {
			fail(w, err)
			return
		}
		total := all
		switch filter.Status {
		case store.StatusContacted:
			total = contacted
		case store.StatusNew:
			total = all - contacted
		}
		writeJSON(w, http.StatusOK, struct {
			Items    []scraper.Place `json:"items"`
			Total    int             `json:"total"`
			Page     int             `json:"page"`
			PageSize int             `json:"pageSize"`
			Counts   map[string]int  `json:"counts"`
		}{items, total, page, leadsPageSize, map[string]int{
			"all": all, "contacted": contacted, "new": all - contacted,
		}})
	})

	mux.HandleFunc("PATCH /api/leads/{id}", func(w http.ResponseWriter, r *http.Request) {
		if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, "Content-Type harus application/json")
			return
		}
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil {
			writeError(w, http.StatusNotFound, store.ErrNotFound.Error())
			return
		}
		var req struct {
			Contacted *bool `json:"contacted"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&req); err != nil || req.Contacted == nil {
			writeError(w, http.StatusBadRequest, `body harus {"contacted": true atau false}`)
			return
		}
		lead, err := db.SetContacted(id, *req.Contacted)
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			fail(w, err)
		default:
			writeJSON(w, http.StatusOK, lead)
		}
	})

	// Export sesuai saringan yang sedang dipakai.
	mux.HandleFunc("GET /api/leads/export", func(w http.ResponseWriter, r *http.Request) {
		filter, err := leadFilter(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		items, err := db.List(filter)
		if err != nil {
			fail(w, err)
			return
		}
		sendExport(w, r, "leads-"+time.Now().Format("20060102-150405"), items)
	})
}
