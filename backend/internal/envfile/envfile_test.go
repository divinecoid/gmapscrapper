package envfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	bom := string(rune(0xFEFF))
	content := bom + "EF_A=satu\r\n# komentar\r\n\r\n EF_B = \"dua #@ =x\" \r\nEF_C=\r\nEF_D=dari-file\r\n"
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"EF_A", "EF_B", "EF_C"} {
		t.Setenv(k, "") // supaya dikembalikan setelah test
		os.Unsetenv(k)
	}
	t.Setenv("EF_D", "dari-environment")

	if err := Load(path); err != nil {
		t.Fatal(err)
	}
	for k, want := range map[string]string{"EF_A": "satu", "EF_B": "dua #@ =x", "EF_D": "dari-environment"} {
		if got := os.Getenv(k); got != want {
			t.Errorf("%s = %q, want %q", k, got, want)
		}
	}
	if _, ok := os.LookupEnv("EF_C"); ok {
		t.Error("nilai kosong tidak boleh diisikan")
	}
	if err := Load(filepath.Join(t.TempDir(), "tidak-ada")); err != nil {
		t.Errorf("file tidak ada: %v", err)
	}
}
