// Command gmapscraper menjalankan server API yang dipakai extension Chrome,
// secara lokal maupun di server.
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata" // supaya TZ=Asia/Jakarta berfungsi di image minimal

	"gmapscraper/internal/envfile"
	"gmapscraper/internal/importer"
	"gmapscraper/internal/scraper"
	"gmapscraper/internal/server"
	"gmapscraper/internal/store"
)

func main() {
	listen := flag.String("listen", "", `alamat server (default env LISTEN_ADDR atau "127.0.0.1:8787")`)
	chrome := flag.String("chrome", "", "path Chrome/Edge/Chromium (default env CHROME_PATH atau otomatis)")
	env := flag.String("env", ".env", "file pengaturan")
	importPattern := flag.String("import", "", `import file CSV ke database lalu keluar, contoh: "output/*.csv"`)
	flag.Parse()

	if err := envfile.Load(*env); err != nil {
		log.Fatal(err)
	}
	addr := cmp.Or(*listen, os.Getenv("LISTEN_ADDR"), "127.0.0.1:8787")
	cfg := server.Config{
		ChromePath: cmp.Or(*chrome, os.Getenv("CHROME_PATH")),
		NoSandbox:  os.Getenv("CHROME_NO_SANDBOX") == "true",
		Token:      os.Getenv("API_TOKEN"),

		AdminUser:     cmp.Or(os.Getenv("ADMIN_USERNAME"), "admin"),
		AdminPassword: os.Getenv("ADMIN_PASSWORD"),
	}
	if *importPattern == "" {
		if err := checkAccess(addr, cfg.Token); err != nil {
			log.Fatal(err)
		}
	}

	db, err := store.Open(os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("%v\nPeriksa pengaturan koneksi di environment atau file %s (contohnya ada di .env.example).", err, *env)
	}
	defer db.Close()

	if *importPattern != "" {
		if err := runImport(db, *importPattern); err != nil {
			log.Fatal(err)
		}
		return
	}

	total, err := db.Count()
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("database %s (%d data)", db.Name(), total)
	if cfg.Token != "" && len(cfg.AdminPassword) < server.MinPasswordLength {
		log.Printf("login dashboard NONAKTIF: isi ADMIN_PASSWORD minimal %d karakter", server.MinPasswordLength)
	}

	// SIGTERM dikirim Docker saat container dihentikan.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			pruneCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			err := db.PruneWhatsAppHistory(pruneCtx)
			cancel()
			if err != nil && ctx.Err() == nil {
				log.Printf("gagal menghapus riwayat WhatsApp kedaluwarsa: %v", err)
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()

	manager := server.NewManager(scraper.Run, db)
	srv := &http.Server{
		Addr:              addr,
		Handler:           server.New(manager, cfg),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       time.Minute,
		IdleTimeout:       2 * time.Minute,
	}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		log.Println("mematikan server...")
		sctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		// Beri kesempatan job menutup browser sebelum database ditutup.
		manager.Stop()
		manager.Wait(sctx)
		_ = srv.Shutdown(sctx)
	}()

	log.Printf("GMaps Scraper jalan di %s (token %s)", addr, map[bool]string{true: "wajib", false: "tidak dipakai"}[cfg.Token != ""])
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-shutdownDone
}

// checkAccess menolak konfigurasi yang membuka server ke jaringan tanpa token.
func checkAccess(addr, token string) error {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("alamat server %q tidak valid: %w", addr, err)
	}
	if token != "" {
		if len(token) < server.MinTokenLength {
			return fmt.Errorf("API_TOKEN terlalu pendek, minimal %d karakter acak", server.MinTokenLength)
		}
		return nil
	}
	ip := net.ParseIP(host)
	if host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return fmt.Errorf("API_TOKEN wajib diisi kalau server bisa diakses dari jaringan (%s)", addr)
	}
	return nil
}

// runImport mengimpor semua file yang cocok dengan pattern, urut nama file.
func runImport(db *store.Store, pattern string) error {
	files, err := filepath.Glob(pattern)
	if err != nil {
		return fmt.Errorf("pola file tidak valid: %w", err)
	}
	if len(files) == 0 {
		return fmt.Errorf("tidak ada file yang cocok dengan %q", pattern)
	}
	for _, file := range files {
		sum, err := importer.File(db, file)
		if err != nil {
			return err
		}
		log.Printf("%s: %d baris, %d disimpan, %d duplikat dilewati, %d tidak valid",
			file, sum.Read, sum.Inserted, sum.Duplicate, sum.Invalid)
	}
	total, err := db.Count()
	if err != nil {
		return err
	}
	log.Printf("selesai. database %s sekarang berisi %d data", db.Name(), total)
	return nil
}
