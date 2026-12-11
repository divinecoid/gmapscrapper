package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"gmapscraper/internal/scraper"
)

func TestWhatsAppContactCountry(t *testing.T) {
	b, manager := dashboard(t, testPassword)
	if b.login("admin", testPassword) != http.StatusOK {
		t.Fatal("login gagal")
	}
	for i, contact := range []struct {
		phone, address string
	}{
		{"0812-1234-5678", ""},
		{"+65 8123 4567", ""},
		{"9123 4567", "Singapore 238801"},
		{"0065 6123 4567", ""},
		{"+65 3123 4567", ""},
		{"+65 1800 123 4567", ""},
		{"+60 12 345 6789", ""},
		{"9123 1111", ""},
		{"03 8765 4321", "Kuala Lumpur, Malaysia"},
	} {
		p, inserted, err := manager.store.Insert(scraper.Place{
			Name: fmt.Sprintf("Kontak %d", i), Phone: contact.phone, Address: contact.address,
			MapsURL: fmt.Sprintf("https://x/!1s0x1:0x%x", i+100),
		})
		if err != nil || !inserted {
			t.Fatalf("insert %q: %v", contact.phone, err)
		}
		if i == 1 {
			if _, err := manager.store.SetLeadType(p.ID, "HOT"); err != nil {
				t.Fatal(err)
			}
			if _, err := manager.store.SetContacted(p.ID, true); err != nil {
				t.Fatal(err)
			}
			res := b.do(http.MethodGet, fmt.Sprintf("/api/leads/%d/whatsapp", p.ID), "")
			if res.Code != http.StatusSeeOther || res.Header().Get("Location") != "https://wa.me/6581234567" {
				t.Fatalf("tautan WhatsApp Singapura: %d %s", res.Code, res.Header().Get("Location"))
			}
		}
	}
	for _, tc := range []struct {
		filter string
		want   []string
	}{
		{"country=65&phone=mobile", []string{"6581234567", "6591234567"}},
		{"country=65&phone=mobile&status=new", []string{"6591234567"}},
		{"country=65&phone=mobile&status=contacted&leadType=HOT", []string{"6581234567"}},
		{"country=65&phone=landline", []string{"6561234567"}},
		{"country=65&phone=voip", []string{"6531234567"}},
		{"country=65&phone=other", []string{"6518001234567"}},
		{"country=60&phone=mobile", []string{"60123456789"}},
		{"country=60&phone=landline", []string{"60387654321"}},
		{"country=62", []string{"6281212345678"}},
		{"phone=mobile", []string{"6281212345678"}},
		{"country=all&phone=mobile", []string{"60123456789", "6281212345678", "6581234567", "6591234567"}},
	} {
		res := b.do(http.MethodGet, "/api/leads/contacts?"+tc.filter, "")
		var result struct {
			Items []scraper.Place
			Total int
		}
		if err := json.Unmarshal(res.Body.Bytes(), &result); res.Code != http.StatusOK || err != nil {
			t.Fatalf("%s: %d %s %v", tc.filter, res.Code, res.Body, err)
		}
		got := make([]string, 0, len(result.Items))
		for _, contact := range result.Items {
			got = append(got, contact.Phone)
			if contact.PhoneCountry == "" {
				t.Errorf("WA Companion %s: nomor %q belum berlabel", tc.filter, contact.Phone)
			}
		}
		slices.Sort(got)
		if result.Total != len(tc.want) || !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v (total %d), want %v", tc.filter, got, result.Total, tc.want)
		}
	}
	if res := b.do(http.MethodGet, "/api/leads/contacts?country=SG", ""); res.Code != http.StatusBadRequest {
		t.Fatalf("kode negara tidak valid: %d", res.Code)
	}
	for _, tc := range []struct {
		filter, phoneType string
		want              int
	}{
		{"country=65&phone=mobile&status=new", "mobile", 1},
		{"country=65&phone=landline", "landline", 1},
		{"country=65&phone=voip", "voip", 1},
		{"country=all&phone=none", "none", 1},
	} {
		res := b.do(http.MethodGet, "/api/leads?"+tc.filter, "")
		var result struct {
			Items       []scraper.Place
			Total       int
			PhoneCounts map[string]int
		}
		if err := json.Unmarshal(res.Body.Bytes(), &result); res.Code != http.StatusOK || err != nil {
			t.Fatalf("dashboard %s: %d %s %v", tc.filter, res.Code, res.Body, err)
		}
		if result.Total != tc.want || len(result.Items) != tc.want || result.PhoneCounts[tc.phoneType] != tc.want {
			t.Fatalf("dashboard %s: total=%d items=%d counts=%v", tc.filter, result.Total, len(result.Items), result.PhoneCounts)
		}
		for _, item := range result.Items {
			if item.PhoneType != tc.phoneType || (item.Phone != "" && !strings.HasPrefix(item.Phone, "••••")) {
				t.Fatalf("dashboard %s: jenis atau format nomor tidak sesuai: %s %q", tc.filter, item.PhoneType, item.Phone)
			}
			if strings.HasPrefix(tc.filter, "country=65&") && item.PhoneCountry != "Singapura" {
				t.Fatalf("dashboard %s: negara nomor tersamarkan = %q", tc.filter, item.PhoneCountry)
			}
		}
	}
	res := b.do(http.MethodGet, "/api/leads/export?format=csv&country=65&phone=voip", "")
	csv := res.Body.String()
	if res.Code != http.StatusOK || !strings.Contains(csv, "Kontak 4") || strings.Contains(csv, "Kontak 3") ||
		strings.Contains(csv, "+65 3123 4567") || strings.Contains(csv, "6531234567") {
		t.Fatalf("ekspor VoIP Singapura: %d %s", res.Code, csv)
	}
}
