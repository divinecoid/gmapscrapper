package server

import (
	"cmp"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gmapscraper/internal/phonecountry"
	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store"
)

const (
	leadsPageSize = 50
	maxNameLength = 200 // karakter
)

var callingCode = regexp.MustCompile(`^[1-9][0-9]{0,2}$`)

func leadFilter(r *http.Request, allowPhoneSearch bool) (store.Filter, error) {
	query := r.URL.Query()
	f := store.Filter{
		Status:          query.Get("status"),
		Phone:           query.Get("phone"),
		Search:          strings.TrimSpace(query.Get("q")),
		LeadType:        query.Get("leadType"),
		Origin:          query.Get("origin"),
		HidePhoneSearch: !allowPhoneSearch,
		Name:            strings.TrimSpace(query.Get("name")),
		Address:         strings.TrimSpace(query.Get("address")),
		Getcontact:      strings.TrimSpace(query.Get("getcontact")),
		Website:         strings.TrimSpace(query.Get("website")),
		CreatedDay:      query.Get("created"),
	}
	switch f.Phone {
	case "all":
		f.Phone = store.PhoneAll
	case store.PhoneAll, store.PhoneMobile, store.PhoneLandline, store.PhoneVoIP, store.PhoneOther, store.PhoneNone:
	default:
		return f, errors.New("phone harus all, mobile, landline, voip, other, atau none")
	}
	switch f.Status {
	case "all":
		f.Status = store.StatusAll
	case store.StatusAll, store.StatusContacted, store.StatusNew:
	default:
		return f, errors.New("status harus all, contacted, atau new")
	}
	for _, value := range []string{f.Search, f.Name, f.Address, f.Getcontact, f.Website} {
		if !utf8.ValidString(value) || strings.ContainsRune(value, 0) || utf8.RuneCountInString(value) > 200 {
			return f, errors.New("kata pencarian tidak valid")
		}
	}
	if f.CreatedDay != "" {
		day, err := time.Parse(time.DateOnly, f.CreatedDay)
		if err != nil || day.Year() < 1 || day.Format(time.DateOnly) != f.CreatedDay {
			return f, errors.New("tanggal dibuat tidak valid")
		}
	}
	if f.LeadType != "" && !store.ValidLeadType(f.LeadType) {
		return f, errors.New("tipe lead tidak valid")
	}
	if f.Origin != "" && !store.ValidLeadOrigin(f.Origin) {
		return f, errors.New("asal lead tidak valid")
	}
	if country := query.Get("country"); country != "" {
		if country != "all" && !callingCode.MatchString(country) {
			return f, errors.New("kode negara tidak valid")
		}
		if country != "all" || allowPhoneSearch {
			f.Country = country
		}
	}
	return f, nil
}

func maskPhone(phone string) string {
	const mask = "••••"
	var digits []rune
	for _, ch := range phone {
		if ch >= '0' && ch <= '9' {
			digits = append(digits, ch)
		}
	}
	switch {
	case len(digits) == 0:
		return ""
	case len(digits) <= 4:
		return mask
	default:
		return mask + " " + string(digits[len(digits)-4:])
	}
}

func maskedLead(lead scraper.Place) scraper.Place {
	lead.Phone = maskPhone(lead.Phone)
	return lead
}

func maskLeadPhones(leads []scraper.Place) {
	for i := range leads {
		leads[i] = maskedLead(leads[i])
	}
}

