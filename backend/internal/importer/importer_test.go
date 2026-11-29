package importer

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gmapscraper/internal/export"
	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store/storetest"
)

func place(id, name string) scraper.Place {
	return scraper.Place{
		Name: name, Address: "Jl. " + id + ", Blok \"A\"", Phone: "+62 812-0000", Website: "https://a.co/?q=1,2",
		MapsURL: "https://www.google.com/maps/place/x/data=!1s0x1:0x" + id,
	}
}

// Hasil export harus bisa diimport kembali tanpa berubah.
func TestParseExportRoundTrip(t *testing.T) {
	want := place("1", "=Toko")
	want.CreatedAt = time.Date(2026, 11, 29, 8, 4, 5, 0, time.UTC)
	var buf bytes.Buffer
	if err := export.CSV(&buf, []scraper.Place{want}); err != nil {
		t.Fatal(err)
	}
	got, err := Parse(&buf, time.Time{})
	if err != nil || len(got) != 1 {
		t.Fatal(got, err)
	}
	if !got[0].CreatedAt.Equal(want.CreatedAt) {
		t.Errorf("created at %v, want %v", got[0].CreatedAt, want.CreatedAt)
	}
	got[0].CreatedAt = want.CreatedAt
	if got[0] != want {
		t.Errorf("got %+v\nwant %+v", got[0], want)
	}
}

func TestParseRejectsOtherFiles(t *testing.T) {
	for _, content := range []string{"", "a,b\n1,2\n", "No;Nama Bisnis;Alamat;Website;Nomor Telepon;Link Google Maps\n"} {
		if _, err := Parse(strings.NewReader(content), time.Time{}); err == nil {
			t.Errorf("%q harus ditolak", content)
		}
	}
}

// File versi lama tidak punya Created At: waktunya diambil dari nama file.
func TestImportOldFile(t *testing.T) {
	db := storetest.Open(t)
	content := string([]byte{0xEF, 0xBB, 0xBF}) +
		"No,Nama Bisnis,Alamat,Website,Nomor Telepon,Link Google Maps\r\n" +
		"1,A,Jl. A,,,https://www.google.com/maps/place/a/data=!1s0x1:0x1\r\n" +
		"2,a,JL A,,,https://www.google.com/maps/place/a/data=!1s0x1:0x2\r\n" +
		"3,,Jl. C,,,https://www.google.com/maps/place/c/data=!1s0x1:0x3\r\n" +
		"4,D,Jl. D,,'+62 811,https://www.google.com/maps/place/d/data=!1s0x1:0x4\r\n"
	path := filepath.Join(t.TempDir(), "20261129-153840-503_batch.csv")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	sum, err := File(db, path)
	if want := (Summary{Read: 4, Inserted: 2, Duplicate: 1, Invalid: 1}); err != nil || sum != want {
		t.Fatalf("%+v %v, want %+v", sum, err, want)
	}
	sum, err = File(db, path)
	if want := (Summary{Read: 4, Duplicate: 3, Invalid: 1}); err != nil || sum != want {
		t.Errorf("import ulang: %+v %v, want %+v", sum, err, want)
	}

	all, err := db.All()
	if err != nil || len(all) != 2 {
		t.Fatal(all, err)
	}
	scraped := time.Date(2026, 11, 29, 15, 38, 40, 0, time.Local)
	if !all[0].CreatedAt.Equal(scraped) || all[1].Phone != "+62 811" {
		t.Errorf("data: %+v", all)
	}
}
