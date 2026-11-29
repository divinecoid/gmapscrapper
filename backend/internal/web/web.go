// Package web berisi halaman dashboard (login dan daftar lead) yang ikut
// tertanam di binary.
package web

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed static
var files embed.FS

// Handler menyajikan file dashboard.
func Handler() http.Handler {
	static, err := fs.Sub(files, "static")
	if err != nil {
		panic(err) // hanya mungkin kalau folder static tidak ikut di-build
	}
	server := http.FileServerFS(static)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Selalu cek ulang supaya tampilan baru langsung terpakai setelah deploy.
		w.Header().Set("Cache-Control", "no-cache")
		server.ServeHTTP(w, r)
	})
}
