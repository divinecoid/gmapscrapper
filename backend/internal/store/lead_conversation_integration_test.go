package store_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store"
	"gmapscraper/internal/store/storetest"
)

func TestLeadConversationPagination(t *testing.T) {
	db := storetest.Open(t)
	ctx := context.Background()
	lead, _, err := db.CreateLead(scraper.Place{Name: "Test", Phone: "081234567890", Origin: "Relasi"})
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Minute)
	messages := make([]store.WhatsAppMessage, 51)
	for i := range messages {
		messages[i] = store.WhatsAppMessage{ID: fmt.Sprint(i), SentAt: at, Body: "test", Kind: "text", Outgoing: i%2 == 1}
	}
	if err := db.SaveWhatsAppHistory(ctx, "6281234567890@c.us", messages); err != nil {
		t.Fatal(err)
	}
	if err := db.SaveWhatsAppHistory(ctx, "6281111111111@c.us", messages[:1]); err != nil {
		t.Fatal(err)
	}
	newest, err := db.LeadConversation(ctx, lead.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(newest.Messages) != 50 || newest.Messages[0].ID != "1" || newest.Messages[49].ID != "50" || newest.NextBefore != "1" {
		t.Fatalf("unexpected first page: len=%d cursor=%q", len(newest.Messages), newest.NextBefore)
	}
	older, err := db.LeadConversation(ctx, lead.ID, newest.NextBefore)
	if err != nil || len(older.Messages) != 1 || older.Messages[0].ID != "0" || older.NextBefore != "" {
		t.Fatalf("unexpected second page: %+v (%v)", older, err)
	}
}
