package server

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store"
)

func TestWhatsAppTemplates(t *testing.T) {
	b, manager := dashboard(t, testPassword)
	const base = "/api/whatsapp-templates"
	if res := b.do("GET", base, ""); res.Code != http.StatusUnauthorized {
		t.Fatalf("template tanpa login: %d", res.Code)
	}
	if res := b.do("GET", "/api/leads/1/whatsapp-drafts", ""); res.Code != http.StatusUnauthorized {
		t.Fatalf("draf tanpa login: %d", res.Code)
	}
	if b.login("admin", testPassword) != http.StatusOK {
		t.Fatal("login dashboard gagal")
	}

	list := func() []store.WhatsAppTemplate {
		t.Helper()
		res := b.do("GET", base, "")
		var data struct{ Templates []store.WhatsAppTemplate }
		if err := json.Unmarshal(res.Body.Bytes(), &data); err != nil || res.Code != http.StatusOK {
			t.Fatalf("daftar template: %d %s %v", res.Code, res.Body, err)
		}
		return data.Templates
	}
	drafts := func(id int64) [3]string {
		t.Helper()
		res := b.do("GET", "/api/leads/"+strconv.FormatInt(id, 10)+"/whatsapp-drafts", "")
		var data struct{ Drafts [3]string }
		if err := json.Unmarshal(res.Body.Bytes(), &data); err != nil || res.Code != http.StatusOK {
			t.Fatalf("ambil draf: %d %s %v", res.Code, res.Body, err)
		}
		return data.Drafts
	}

	templates := list()
	if len(templates) != 4 {
		t.Fatalf("jumlah template awal: %d", len(templates))
	}
	second, _, err := manager.store.Insert(scraper.Place{Name: "PT Contoh & Rekan", MapsURL: "https://x/!1s0x2:0x2"})
	if err != nil {
		t.Fatal(err)
	}
	firstDrafts, secondDrafts := drafts(1), drafts(second.ID)
	if firstDrafts[0] == secondDrafts[0] || !strings.Contains(secondDrafts[2], second.Name) {
		t.Fatalf("pemilihan atau personalisasi: %q %q", firstDrafts, secondDrafts)
	}
	payload := `{"name":"Proses Purchasing","intros":["Halo <COMPANY>","Boleh tanya soal proses procurement?","Apakah <COMPANY> memakai sistem pembelian?"]}`
	if res := b.do("POST", base, payload); res.Code != http.StatusCreated {
		t.Fatalf("tambah template: %d %s", res.Code, res.Body)
	}
	if res := b.do("POST", base, payload); res.Code != http.StatusConflict {
		t.Fatalf("nama duplikat: %d %s", res.Code, res.Body)
	}
	path := base + "/" + strconv.FormatInt(templates[0].ID, 10)
	if res := b.do("PATCH", path, `{"name":"Edit","intros":["a","b"]}`); res.Code != http.StatusBadRequest {
		t.Fatalf("simpan template kurang lengkap: %d %s", res.Code, res.Body)
	}
	if res := b.do("PATCH", path, `{"name":"Perkenalan revisi","intros":["Halo <COMPANY>","Pesan kedua","Pesan ketiga"]}`); res.Code != http.StatusOK {
		t.Fatalf("edit template: %d %s", res.Code, res.Body)
	}
	if got := list(); len(got) != 5 || got[0].Name != "Perkenalan revisi" {
		t.Fatalf("template setelah tambah dan edit: %+v", got)
	}
	if got := drafts(1); got != [3]string{"Halo A", "Pesan kedua", "Pesan ketiga"} {
		t.Fatalf("draf belum membaca edit: %q", got)
	}
}
