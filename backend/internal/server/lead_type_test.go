package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"gmapscraper/internal/scraper"
)

func TestLeadType(t *testing.T) {
	b, _ := dashboard(t, testPassword)
	const path = "/api/leads/1"
	if got := b.do(http.MethodPatch, path, `{"leadType":"HOT"}`).Code; got != http.StatusUnauthorized {
		t.Fatalf("ubah tipe tanpa login: %d", got)
	}
	if got := b.login("admin", testPassword); got != http.StatusOK {
		t.Fatalf("login: %d", got)
	}
	current := func() scraper.Place {
		t.Helper()
		response := b.do(http.MethodGet, "/api/leads", "")
		var listing struct{ Items []scraper.Place }
		if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil || response.Code != http.StatusOK || len(listing.Items) != 1 {
			t.Fatalf("daftar lead: %d %s %v", response.Code, response.Body, err)
		}
		return listing.Items[0]
	}
	if lead := current(); lead.LeadType != "PENDING" || lead.ContactedAt != nil {
		t.Fatalf("lead baru: %+v", lead)
	}
	for _, leadType := range []string{"COLD", "WARM", "HOT", "CLOSE WON", "CLOSE LOST", "INVALID", "PENDING"} {
		body, _ := json.Marshal(map[string]string{"leadType": leadType})
		res := b.do(http.MethodPatch, path, string(body))
		var updated scraper.Place
		if err := json.Unmarshal(res.Body.Bytes(), &updated); err != nil || res.Code != http.StatusOK || updated.LeadType != leadType || updated.ContactedAt != nil {
			t.Fatalf("ubah tipe ke %s: %d %s %v", leadType, res.Code, res.Body, err)
		}
		if lead := current(); lead.LeadType != leadType {
			t.Fatalf("tipe lead di daftar: %q, ingin %q", lead.LeadType, leadType)
		}
	}
	changes := []string{`{"leadType":"HOT"}`, `{"contacted":true}`, `{"getcontactName":"Nama baru"}`}
	for _, change := range changes {
		if res := b.do(http.MethodPatch, path, change); res.Code != http.StatusOK {
			t.Fatalf("simpan %s: %d %s", change, res.Code, res.Body)
		}
	}
	for _, invalid := range []string{`{"leadType":"UNKNOWN"}`, `{"leadType":"COLD","contacted":false}`} {
		if res := b.do(http.MethodPatch, path, invalid); res.Code != http.StatusBadRequest {
			t.Fatalf("terima %s: %d %s", invalid, res.Code, res.Body)
		}
	}
	if lead := current(); lead.LeadType != "HOT" || lead.ContactedAt == nil || lead.GetcontactName != "Nama baru" {
		t.Fatalf("tipe, status kontak, dan Getcontact saling memengaruhi: %+v", lead)
	}
}
