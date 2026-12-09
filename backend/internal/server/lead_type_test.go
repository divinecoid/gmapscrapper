package server

import (
	"encoding/json"
	"fmt"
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
	for _, leadType := range []string{"COLD", "WARM", "HOT", "CLOSE WON", "CLOSE LOST", "INVALID", "DO NOT CONTACT", "PENDING"} {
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

func TestInvalidContactCard(t *testing.T) {
	b, _ := dashboard(t, testPassword)
	if b.login("admin", testPassword) != http.StatusOK {
		t.Fatal("login gagal")
	}
	for range 2 {
		res := b.do(http.MethodPatch, "/api/leads/1", `{"leadType":"INVALID","contacted":true}`)
		var lead scraper.Place
		if err := json.Unmarshal(res.Body.Bytes(), &lead); err != nil || res.Code != http.StatusOK ||
			lead.LeadType != "INVALID" || lead.ContactedAt == nil {
			t.Fatalf("tandai invalid dan dihubungi: %d %s", res.Code, res.Body)
		}
	}
}

func TestCompleteWhatsAppIntro(t *testing.T) {
	b, _ := dashboard(t, testPassword)
	const path = "/api/leads/1/complete-whatsapp-intro"
	if got := b.do(http.MethodPost, path, "").Code; got != http.StatusUnauthorized {
		t.Fatalf("selesaikan intro tanpa login: %d", got)
	}
	if got := b.login("admin", testPassword); got != http.StatusOK {
		t.Fatalf("login: %d", got)
	}
	if res := b.do(http.MethodPatch, "/api/leads/1", `{"leadType":"HOT"}`); res.Code != http.StatusOK {
		t.Fatalf("ubah tipe: %d %s", res.Code, res.Body)
	}
	if res := b.do(http.MethodPatch, "/api/leads/1", `{"getcontactName":"Nama uji"}`); res.Code != http.StatusOK {
		t.Fatalf("ubah Getcontact: %d %s", res.Code, res.Body)
	}
	complete := func() scraper.Place {
		t.Helper()
		res := b.do(http.MethodPost, path, "")
		var lead scraper.Place
		if err := json.Unmarshal(res.Body.Bytes(), &lead); err != nil || res.Code != http.StatusOK ||
			lead.LeadType != "COLD" || lead.ContactedAt == nil || lead.GetcontactName != "Nama uji" {
			t.Fatalf("selesaikan intro: %d %s %v", res.Code, res.Body, err)
		}
		return lead
	}
	first, retry := complete(), complete()
	if !first.ContactedAt.Equal(*retry.ContactedAt) {
		t.Fatalf("waktu kontak pertama berubah: %v → %v", first.ContactedAt, retry.ContactedAt)
	}
	res := b.do(http.MethodGet, "/api/leads?status=contacted&leadType=COLD", "")
	var listing struct{ Items []scraper.Place }
	if err := json.Unmarshal(res.Body.Bytes(), &listing); err != nil || res.Code != http.StatusOK ||
		len(listing.Items) != 1 || listing.Items[0].ID != first.ID {
		t.Fatalf("lead belum masuk filter COLD dan sudah dihubungi: %d %s %v", res.Code, res.Body, err)
	}
	if res := b.do(http.MethodPost, "/api/leads/999/complete-whatsapp-intro", ""); res.Code != http.StatusNotFound {
		t.Fatalf("selesaikan intro lead yang hilang: %d %s", res.Code, res.Body)
	}
}

func TestLeadTypeFilter(t *testing.T) {
	b, manager := dashboard(t, testPassword)
	if got := b.login("admin", testPassword); got != http.StatusOK {
		t.Fatalf("login: %d", got)
	}
	add := func(index int, leadType string, contacted bool) {
		t.Helper()
		lead, inserted, err := manager.store.Insert(scraper.Place{
			Name:    fmt.Sprintf("Uji filter %d", index),
			Phone:   fmt.Sprintf("081235%06d", index),
			MapsURL: fmt.Sprintf("https://x/!1s0x1:0x%x", index+10),
		})
		if err != nil || !inserted {
			t.Fatalf("masukkan lead %d: %v", index, err)
		}
		if _, err := manager.store.SetLeadType(lead.ID, leadType); err != nil {
			t.Fatal(err)
		}
		if contacted {
			if _, err := manager.store.SetContacted(lead.ID, true); err != nil {
				t.Fatal(err)
			}
		}
	}
	for index := range 51 {
		add(index, "HOT", false)
	}
	add(51, "HOT", true)
	add(52, "WARM", false)
	add(53, "INVALID", false)
	add(54, "CLOSE WON", true)
	add(55, "DO NOT CONTACT", false)

	for _, test := range []struct {
		query, leadType string
		contacted       bool
		total, rows     int
	}{
		{"status=new&leadType=HOT&page=1", "HOT", false, 51, 50},
		{"status=new&leadType=HOT&page=2", "HOT", false, 51, 1},
		{"status=contacted&leadType=HOT", "HOT", true, 1, 1},
		{"status=new&leadType=WARM", "WARM", false, 1, 1},
		{"status=new&leadType=INVALID&q=Uji+filter+53", "INVALID", false, 1, 1},
		{"status=contacted&leadType=INVALID", "INVALID", true, 0, 0},
		{"status=contacted&leadType=CLOSE+WON", "CLOSE WON", true, 1, 1},
		{"status=new&leadType=DO+NOT+CONTACT", "DO NOT CONTACT", false, 1, 1},
	} {
		t.Run(test.query, func(t *testing.T) {
			res := b.do(http.MethodGet, "/api/leads?phone=mobile&"+test.query, "")
			var result struct {
				Total int
				Items []scraper.Place
			}
			if err := json.Unmarshal(res.Body.Bytes(), &result); err != nil || res.Code != http.StatusOK {
				t.Fatalf("daftar lead: %d %s %v", res.Code, res.Body, err)
			}
			if result.Total != test.total || len(result.Items) != test.rows {
				t.Fatalf("jumlah lead: total=%d baris=%d", result.Total, len(result.Items))
			}
			for _, lead := range result.Items {
				if lead.LeadType != test.leadType || (lead.ContactedAt != nil) != test.contacted {
					t.Fatalf("hasil tidak sesuai filter: %+v", lead)
				}
			}
		})
	}
	if res := b.do(http.MethodGet, "/api/leads?leadType=UNKNOWN", ""); res.Code != http.StatusBadRequest {
		t.Fatalf("filter tidak dikenal: %d %s", res.Code, res.Body)
	}
}
