// Package store menyimpan data bisnis ke PostgreSQL dan menolak data yang sudah
// pernah dicatat.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"gmapscraper/internal/scraper"
)

// Anti-duplikat dijaga oleh dua kolom UNIQUE, jadi berlaku juga kalau beberapa
// proses menulis bersamaan:
//   - place_key: ID tempat di Google Maps.
//   - identity_key: nama + alamat (atau nama + telepon) yang sudah
//     dinormalkan, untuk tempat yang terdaftar dua kali dengan ID berbeda.
//     NULL kalau datanya tidak cukup untuk dibandingkan.
const schema = `
CREATE TABLE IF NOT EXISTS places (
	id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	place_key    TEXT NOT NULL UNIQUE CHECK (place_key <> ''),
	identity_key TEXT UNIQUE,
	name         TEXT NOT NULL CHECK (name <> ''),
	address      TEXT NOT NULL,
	website      TEXT NOT NULL,
	phone        TEXT NOT NULL,
	maps_url     TEXT NOT NULL,
	created_at   TIMESTAMPTZ NOT NULL
)`

const (
	// DefaultDatabase dipakai kalau nama database tidak diisi.
	DefaultDatabase = "gmapscraper"
	// invalidCatalogName adalah kode error PostgreSQL "database tidak ada".
	invalidCatalogName = "3D000"
	queryTimeout       = 15 * time.Second
)

// ErrInvalid berarti data tidak layak disimpan.
var ErrInvalid = errors.New("data tidak valid")

// Store adalah database data bisnis.
type Store struct {
	db   *sql.DB
	name string
}

// Open terhubung ke PostgreSQL. connString berupa URL "postgres://..." atau
// kosong untuk memakai variabel PGHOST, PGUSER, PGPASSWORD, dan seterusnya.
// Database dan tabelnya dibuat kalau belum ada.
func Open(connString string) (*Store, error) {
	cfg, err := pgx.ParseConfig(connString)
	if err != nil {
		return nil, fmt.Errorf("konfigurasi database tidak valid: %w", err)
	}
	if cfg.Database == "" {
		cfg.Database = DefaultDatabase
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 10 * time.Second
	}
	name := fmt.Sprintf("%s@%s:%d/%s", cfg.User, cfg.Host, cfg.Port, cfg.Database)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	db := stdlib.OpenDB(*cfg)
	err = db.PingContext(ctx)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == invalidCatalogName {
		if err = createDatabase(ctx, cfg); err == nil {
			err = db.PingContext(ctx)
		}
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("gagal terhubung ke PostgreSQL %s: %w", name, err)
	}
	db.SetMaxOpenConns(5)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("gagal menyiapkan tabel di %s: %w", name, err)
	}
	return &Store{db: db, name: name}, nil
}

// createDatabase membuat database tujuan lewat database bawaan "postgres".
func createDatabase(ctx context.Context, cfg *pgx.ConnConfig) error {
	admin := cfg.Copy()
	admin.Database = "postgres"
	db := stdlib.OpenDB(*admin)
	defer db.Close()
	_, err := db.ExecContext(ctx, "CREATE DATABASE "+pgx.Identifier{cfg.Database}.Sanitize())
	if err != nil {
		return fmt.Errorf("database %q belum ada dan gagal dibuat: %w", cfg.Database, err)
	}
	return nil
}

// Close menutup koneksi database.
func (s *Store) Close() error { return s.db.Close() }

// Name adalah keterangan database yang dipakai, tanpa password.
func (s *Store) Name() string { return s.name }

// Has memeriksa apakah tempat di URL tersebut sudah tersimpan.
func (s *Store) Has(mapsURL string) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	var exists bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM places WHERE place_key = $1)`,
		scraper.PlaceKey(mapsURL)).Scan(&exists)
	return exists, err
}

// Insert menyimpan tempat baru. inserted false berarti datanya sudah ada; data
// lama tidak diubah. CreatedAt diisi waktu sekarang kalau masih kosong
// (diisi dari luar saat import data lama).
func (s *Store) Insert(p scraper.Place) (saved scraper.Place, inserted bool, err error) {
	p.Name = strings.TrimSpace(p.Name)
	p.Address = strings.TrimSpace(p.Address)
	p.Website = strings.TrimSpace(p.Website)
	p.Phone = strings.TrimSpace(p.Phone)
	p.MapsURL = strings.TrimSpace(p.MapsURL)
	if p.Name == "" {
		return p, false, fmt.Errorf("%w: nama bisnis kosong", ErrInvalid)
	}
	if p.MapsURL == "" {
		return p, false, fmt.Errorf("%w: link Google Maps kosong", ErrInvalid)
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now()
	}
	p.CreatedAt = p.CreatedAt.UTC().Truncate(time.Second)

	identity := sql.NullString{String: identityKey(p)}
	identity.Valid = identity.String != ""

	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO places (place_key, identity_key, name, address, website, phone, maps_url, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT DO NOTHING`,
		scraper.PlaceKey(p.MapsURL), identity, p.Name, p.Address, p.Website, p.Phone, p.MapsURL, p.CreatedAt)
	if err != nil {
		return p, false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return p, false, err
	}
	return p, n == 1, nil
}

// All mengembalikan semua data, dari yang paling lama disimpan.
func (s *Store) All() ([]scraper.Place, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `
		SELECT name, address, website, phone, maps_url, created_at
		FROM places ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var places []scraper.Place
	for rows.Next() {
		var p scraper.Place
		if err := rows.Scan(&p.Name, &p.Address, &p.Website, &p.Phone, &p.MapsURL, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.CreatedAt = p.CreatedAt.UTC()
		places = append(places, p)
	}
	return places, rows.Err()
}

// Count mengembalikan jumlah data tersimpan.
func (s *Store) Count() (n int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	err = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM places`).Scan(&n)
	return n, err
}

// identityKey membandingkan isi data tanpa terpengaruh huruf besar/kecil,
// tanda baca, dan spasi. Nama saja tidak cukup karena cabang yang berbeda
// sering bernama sama.
func identityKey(p scraper.Place) string {
	name := normalize(p.Name)
	if name == "" {
		return ""
	}
	if address := normalize(p.Address); address != "" {
		return "alamat|" + name + "|" + address
	}
	if phone := normalizePhone(p.Phone); phone != "" {
		return "telepon|" + name + "|" + phone
	}
	return ""
}

func normalize(s string) string {
	words := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsMark(r)
	})
	return strings.Join(words, " ")
}

// normalizePhone menyamakan penulisan "+62 812-..." dengan "0812...".
func normalizePhone(s string) string {
	digits := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, s)
	if strings.HasPrefix(strings.TrimSpace(s), "+62") {
		return "0" + digits[2:]
	}
	return digits
}
