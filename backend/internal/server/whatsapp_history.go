package server

import (
	"encoding/json"
	"io"
	"log"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"gmapscraper/internal/store"
)

var whatsappDirectChat = regexp.MustCompile(`^[0-9]{1,30}@(c\.us|s\.whatsapp\.net|lid)$`)

func registerWhatsAppHistory(mux *http.ServeMux, db *store.Store) {
	fail := func(w http.ResponseWriter) {
		log.Print("gagal memproses permintaan riwayat WhatsApp")
		writeError(w, http.StatusInternalServerError, "Gagal mengakses riwayat WhatsApp.")
	}
	mux.HandleFunc("GET /api/whatsapp-history/settings", func(w http.ResponseWriter, r *http.Request) {
		settings, err := db.WhatsAppHistorySettings(r.Context())
		if err != nil {
			fail(w)
			return
		}
		writeJSON(w, http.StatusOK, settings)
	})
	mux.HandleFunc("PATCH /api/whatsapp-history/settings", func(w http.ResponseWriter, r *http.Request) {
		var settings store.WhatsAppHistorySettings
		if !decodeWhatsAppHistory(w, r, &settings, 1024) {
			return
		}
		switch settings.RetentionDays {
		case 7, 14, 30, 45, 60:
		default:
			writeError(w, http.StatusBadRequest, "Pilih retensi 7, 14, 30, 45, atau 60 hari.")
			return
		}
		deleted, err := db.SetWhatsAppHistorySettings(r.Context(), settings)
		if err != nil {
			fail(w)
			return
		}
		writeJSON(w, http.StatusOK, map[string]int64{"deleted": deleted})
	})
	mux.HandleFunc("POST /api/whatsapp-history/messages", func(w http.ResponseWriter, r *http.Request) {
		var batch struct {
			Chat     string                  `json:"chat"`
			Messages []store.WhatsAppMessage `json:"messages"`
		}
		if !decodeWhatsAppHistory(w, r, &batch, 4<<20) {
			return
		}
		if !whatsappDirectChat.MatchString(batch.Chat) || len(batch.Messages) < 1 || len(batch.Messages) > 50 {
			writeError(w, http.StatusBadRequest, "Batch WhatsApp tidak valid.")
			return
		}
		now := time.Now()
		for _, message := range batch.Messages {
			if len(message.ID) < 1 || len(message.ID) > 200 || len(message.Body) > 65536 ||
				strings.ContainsRune(message.Body, 0) || strings.ContainsRune(message.ID, 0) ||
				message.SentAt.IsZero() || message.SentAt.After(now.Add(5*time.Minute)) ||
				(message.Kind != "text" && message.Kind != "media" && message.Kind != "other") {
				writeError(w, http.StatusBadRequest, "Bubble WhatsApp tidak valid.")
				return
			}
		}
		batch.Chat = strings.ReplaceAll(batch.Chat, "@s.whatsapp.net", "@c.us")
		if err := db.SaveWhatsAppHistory(r.Context(), batch.Chat, batch.Messages); err != nil {
			fail(w)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"saved": true})
	})
	mux.HandleFunc("GET /api/whatsapp-history/stats", func(w http.ResponseWriter, r *http.Request) {
		stats, err := db.WhatsAppReplyStats(r.Context())
		if err != nil {
			fail(w)
			return
		}
		writeJSON(w, http.StatusOK, stats)
	})
}

func decodeWhatsAppHistory(w http.ResponseWriter, r *http.Request, value any, limit int64) bool {
	if ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); ct != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "Content-Type harus application/json")
		return false
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if decoder.Decode(value) != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "Data WhatsApp tidak valid.")
		return false
	}
	return true
}
