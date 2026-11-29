package store_test

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store"
	"gmapscraper/internal/store/storetest"
)

func mapsURL(id, suffix string) string {
	return "https://www.google.com/maps/place/X/data=!4m7!3m6!1s0x1:0x" + id + "!8m2" + suffix
}

func TestInsertRejectsDuplicates(t *testing.T) {
	s := storetest.Open(t)
	base := scraper.Place{
		Name: "PT. Panca Budi Idaman", Address: "Jl. Keamanan No.228-229, Batuceper",
		Phone: "(021) 54365555", MapsURL: mapsURL("a", "?hl=id"),
	}
	cases := []struct {
		name string
		p    scraper.Place
		want bool
	}{
		{"data pertama", base, true},
		{"persis sama", base, false},
		{"ID sama, URL dan isi berubah", scraper.Place{Name: "Nama Baru", MapsURL: mapsURL("A", "?hl=en")}, false},
		{"ID beda, nama+alamat sama beda penulisan", scraper.Place{
			Name: "pt panca  budi idaman", Address: "JL Keamanan No 228 229 Batuceper", MapsURL: mapsURL("b", "")}, false},
		{"cabang lain: alamat beda", scraper.Place{
			Name: base.Name, Address: "Jl. Daan Mogot 1", Phone: base.Phone, MapsURL: mapsURL("c", "")}, true},
		{"usaha lain di alamat sama", scraper.Place{
			Name: "Toko Sebelah", Address: base.Address, MapsURL: mapsURL("d", "")}, true},
		{"tanpa alamat", scraper.Place{Name: "Konveksi A", Phone: "0812-3456-7890", MapsURL: mapsURL("e", "")}, true},
		{"tanpa alamat, telepon sama format +62", scraper.Place{
			Name: "Konveksi A", Phone: "+62 812-3456-7890", MapsURL: mapsURL("f", "")}, false},
		{"nama saja", scraper.Place{Name: "Gudang", MapsURL: mapsURL("1a", "")}, true},
		{"nama saja, ID lain", scraper.Place{Name: "Gudang", MapsURL: mapsURL("1b", "")}, true},
	}
	for _, c := range cases {
		_, inserted, err := s.Insert(c.p)
		if err != nil || inserted != c.want {
			t.Errorf("%s: inserted=%v err=%v, want %v", c.name, inserted, err, c.want)
		}
	}

	all, err := s.All()
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := s.Count(); n != 6 || len(all) != 6 {
		t.Fatalf("jumlah %d / %d, want 6", n, len(all))
	}
	if all[0].Name != base.Name || all[0].Phone != base.Phone {
		t.Errorf("data lama tidak boleh berubah: %+v", all[0])
	}
}

func TestCreatedAtAndPersistence(t *testing.T) {
	connString := storetest.URL(t)
	s, err := store.Open(connString)
	if err != nil {
		t.Fatal(err)
	}
	p := scraper.Place{Name: "A", MapsURL: mapsURL("a", "")}

	before := time.Now().Truncate(time.Second)
	saved, inserted, err := s.Insert(p)
	if err != nil || !inserted || saved.CreatedAt.Before(before) || saved.CreatedAt.After(time.Now()) {
		t.Fatalf("saved %v inserted %v err %v", saved.CreatedAt, inserted, err)
	}

	// Waktu yang sudah terisi (data import) dipertahankan.
	old := time.Date(2020, 1, 2, 15, 4, 5, 999, time.FixedZone("WIB", 7*3600))
	imported, _, err := s.Insert(scraper.Place{Name: "B", MapsURL: mapsURL("b", ""), CreatedAt: old})
	want := time.Date(2020, 1, 2, 8, 4, 5, 0, time.UTC)
	if err != nil || !imported.CreatedAt.Equal(want) {
		t.Fatalf("import: %v %v", imported.CreatedAt, err)
	}
	s.Close()

	s, err = store.Open(connString)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	p.CreatedAt = old
	if _, inserted, _ := s.Insert(p); inserted {
		t.Error("setelah dibuka ulang, data lama harus tetap dikenali")
	}
	if has, err := s.Has(mapsURL("A", "?x=1")); err != nil || !has {
		t.Errorf("Has: %v %v", has, err)
	}
	if has, _ := s.Has(mapsURL("c", "")); has {
		t.Error("Has harus false untuk tempat baru")
	}
	all, err := s.All()
	if err != nil || len(all) != 2 {
		t.Fatalf("%+v %v", all, err)
	}
	// Diurutkan menurut created_at, dan nilainya tidak berubah.
	if !all[0].CreatedAt.Equal(want) || !all[1].CreatedAt.Equal(saved.CreatedAt) {
		t.Errorf("created_at: %v, %v", all[0].CreatedAt, all[1].CreatedAt)
	}
}

func TestInsertValidation(t *testing.T) {
	s := storetest.Open(t)
	for _, p := range []scraper.Place{
		{Name: "  ", MapsURL: mapsURL("a", "")},
		{Name: "A"},
	} {
		if _, inserted, err := s.Insert(p); inserted || !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%+v: inserted=%v err=%v", p, inserted, err)
		}
	}
}

func TestConcurrentInsert(t *testing.T) {
	s := storetest.Open(t)
	var wg sync.WaitGroup
	results := make(chan bool, 20)
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			// ID berbeda-beda, isinya sama: hanya satu yang boleh masuk.
			_, inserted, err := s.Insert(scraper.Place{Name: "A", Address: "B", MapsURL: mapsURL(fmt.Sprint(i%4), "")})
			if err != nil {
				t.Error(err)
			}
			results <- inserted
		}()
	}
	wg.Wait()
	close(results)
	n := 0
	for inserted := range results {
		if inserted {
			n++
		}
	}
	if n != 1 {
		t.Errorf("tersimpan %d kali, want 1", n)
	}
}

func TestOpenCreatesMissingDatabase(t *testing.T) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL belum diisi")
	}
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	// Database ini ditinggalkan di server percobaan.
	u.Path = fmt.Sprintf("/gmaps_baru_%d", rand.Uint32())
	for range 2 {
		s, err := store.Open(u.String())
		if err != nil {
			t.Fatal(err)
		}
		if n, err := s.Count(); err != nil || n != 0 {
			t.Errorf("count %d err %v", n, err)
		}
		s.Close()
	}
}
