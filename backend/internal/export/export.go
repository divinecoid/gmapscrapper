// Package export menulis hasil scraping ke CSV atau Excel.
package export

import (
	"encoding/csv"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"gmapscraper/internal/scraper"
)

var header = []string{"No", "Nama Bisnis", "Alamat", "Website", "Nomor Telepon", "Link Google Maps", "Created At", "Dihubungi", "Asal Lead"}

// localTime menampilkan waktu dalam zona waktu komputer ini.
func localTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Local().Format("2006-01-02 15:04:05")
}

func row(i int, p scraper.Place) []string {
	contacted := ""
	if p.ContactedAt != nil {
		contacted = localTime(*p.ContactedAt)
	}
	return []string{strconv.Itoa(i + 1), p.Name, p.Address, p.Website, p.Phone, p.MapsURL, localTime(p.CreatedAt), contacted, p.Origin}
}

// safeCell mencegah isi dari internet dieksekusi sebagai rumus oleh Excel
// (CSV injection).
func safeCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// CSV menulis hasil dalam format CSV UTF-8 (dengan BOM supaya Excel benar
// membaca karakter non-ASCII).
func CSV(w io.Writer, places []scraper.Place) error {
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return err
	}
	cw := csv.NewWriter(w)
	cw.UseCRLF = true
	if err := cw.Write(header); err != nil {
		return err
	}
	for i, p := range places {
		cells := row(i, p)
		for j := range cells {
			cells[j] = safeCell(cells[j])
		}
		if err := cw.Write(cells); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// XLSX menulis hasil ke file Excel. Semua data disimpan sebagai teks, jadi
// angka 0 di depan nomor telepon tidak hilang.
func XLSX(w io.Writer, places []scraper.Place) error {
	f := excelize.NewFile()
	defer f.Close()

	const sheet = "Hasil"
	if err := f.SetSheetName("Sheet1", sheet); err != nil {
		return err
	}
	for col, width := range map[string]float64{"A": 6, "B": 40, "C": 70, "D": 35, "E": 20, "F": 50, "G": 20, "H": 20, "I": 22} {
		if err := f.SetColWidth(sheet, col, col, width); err != nil {
			return err
		}
	}
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		return err
	}
	if err := f.SetSheetRow(sheet, "A1", &header); err != nil {
		return err
	}
	if err := f.SetCellStyle(sheet, "A1", "I1", bold); err != nil {
		return err
	}
	for i, p := range places {
		cell, err := excelize.CoordinatesToCellName(1, i+2)
		if err != nil {
			return err
		}
		cells := row(i, p)
		if err := f.SetSheetRow(sheet, cell, &cells); err != nil {
			return err
		}
	}
	if err := f.SetPanes(sheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"}); err != nil {
		return err
	}
	return f.Write(w)
}
