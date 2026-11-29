// Package envfile membaca file .env sederhana berisi baris NAMA=nilai.
package envfile

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
)

// Load mengisi environment dari file di path. Variabel yang sudah ada tidak
// ditimpa, dan nilai kosong diabaikan. File yang tidak ada bukan error.
//
// Nilai dipakai apa adanya (boleh mengandung "#", "@", atau spasi); hanya
// sepasang tanda kutip yang mengapitnya yang dibuang.
func Load(path string) error {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for n := 1; scanner.Scan(); n++ {
		line := scanner.Text()
		if n == 1 {
			line = strings.TrimPrefix(line, string(rune(0xFEFF))) // BOM dari Notepad
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key = strings.TrimSpace(key)
		if !ok || key == "" {
			// Isi baris tidak ditampilkan karena bisa berisi password.
			return fmt.Errorf("%s baris %d: format harus NAMA=nilai", path, n)
		}
		value = strings.TrimSpace(value)
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
			value = value[1 : len(value)-1]
		}
		if _, exists := os.LookupEnv(key); !exists && value != "" {
			if err := os.Setenv(key, value); err != nil {
				return err
			}
		}
	}
	return scanner.Err()
}
