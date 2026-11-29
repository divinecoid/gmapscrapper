// Command gmapscraper menjalankan server lokal yang dipakai extension Chrome.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"time"

	"gmapscraper/internal/envfile"
	"gmapscraper/internal/importer"
	"gmapscraper/internal/scraper"
	"gmapscraper/internal/server"
	"gmapscraper/internal/store"
)

func main() {
	port := flag.Int("port", 8787, "port server lokal")
	chrome := flag.String("chrome", "", "path chrome.exe / msedge.exe (kosong = otomatis)")
	env := flag.String("env", ".env", "file pengaturan koneksi PostgreSQL")
	importPattern := flag.String("import", "", `import file CSV ke database lalu keluar, contoh: "output/*.csv"`)
	flag.Parse()

	if err := envfile.Load(*env); err != nil {
		log.Fatal(err)
	}
	db, err := store.Open(os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("%v\nPeriksa pengaturan koneksi di file %s (contohnya ada di .env.example).", err, *env)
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

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	manager := server.NewManager(scraper.Run, db)
	// Sengaja hanya listen di loopback, tidak bisa diakses dari jaringan.
	addr := "127.0.0.1:" + strconv.Itoa(*port)
	srv := &http.Server{
		Addr:              addr,
		Handler:           server.New(manager, *chrome),
		ReadHeaderTimeout: 10 * time.Second,
	}

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		<-ctx.Done()
		log.Println("mematikan server...")
		sctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		// Beri kesempatan job menutup browser sebelum database ditutup.
		manager.Stop()
		manager.Wait(sctx)
		_ = srv.Shutdown(sctx)
	}()

	log.Printf("GMaps Scraper jalan di http://%s (Ctrl+C untuk berhenti)", addr)
	if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-shutdownDone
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
