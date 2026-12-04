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
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"

	"gmapscraper/internal/store"
)

func registerWhatsAppTemplates(mux *http.ServeMux, db *store.Store) {
	fail := func(w http.ResponseWriter, err error) {
		log.Printf("template WhatsApp: %v", err)
		writeError(w, http.StatusInternalServerError, "Gagal mengakses template WhatsApp.")
	}
	mux.HandleFunc("GET /api/whatsapp-templates", func(w http.ResponseWriter, _ *http.Request) {
		items, err := db.WhatsAppTemplates()
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, http.StatusOK, items)
	})
	mux.HandleFunc("PATCH /api/whatsapp-templates/default", func(w http.ResponseWriter, r *http.Request) {
		if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, "Content-Type harus application/json")
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		var req struct {
			TemplateID json.RawMessage `json:"templateId"`
		}
		var id *int64
		if err := decoder.Decode(&req); err != nil || decoder.Decode(new(any)) != io.EOF ||
			json.Unmarshal(req.TemplateID, &id) != nil || (id != nil && *id < 1) {
			writeError(w, http.StatusBadRequest, "Pilih template yang valid atau kosongkan pilihan.")
			return
		}
		err := db.SetDefaultWhatsAppTemplate(id)
		var invalid *pgconn.PgError
		switch {
		case errors.As(err, &invalid) && invalid.Code == "23503":
			writeError(w, http.StatusNotFound, "Template tidak ditemukan.")
		case err != nil:
			fail(w, err)
		default:
			writeJSON(w, http.StatusOK, map[string]*int64{"defaultTemplateId": id})
		}
	})

	save := func(w http.ResponseWriter, r *http.Request) {
		var t store.WhatsAppTemplate
		if r.Method == http.MethodPatch {
			id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
			if err != nil || id < 1 {
				writeError(w, http.StatusNotFound, "Template tidak ditemukan.")
				return
			}
			t.ID = id
		}

		if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
			writeError(w, http.StatusUnsupportedMediaType, "Content-Type harus application/json")
			return
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24<<10))
		var req struct {
			Name   string
			Intros []string
		}
		if err := decoder.Decode(&req); err != nil || decoder.Decode(new(any)) != io.EOF || len(req.Intros) != len(t.Intros) {
			writeError(w, http.StatusBadRequest, "Isi nama dan tiga pesan intro.")
			return
		}
		t.Name = strings.TrimSpace(req.Name)
		if t.Name == "" || utf8.RuneCountInString(t.Name) > 120 || strings.ContainsRune(t.Name, 0) {
			writeError(w, http.StatusBadRequest, "Nama template wajib diisi dan maksimal 120 karakter.")
			return
		}
		normalize := strings.NewReplacer("\r\n", "\n", "\r", "\n", "\u00a0", " ")
		for i, intro := range req.Intros {
			t.Intros[i] = strings.TrimSpace(normalize.Replace(intro))
			if t.Intros[i] == "" || utf8.RuneCountInString(t.Intros[i]) > 1024 || strings.ContainsRune(t.Intros[i], 0) {
				writeError(w, http.StatusBadRequest, "Setiap intro wajib diisi dan maksimal 1024 karakter.")
				return
			}
		}

		saved, err := db.SaveWhatsAppTemplate(t)
		var duplicate *pgconn.PgError
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "Template tidak ditemukan.")
		case errors.As(err, &duplicate) && duplicate.Code == "23505":
			writeError(w, http.StatusConflict, "Nama template sudah dipakai.")
		case err != nil:
			fail(w, err)
		case r.Method == http.MethodPost:
			writeJSON(w, http.StatusCreated, saved)
		default:
			writeJSON(w, http.StatusOK, saved)
		}
	}
	mux.HandleFunc("POST /api/whatsapp-templates", save)
	mux.HandleFunc("PATCH /api/whatsapp-templates/{id}", save)
	mux.HandleFunc("DELETE /api/whatsapp-templates/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeError(w, http.StatusNotFound, "Template tidak ditemukan.")
			return
		}
		err = db.DeleteWhatsAppTemplate(id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "Template tidak ditemukan.")
		case err != nil:
			fail(w, err)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	})

	mux.HandleFunc("GET /api/leads/{id}/whatsapp-drafts", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err != nil || id < 1 {
			writeError(w, http.StatusNotFound, "Lead tidak ditemukan.")
			return
		}
		drafts, err := db.WhatsAppDrafts(id)
		switch {
		case errors.Is(err, store.ErrNotFound):
			writeError(w, http.StatusNotFound, "Lead atau template tidak ditemukan.")
		case err != nil:
			fail(w, err)
		default:
			writeJSON(w, http.StatusOK, map[string][3]string{"drafts": drafts})
		}
	})
}
