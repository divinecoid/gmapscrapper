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

func TestDefaultWhatsAppTemplate(t *testing.T) {
	b, _ := dashboard(t, testPassword)
	const base = "/api/whatsapp-templates"
	const path = base + "/default"
	if res := b.do(http.MethodPatch, path, `{"templateId":1}`); res.Code != http.StatusUnauthorized {
		t.Fatalf("simpan default tanpa login: %d", res.Code)
	}
	if res := b.do(http.MethodDelete, base+"/1", ""); res.Code != http.StatusUnauthorized {
		t.Fatalf("hapus template tanpa login: %d", res.Code)
	}
	if b.login("admin", testPassword) != http.StatusOK {
		t.Fatal("login dashboard gagal")
	}
	list := func() store.WhatsAppTemplateList {
		t.Helper()
		res := b.do(http.MethodGet, base, "")
		var data store.WhatsAppTemplateList
		if err := json.Unmarshal(res.Body.Bytes(), &data); err != nil || res.Code != http.StatusOK {
			t.Fatalf("daftar template: %d %s %v", res.Code, res.Body, err)
		}
		return data
	}
	initial := list()
	if initial.DefaultTemplateID != nil || len(initial.Templates) < 2 {
		t.Fatalf("daftar awal: %+v", initial)
	}
	for _, template := range initial.Templates[:2] {
		payload := `{"templateId":` + strconv.FormatInt(template.ID, 10) + `}`
		if res := b.do(http.MethodPatch, path, payload); res.Code != http.StatusOK {
			t.Fatalf("simpan default: %d %s", res.Code, res.Body)
		}
		if got := list().DefaultTemplateID; got == nil || *got != template.ID {
			t.Fatalf("default tidak sesuai template %d: %v", template.ID, got)
		}
	}
	for _, payload := range []string{`{}`, `{"templateId":0}`, `{"templateId":"1"}`} {
		if res := b.do(http.MethodPatch, path, payload); res.Code != http.StatusBadRequest {
			t.Fatalf("validasi %s: %d %s", payload, res.Code, res.Body)
		}
	}
	if res := b.do(http.MethodPatch, path, `{"templateId":99999}`); res.Code != http.StatusNotFound {
		t.Fatalf("template tidak ditemukan: %d %s", res.Code, res.Body)
	}
	if got := list().DefaultTemplateID; got == nil || *got != initial.Templates[1].ID {
		t.Fatalf("pilihan sebelumnya hilang: %v", got)
	}
	if res := b.do(http.MethodPatch, path, `{"templateId":null}`); res.Code != http.StatusOK {
		t.Fatalf("kosongkan default: %d %s", res.Code, res.Body)
	}
	if got := list().DefaultTemplateID; got != nil {
		t.Fatalf("default masih terisi: %d", *got)
	}
	id := strconv.FormatInt(initial.Templates[0].ID, 10)
	if res := b.do(http.MethodPatch, path, `{"templateId":`+id+`}`); res.Code != http.StatusOK {
		t.Fatalf("pilih template untuk dihapus: %d %s", res.Code, res.Body)
	}
	if res := b.do(http.MethodDelete, base+"/"+id, ""); res.Code != http.StatusNoContent {
		t.Fatalf("hapus template default: %d %s", res.Code, res.Body)
	}
	if gone := list(); gone.DefaultTemplateID != nil || len(gone.Templates) != len(initial.Templates)-1 {
		t.Fatalf("daftar setelah hapus default: %+v", gone)
	}
	if res := b.do(http.MethodDelete, base+"/"+id, ""); res.Code != http.StatusNotFound {
		t.Fatalf("hapus template yang sudah hilang: %d %s", res.Code, res.Body)
	}
}
