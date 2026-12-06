package server

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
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
		Origin:   query.Get("origin"),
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
	if f.Origin != "" && !store.ValidLeadOrigin(f.Origin) {
		return f, errors.New("asal lead tidak valid")
	}
	return f, nil
}

func registerLeads(mux *http.ServeMux, db *store.Store) {
	fail := func(w http.ResponseWriter, err error) {
		log.Printf("database: %v", err)
		writeError(w, http.StatusInternalServerError, "gagal mengakses database")
	}

	mux.HandleFunc("GET /api/leads/{id}/conversation", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeError(w, http.StatusNotFound, store.ErrNotFound.Error())
			return
		}
		before := r.URL.Query().Get("before")
		if len(before) > 240 || strings.ContainsRune(before, 0) {
			writeError(w, http.StatusBadRequest, "Penanda pesan tidak valid.")
			return
		}
		conversation, err := db.LeadConversation(r.Context(), id, before)
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			fail(w, err)
		default:
			writeJSON(w, http.StatusOK, conversation)
		}
	})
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

	mux.HandleFunc("POST /api/leads", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Name, Address, Phone, Website, MapsURL, Origin string }
		if !decodeJSONBody(w, r, &req, 16384) {
			return
		}
		p := scraper.Place{Name: strings.TrimSpace(req.Name), Address: strings.TrimSpace(req.Address), Phone: strings.TrimSpace(req.Phone),
			Website: strings.TrimSpace(req.Website), MapsURL: strings.TrimSpace(req.MapsURL), Origin: req.Origin}
		validText := func(text string, limit int) bool {
			return !strings.ContainsRune(text, 0) && utf8.RuneCountInString(text) <= limit
		}
		validURL := func(text string) bool {
			if text == "" {
				return true
			}
			u, err := url.Parse(text)
			return err == nil && u.Hostname() != "" && u.User == nil && (u.Scheme == "http" || u.Scheme == "https") && validText(text, 2048)
		}
		if p.Name == "" || !validText(p.Name, 200) || !validText(p.Address, 500) || !validText(p.Phone, 64) ||
			!validURL(p.Website) || !validURL(p.MapsURL) || !store.ValidLeadOrigin(p.Origin) {
			writeError(w, http.StatusBadRequest, "Periksa nama bisnis, asal lead, dan format tautan.")
			return
		}
		lead, inserted, err := db.CreateLead(p)
		switch {
		case err != nil:
			fail(w, err)
		case !inserted:
			writeError(w, http.StatusConflict, "Lead dengan identitas ini sudah ada.")
		default:
			writeJSON(w, http.StatusCreated, lead)
		}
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
			Origin         *string `json:"origin"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<12)).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "JSON tidak valid")
			return
		}
		var lead scraper.Place
		// Satu permintaan mengubah tepat satu hal.
		if req.Origin != nil {
			if req.Contacted != nil || req.GetcontactName != nil || req.LeadType != nil || !store.ValidLeadOrigin(*req.Origin) {
				writeError(w, http.StatusBadRequest, "Pilih satu asal lead yang valid.")
				return
			}
			lead, err := db.SetLeadOrigin(r.Context(), id, *req.Origin)
			switch {
			case errors.Is(err, store.ErrNotFound):
				writeError(w, http.StatusNotFound, err.Error())
			case err != nil:
				fail(w, err)
			default:
				writeJSON(w, http.StatusOK, lead)
			}
			return
		}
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