func registerLeads(mux *http.ServeMux, db *store.Store) {
	fail := func(w http.ResponseWriter, err error) {
		log.Printf("database: %v", err)
		writeError(w, http.StatusInternalServerError, "gagal mengakses database")
	}

	// The store cursor contains WhatsApp identifiers. Bind the encrypted cursor to its lead.
	var cursorKey [32]byte
	rand.Read(cursorKey[:])
	block, err := aes.NewCipher(cursorKey[:])
	if err != nil {
		panic(err)
	}
	cursors, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		panic(err)
	}

	mux.HandleFunc("GET /api/leads/{id}/conversation", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeError(w, http.StatusNotFound, store.ErrNotFound.Error())
			return
		}
		before := r.URL.Query().Get("before")
		cursorScope := strconv.AppendInt(nil, id, 10)
		if before != "" {
			if len(before) > 512 {
				writeError(w, http.StatusBadRequest, "Penanda pesan tidak valid.")
				return
			}
			sealed, err := base64.RawURLEncoding.DecodeString(before)
			if err != nil {
				writeError(w, http.StatusBadRequest, "Penanda pesan tidak valid.")
				return
			}
			cursor, err := cursors.Open(nil, nil, sealed, cursorScope)
			if err != nil {
				writeError(w, http.StatusBadRequest, "Penanda pesan tidak valid.")
				return
			}
			before = string(cursor)
		}
		conversation, err := db.LeadConversation(r.Context(), id, before)
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			fail(w, err)
		default:
			conversation.Phone = maskPhone(conversation.Phone)
			for i := range conversation.Messages {
				conversation.Messages[i].ID = ""
			}
			if conversation.NextBefore != "" {
				sealed := cursors.Seal(nil, nil, []byte(conversation.NextBefore), cursorScope)
				conversation.NextBefore = base64.RawURLEncoding.EncodeToString(sealed)
			}
			writeJSON(w, http.StatusOK, conversation)
		}
	})
	list := func(w http.ResponseWriter, r *http.Request, allowFullPhone bool) {
		filter, err := leadFilter(r, allowFullPhone)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		// Extensions without a country filter expect Indonesian mobiles.
		if allowFullPhone && filter.Country == "" && filter.Phone == store.PhoneMobile {
			filter.Country = "62"
		}
		filter.NormalizePhone = allowFullPhone && filter.Country != ""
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
		if !allowFullPhone {
			maskLeadPhones(items)
		}
		total := counts.Status[cmp.Or(filter.Status, "all")]
		writeJSON(w, http.StatusOK, struct {
			Items       []scraper.Place `json:"items"`
			Total       int             `json:"total"`
			Page        int             `json:"page"`
			PageSize    int             `json:"pageSize"`
			Counts      map[string]int  `json:"counts"`
			PhoneCounts map[string]int  `json:"phoneCounts"`
			Country     string          `json:"country,omitempty"`
		}{items, total, page, leadsPageSize, counts.Status, counts.Phone, filter.Country})
	}
	mux.HandleFunc("GET /api/leads", func(w http.ResponseWriter, r *http.Request) { list(w, r, false) })
	mux.HandleFunc("GET /api/leads/contacts", func(w http.ResponseWriter, r *http.Request) { list(w, r, true) })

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
			writeJSON(w, http.StatusCreated, maskedLead(lead))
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
		// Asal lead disimpan terpisah.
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
				writeJSON(w, http.StatusOK, maskedLead(lead))
			}
			return
		}
		switch {
		case req.Contacted != nil && *req.Contacted && req.LeadType != nil && *req.LeadType == "INVALID" && req.GetcontactName == nil:
			lead, err = db.MarkInvalidContacted(id)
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
			writeJSON(w, http.StatusOK, maskedLead(lead))
		}
	})

	mux.HandleFunc("POST /api/leads/{id}/record-contact", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeError(w, http.StatusNotFound, store.ErrNotFound.Error())
			return
		}
		lead, err := db.RecordLeadContact(id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			fail(w, err)
		default:
			writeJSON(w, http.StatusOK, maskedLead(lead))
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
			writeJSON(w, http.StatusOK, maskedLead(lead))
		}
	})

	mux.HandleFunc("GET /api/leads/{id}/whatsapp", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeError(w, http.StatusNotFound, store.ErrNotFound.Error())
			return
		}
		number, err := db.LeadWhatsAppNumber(r.Context(), id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, err.Error())
		case err != nil:
			fail(w, err)
		default:
			w.Header().Set("Vary", "Accept")
			if r.Header.Get("Accept") == "application/json" {
				writeJSON(w, http.StatusOK, map[string]string{"phone": number, "phoneCountry": phonecountry.Label(number)})
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			http.Redirect(w, r, "https://wa.me/"+number, http.StatusSeeOther)
		}
	})

	// Export sesuai saringan yang sedang dipakai.
	mux.HandleFunc("GET /api/leads/export", func(w http.ResponseWriter, r *http.Request) {
		filter, err := leadFilter(r, false)
		if err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		items, err := db.List(filter)
		if err != nil {
			fail(w, err)
			return
		}
		maskLeadPhones(items)
		sendExport(w, r, "leads-"+time.Now().Format("20060102-150405"), items)
	})
}
