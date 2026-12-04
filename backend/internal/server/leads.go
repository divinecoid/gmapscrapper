package server

import (
	"cmp"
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

const (
	leadsPageSize = 50
	maxNameLength = 200 // karakter
)

// leadFilter membaca ?status=, ?phone=, ?leadType=, dan ?q=.
func leadFilter(r *http.Request) (store.Filter, error) {
	query := r.URL.Query()
	f := store.Filter{
		Status:   query.Get("status"),
		Phone:    query.Get("phone"),
		Search:   strings.TrimSpace(query.Get("q")),
		LeadType: query.Get("leadType"),
	}
	switch f.Phone {
	case "all":
		f.Phone = store.PhoneAll
	case store.PhoneAll, store.PhoneMobile, store.PhoneLandline, store.PhoneOther, store.PhoneNone:
	default:
		return f, errors.New("phone harus all, mobile, landline, other, atau none")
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
	if f.LeadType != "" && !store.ValidLeadType(f.LeadType) {
		return f, errors.New("tipe lead tidak valid")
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
		counts, err := db.Counts(filter)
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
		total := counts.Status[cmp.Or(filter.Status, "all")]
		writeJSON(w, http.StatusOK, struct {
			Items       []scraper.Place `json:"items"`
			Total       int             `json:"total"`
			Page        int             `json:"page"`
			PageSize    int             `json:"pageSize"`
			Counts      map[string]int  `json:"counts"`
			PhoneCounts map[string]int  `json:"phoneCounts"`
		}{items, total, page, leadsPageSize, counts.Status, counts.Phone})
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
			Contacted      *bool   `json:"contacted"`
			GetcontactName *string `json:"getcontactName"`
			LeadType       *string `json:"leadType"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "JSON tidak valid")
			return
		}
		var lead scraper.Place
		// Satu permintaan mengubah tepat satu hal.
		switch {
		case req.Contacted != nil && req.GetcontactName == nil && req.LeadType == nil:
			lead, err = db.SetContacted(id, *req.Contacted)
		case req.Contacted == nil && req.GetcontactName != nil && req.LeadType == nil:
			name := strings.TrimSpace(*req.GetcontactName)
			if strings.ContainsRune(name, 0) || utf8.RuneCountInString(name) > maxNameLength {
				writeError(w, http.StatusBadRequest, "nama Getcontact tidak valid (maks. 200 karakter)")
				return
			}
			lead, err = db.SetGetcontactName(id, name)
		case req.Contacted == nil && req.GetcontactName == nil && req.LeadType != nil:
			lead, err = db.SetLeadType(id, *req.LeadType)
		default:
			writeError(w, http.StatusBadRequest, "Pilih satu dari contacted, getcontactName, atau leadType.")
			return
		}
		switch {
		case errors.Is(err, store.ErrInvalid):
			writeError(w, http.StatusBadRequest, "Tipe lead harus PENDING, COLD, WARM, HOT, CLOSE WON, CLOSE LOST, INVALID, atau DO NOT CONTACT.")
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			fail(w, err)
		default:
			writeJSON(w, http.StatusOK, lead)
		}
	})

	mux.HandleFunc("POST /api/leads/{id}/complete-whatsapp-intro", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeError(w, http.StatusNotFound, store.ErrNotFound.Error())
			return
		}
		lead, err := db.CompleteWhatsAppIntro(id)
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
