package store_test

import (
	"database/sql"
	"errors"
	"slices"
	"testing"
	"time"

	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store"
	"gmapscraper/internal/store/storetest"
)

func names(places []scraper.Place) []string {
	out := []string{}
	for _, p := range places {
		out = append(out, p.Name)
	}
	return out
}

func TestLeads(t *testing.T) {
	s := storetest.Open(t)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var ids []int64
	for i, p := range []scraper.Place{
		{Name: "Pabrik Plastik", Address: "Jl. Daan Mogot", Phone: "0812-1111"},
		{Name: "Konveksi 100%", Address: "Cipondoh"},
		{Name: "Toko_Kaca", Address: "Serpong"},
	} {
		p.MapsURL = mapsURL(string(rune('a'+i)), "")
		p.CreatedAt = base.Add(time.Duration(i) * time.Hour)
		saved, inserted, err := s.Insert(p)
		if err != nil || !inserted || saved.ID == 0 {
			t.Fatal(saved, inserted, err)
		}
		ids = append(ids, saved.ID)
	}

	first, err := s.SetContacted(ids[0], true)
	if err != nil || first.ContactedAt == nil || first.Name != "Pabrik Plastik" {
		t.Fatalf("%+v %v", first, err)
	}
	time.Sleep(1100 * time.Millisecond)
	again, err := s.SetContacted(ids[0], true)
	if err != nil || !again.ContactedAt.Equal(*first.ContactedAt) {
		t.Errorf("waktu pertama harus tetap: %v lalu %v (%v)", first.ContactedAt, again.ContactedAt, err)
	}
	if _, err := s.SetContacted(999999, true); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ID tidak ada: %v", err)
	}

	for _, c := range []struct {
		name   string
		filter store.Filter
		want   []string
	}{
		{"semua, terbaru dulu", store.Filter{}, []string{"Toko_Kaca", "Konveksi 100%", "Pabrik Plastik"}},
		{"sudah", store.Filter{Status: store.StatusContacted}, []string{"Pabrik Plastik"}},
		{"belum", store.Filter{Status: store.StatusNew}, []string{"Toko_Kaca", "Konveksi 100%"}},
		{"cari alamat, abaikan huruf besar", store.Filter{Search: "daan MOGOT"}, []string{"Pabrik Plastik"}},
		{"cari telepon", store.Filter{Search: "0812"}, []string{"Pabrik Plastik"}},
		{"persen dicari apa adanya", store.Filter{Search: "%"}, []string{"Konveksi 100%"}},
		{"garis bawah dicari apa adanya", store.Filter{Search: "_"}, []string{"Toko_Kaca"}},
		{"kutip tidak merusak query", store.Filter{Search: "' OR 1=1 --"}, []string{}},
		{"cari + status", store.Filter{Search: "pabrik", Status: store.StatusNew}, []string{}},
		{"halaman 2", store.Filter{Limit: 2, Offset: 2}, []string{"Pabrik Plastik"}},
	} {
		got, err := s.List(c.filter)
		if err != nil || !slices.Equal(names(got), c.want) {
			t.Errorf("%s: %q %v, want %q", c.name, names(got), err, c.want)
		}
	}

	if c, err := s.Counts(store.Filter{}); err != nil || c.Status["all"] != 3 || c.Status["contacted"] != 1 || c.Status["new"] != 2 {
		t.Errorf("counts %+v %v", c, err)
	}
	if c, err := s.Counts(store.Filter{Search: "cipondoh"}); err != nil || c.Status["all"] != 1 || c.Status["contacted"] != 0 {
		t.Errorf("counts cari %+v %v", c, err)
	}

	undone, err := s.SetContacted(ids[0], false)
	if err != nil || undone.ContactedAt != nil {
		t.Errorf("batal: %+v %v", undone, err)
	}
}

// Tabel dari versi sebelumnya (tanpa contacted_at) harus naik versi tanpa
// kehilangan data.
func TestMigrateOldTable(t *testing.T) {
	connString := storetest.URL(t)
	db, err := sql.Open("pgx", connString)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		`CREATE TABLE places (
			id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY, place_key TEXT NOT NULL UNIQUE,
			identity_key TEXT UNIQUE, name TEXT NOT NULL, address TEXT NOT NULL, website TEXT NOT NULL,
			phone TEXT NOT NULL, maps_url TEXT NOT NULL, created_at TIMESTAMPTZ NOT NULL)`,
		`INSERT INTO places (place_key, name, address, website, phone, maps_url, created_at)
		 VALUES ('k', 'Lama', '', '', '', 'u', now())`,
		`ALTER TABLE places ADD COLUMN lead_type TEXT NOT NULL DEFAULT 'PENDING'
			CONSTRAINT places_lead_type_check_v2
			CHECK (lead_type IN ('PENDING', 'COLD', 'WARM', 'HOT', 'CLOSE WON', 'CLOSE LOST', 'INVALID'))`,
		`UPDATE places SET lead_type = 'HOT'`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	for run := range 2 {
		s, err := store.Open(connString)
		if err != nil {
			t.Fatal(err)
		}
		all, err := s.All()
		if run == 1 && (len(all) != 1 || all[0].GetcontactName != "Budi") {
			t.Fatalf("nama hilang: %+v %v", all, err)
		}
		if err != nil || len(all) != 1 || all[0].Name != "Lama" || all[0].ContactedAt != nil {
			t.Fatalf("%+v %v", all, err)
		}
		if want := [2]string{"HOT", "DO NOT CONTACT"}[run]; all[0].LeadType != want {
			t.Fatalf("tipe dari tabel versi lama: %q, ingin %q", all[0].LeadType, want)
		}
		// Putaran kedua memastikan migrasi ulang tidak menghapus isinya.
		saved, err := s.SetGetcontactName(all[0].ID, " Budi ")
		if err != nil || saved.GetcontactName != "Budi" {
			t.Fatalf("%+v %v", saved, err)
		}
		if saved, err := s.SetLeadType(all[0].ID, "DO NOT CONTACT"); err != nil || saved.LeadType != "DO NOT CONTACT" {
			t.Fatalf("ubah lead lama ke DO NOT CONTACT: %+v %v", saved, err)
		}
		s.Close()
	}
}
