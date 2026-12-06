package store_test

import (
	"context"
	"testing"
	"time"

	"gmapscraper/internal/store"
	"gmapscraper/internal/store/storetest"
)

func TestWhatsAppHistoryBackfillDeduplicationAndRetention(t *testing.T) {
	db := storetest.Open(t)
	ctx := context.Background()
	chat := "628123456789@c.us"
	base := time.Now().UTC().Truncate(time.Minute).Add(-time.Hour)
	message := func(id string, outgoing bool, sentAt time.Time) store.WhatsAppMessage {
		return store.WhatsAppMessage{ID: id, Outgoing: outgoing, SentAt: sentAt, Body: id, Kind: "text"}
	}
	save := func(batch ...store.WhatsAppMessage) {
		t.Helper()
		if err := db.SaveWhatsAppHistory(ctx, chat, batch); err != nil {
			t.Fatal(err)
		}
	}
	first := message("original", true, base)
	client := message("client-reply", false, base)
	consultant := message("consultant-reply", true, base.Add(time.Minute))
	expiring := message("old", false, base.Add(-10*24*time.Hour))

	save(client, consultant)
	save(expiring, first, client, consultant)
	save(first, client, consultant)
	deleted, err := db.SetWhatsAppHistorySettings(ctx, store.WhatsAppHistorySettings{RetentionDays: 7})
	if err != nil || deleted != 1 {
		t.Fatalf("prune = %d, %v, want 1", deleted, err)
	}
	save(expiring, first, client, consultant)
	stats, err := db.WhatsAppReplyStats(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if stats.ClientReplies != 1 || stats.ConsultantReplies != 1 ||
		stats.ClientSeconds == nil || *stats.ClientSeconds != 0 ||
		stats.ConsultantSeconds == nil || *stats.ConsultantSeconds != 60 {
		t.Fatalf("unexpected reply stats: %+v", stats)
	}
	deleted, err = db.SetWhatsAppHistorySettings(ctx, store.WhatsAppHistorySettings{RetentionDays: 7})
	if err != nil || deleted != 0 {
		t.Fatalf("prune after replay = %d, %v, want 0", deleted, err)
	}
}
