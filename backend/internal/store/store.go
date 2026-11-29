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

// migrations dijalankan setiap kali database dibuka, jadi harus aman diulang.
var migrations = []string{
	schema,
	// NULL berarti belum dihubungi.
	`ALTER TABLE places ADD COLUMN IF NOT EXISTS contacted_at TIMESTAMPTZ`,
}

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
	for _, statement := range migrations {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			db.Close()
			return nil, fmt.Errorf("gagal menyiapkan tabel di %s: %w", name, err)
		}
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
	err = s.db.QueryRowContext(ctx, `
		INSERT INTO places (place_key, identity_key, name, address, website, phone, maps_url, created_at, contacted_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
		ON CONFLICT DO NOTHING
		RETURNING id`,
		scraper.PlaceKey(p.MapsURL), identity, p.Name, p.Address, p.Website, p.Phone, p.MapsURL,
		p.CreatedAt, p.ContactedAt).Scan(&p.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	return p, true, nil
}

// columns dan scanPlace harus berurutan sama.
const columns = `id, name, address, website, phone, maps_url, created_at, contacted_at`

func scanPlace(row interface{ Scan(...any) error }) (scraper.Place, error) {
	var p scraper.Place
	err := row.Scan(&p.ID, &p.Name, &p.Address, &p.Website, &p.Phone, &p.MapsURL, &p.CreatedAt, &p.ContactedAt)
	p.CreatedAt = p.CreatedAt.UTC()
	if p.ContactedAt != nil {
		utc := p.ContactedAt.UTC()
		p.ContactedAt = &utc
	}
	return p, err
}

func (s *Store) query(query string, args ...any) ([]scraper.Place, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	places := []scraper.Place{}
	for rows.Next() {
		p, err := scanPlace(rows)
		if err != nil {
			return nil, err
		}
		places = append(places, p)
	}
	return places, rows.Err()
}

// All mengembalikan semua data, dari yang paling lama disimpan.
func (s *Store) All() ([]scraper.Place, error) {
	return s.query(`SELECT ` + columns + ` FROM places ORDER BY created_at, id`)
}

// Status kontak untuk menyaring daftar lead.
const (
	StatusAll       = ""
	StatusContacted = "contacted"
	StatusNew       = "new" // belum dihubungi
)

// Filter menyaring daftar lead.
type Filter struct {
	Status string // StatusAll, StatusContacted, atau StatusNew
	Search string // dicari di nama, alamat, dan telepon
	Limit  int    // 0 berarti semua
	Offset int
}

const searchCondition = `($1 = '' OR name ILIKE $1 OR address ILIKE $1 OR phone ILIKE $1)`

// searchPattern mengubah kata pencarian menjadi pola ILIKE; "%" dan "_" dari
// pengguna dicari apa adanya.
func searchPattern(search string) string {
	search = strings.TrimSpace(search)
	if search == "" {
		return ""
	}
	return "%" + strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(search) + "%"
}

// List mengembalikan lead yang cocok, dari yang paling baru disimpan.
func (s *Store) List(f Filter) ([]scraper.Place, error) {
	return s.query(`
		SELECT `+columns+` FROM places
		WHERE `+searchCondition+`
		  AND ($2 = '' OR ($2 = 'contacted' AND contacted_at IS NOT NULL)
		               OR ($2 = 'new' AND contacted_at IS NULL))
		ORDER BY created_at DESC, id DESC
		LIMIT NULLIF($3::int, 0) OFFSET $4`,
		searchPattern(f.Search), f.Status, f.Limit, f.Offset)
}

// Counts menghitung seluruh lead yang cocok dengan pencarian, dan berapa di
// antaranya yang sudah dihubungi.
func (s *Store) Counts(search string) (all, contacted int, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	err = s.db.QueryRowContext(ctx,
		`SELECT COUNT(*), COUNT(contacted_at) FROM places WHERE `+searchCondition,
		searchPattern(search)).Scan(&all, &contacted)
	return all, contacted, err
}

// ErrNotFound berarti lead dengan ID tersebut tidak ada.
var ErrNotFound = errors.New("data tidak ditemukan")

// SetContacted menandai lead sudah atau belum dihubungi. Menandai ulang yang
// sudah dihubungi tidak mengubah waktu pertamanya.
func (s *Store) SetContacted(id int64, contacted bool) (scraper.Place, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	p, err := scanPlace(s.db.QueryRowContext(ctx, `
		UPDATE places
		SET contacted_at = CASE WHEN $2::boolean THEN COALESCE(contacted_at, $3::timestamptz) END
		WHERE id = $1
		RETURNING `+columns,
		id, contacted, time.Now().UTC().Truncate(time.Second)))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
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
