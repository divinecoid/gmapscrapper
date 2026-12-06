// Package importer memasukkan file CSV hasil export ke database.
package importer

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gmapscraper/internal/scraper"
	"gmapscraper/internal/store"
)

// ErrFormat berarti isi file bukan CSV yang bisa diimport.
var ErrFormat = errors.New("file CSV tidak bisa dibaca")

// Summary adalah hasil import satu file.
type Summary struct {
	Read      int `json:"read"` // baris data di file
	Inserted  int `json:"inserted"`
	Duplicate int `json:"duplicate"` // sudah ada di database
	Invalid   int `json:"invalid"`   // ditolak validasi
}

// Nama kolom sesuai header export.
const (
	colName    = "Nama Bisnis"
	colAddress = "Alamat"
	colWebsite = "Website"
	colPhone   = "Nomor Telepon"
	colURL     = "Link Google Maps"
	colCreated = "Created At" // tidak ada di file versi lama
	colOrigin  = "Asal Lead"
	colContact = "Dihubungi" // idem; kosong berarti belum
)

// timeLayout adalah format waktu di file export.
const timeLayout = "2006-01-02 15:04:05"

// File mengimpor satu CSV. Aman dijalankan berulang: data yang sudah ada
// dilewati.
func File(db *store.Store, path string) (Summary, error) {
	f, err := os.Open(path)
	if err != nil {
		return Summary{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Summary{}, err
	}
	return Reader(db, path, f, info.ModTime())
}

// Reader mengimpor isi CSV. name adalah nama file aslinya dan modTime waktu
// cadangan; keduanya hanya dipakai kalau kolom Created At tidak ada. Seluruh
// file dibaca dulu, jadi file yang rusak tidak terimport sebagian.
func Reader(db *store.Store, name string, r io.Reader, modTime time.Time) (Summary, error) {
	var sum Summary
	places, err := Parse(r, fallbackTime(name, modTime))
	if err != nil {
		return sum, fmt.Errorf("%s: %w: %w", name, ErrFormat, err)
	}

	for _, p := range places {
		sum.Read++
		insert := db.Insert
		if p.Origin != "" {
			insert = db.CreateLead
		}
		_, inserted, err := insert(p)
		switch {
		case errors.Is(err, store.ErrInvalid):
			sum.Invalid++
		case err != nil:
			return sum, fmt.Errorf("%s baris %d: %w", name, sum.Read+1, err)
		case inserted:
			sum.Inserted++
		default:
			sum.Duplicate++
		}
	}
	return sum, nil
}

// fallbackTime menentukan Created At untuk file tanpa kolom itu: waktu scrape
// yang ada di nama file ("20261129-153840-503_...csv"), atau waktu file diubah.
func fallbackTime(path string, modTime time.Time) time.Time {
	const layout = "20060102-150405"
	name := filepath.Base(path)
	if len(name) >= len(layout) {
		if t, err := time.ParseInLocation(layout, name[:len(layout)], time.Local); err == nil {
			return t
		}
	}
	return modTime
}

// Parse membaca CSV hasil export. fallback dipakai kalau Created At tidak ada.
func Parse(r io.Reader, fallback time.Time) ([]scraper.Place, error) {
	br := bufio.NewReader(r)
	if bom, err := br.Peek(3); err == nil && string(bom) == "\xEF\xBB\xBF" {
		_, _ = br.Discard(3)
	}
	cr := csv.NewReader(br)

	header, err := cr.Read()
	if err != nil {
		return nil, fmt.Errorf("gagal membaca header: %w", err)
	}
	column := make(map[string]int, len(header))
	for i, h := range header {
		column[strings.TrimSpace(h)] = i
	}
	for _, required := range []string{colName, colAddress, colWebsite, colPhone, colURL} {
		if _, ok := column[required]; !ok {
			// Excel berbahasa Indonesia menyimpan CSV dengan pemisah ";".
			return nil, fmt.Errorf("kolom %q tidak ada (file harus hasil export aplikasi ini, dipisah koma)", required)
		}
	}

	var places []scraper.Place
	for line := 2; ; line++ {
		record, err := cr.Read()
		if err == io.EOF {
			return places, nil
		}
		if err != nil {
			return nil, err
		}
		cell := func(name string) string {
			i, ok := column[name]
			if !ok {
				return ""
			}
			return unescapeCell(record[i])
		}
		p := scraper.Place{
			Name: cell(colName), Address: cell(colAddress), Website: cell(colWebsite),
			Phone: cell(colPhone), MapsURL: cell(colURL), CreatedAt: fallback, Origin: strings.TrimSpace(cell(colOrigin)),
		}
		if created := cell(colCreated); created != "" {
			p.CreatedAt, err = time.ParseInLocation(timeLayout, created, time.Local)
			if err != nil {
				return nil, fmt.Errorf("baris %d: format Created At %q tidak dikenali", line, created)
			}
		}
		if contacted := cell(colContact); contacted != "" {
			t, err := time.ParseInLocation(timeLayout, contacted, time.Local)
			if err != nil {
				return nil, fmt.Errorf("baris %d: format Dihubungi %q tidak dikenali", line, contacted)
			}
			p.ContactedAt = &t
		}
		places = append(places, p)
	}
}

// unescapeCell membuang tanda ' yang ditambahkan saat export untuk mencegah
// CSV injection.
func unescapeCell(s string) string {
	if len(s) >= 2 && s[0] == '\'' && strings.ContainsRune("=+-@\t\r", rune(s[1])) {
		return s[1:]
	}
	return s
}
