// Package store menyimpan data bisnis ke PostgreSQL dan menolak data yang sudah
// pernah dicatat.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/stdlib"

	"gmapscraper/internal/phonecountry"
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

	// Diisi manual lewat dashboard.
	`ALTER TABLE places ADD COLUMN IF NOT EXISTS getcontact_name TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE places ADD COLUMN IF NOT EXISTS lead_type TEXT NOT NULL DEFAULT 'PENDING'`,
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_constraint
			WHERE conrelid = 'places'::regclass AND conname = 'places_lead_type_check_v3'
		) THEN
			ALTER TABLE places DROP CONSTRAINT IF EXISTS places_lead_type_check,
				DROP CONSTRAINT IF EXISTS places_lead_type_check_v2,
				ADD CONSTRAINT places_lead_type_check_v3
				CHECK (lead_type IN ('PENDING', 'COLD', 'WARM', 'HOT', 'CLOSE WON', 'CLOSE LOST', 'INVALID', 'DO NOT CONTACT'));
		END IF;
	END $$`,
	whatsappTemplateSchema,
	whatsappTemplateDefaultSchema,
	seedWhatsAppTemplates,
	dashboardUsersSchema,
	leadOriginSchema,
	`ALTER TABLE places ADD COLUMN IF NOT EXISTS origin lead_origin NOT NULL DEFAULT 'Google Maps'`,
	whatsappHistorySettingsSchema,
	`ALTER TABLE whatsapp_history_settings DROP COLUMN IF EXISTS enabled`,
	whatsappHistorySchema,
	`CREATE TABLE IF NOT EXISTS whatsapp_chat_phones (chat_id TEXT PRIMARY KEY, phone_chat TEXT NOT NULL UNIQUE)`,
	`INSERT INTO whatsapp_history_settings DEFAULT VALUES ON CONFLICT DO NOTHING`,
	`CREATE INDEX IF NOT EXISTS whatsapp_history_sent_at ON whatsapp_history(sent_at)`,
	`CREATE INDEX IF NOT EXISTS whatsapp_history_chat_order ON whatsapp_history(chat_id, sent_at, bubble_order)`,
	`DO $$
	BEGIN
		IF NOT EXISTS (
			SELECT 1 FROM pg_attribute WHERE attrelid = 'places'::regclass AND attname = 'last_contacted_at' AND NOT attisdropped
		) THEN
			ALTER TABLE places ADD COLUMN last_contacted_at TIMESTAMPTZ;
			UPDATE places SET last_contacted_at = contacted_at WHERE contacted_at IS NOT NULL;
			WITH latest AS (
				SELECT COALESCE(mapping.phone_chat, history.chat_id) AS phone_chat, MAX(history.sent_at) AS sent_at
				FROM whatsapp_history AS history
				LEFT JOIN whatsapp_chat_phones AS mapping ON mapping.chat_id = history.chat_id
				WHERE history.outgoing
				GROUP BY 1
			)
			UPDATE places AS p SET last_contacted_at = latest.sent_at
			FROM latest
			WHERE latest.sent_at > COALESCE(p.last_contacted_at, '-infinity'::timestamptz)
			  AND ` + leadWhatsAppPhoneMatch + `
			  AND ` + leadWhatsAppChat + ` = latest.phone_chat;
		END IF;
	END $$`,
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
	if p.Origin == "" {
		p.Origin = DefaultLeadOrigin
	}
	return s.insertPlace(p, false)
}

func (s *Store) CreateLead(p scraper.Place) (scraper.Place, bool, error) {
	return s.insertPlace(p, true)
}

func (s *Store) insertPlace(p scraper.Place, allowMissingMaps bool) (saved scraper.Place, inserted bool, err error) {
	p.Name = strings.TrimSpace(p.Name)
	p.Address = strings.TrimSpace(p.Address)
	p.Website = strings.TrimSpace(p.Website)
	p.Phone = strings.TrimSpace(p.Phone)
	p.MapsURL = strings.TrimSpace(p.MapsURL)
	if p.Name == "" {
		return p, false, fmt.Errorf("%w: nama bisnis kosong", ErrInvalid)
	}
	if !ValidLeadOrigin(p.Origin) {
		return p, false, ErrInvalid
	}
	if p.MapsURL == "" && !allowMissingMaps {
		return p, false, fmt.Errorf("%w: link Google Maps kosong", ErrInvalid)
	}
	if p.CreatedAt.IsZero() {
		p.CreatedAt = time.Now()
	}
	p.CreatedAt = p.CreatedAt.UTC().Truncate(time.Second)

	var key string
	if p.MapsURL == "" {
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return p, false, err
		}
		key = "manual:" + hex.EncodeToString(id[:])
	} else {
		key = scraper.PlaceKey(p.MapsURL)
	}
	identity := sql.NullString{String: identityKey(p)}
	identity.Valid = identity.String != ""

	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	saved, err = scanPlace(s.db.QueryRowContext(ctx, `
		INSERT INTO places (place_key, identity_key, name, address, website, phone, maps_url, created_at, contacted_at, origin)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT DO NOTHING
		RETURNING `+columns,
		key, identity, p.Name, p.Address, p.Website, p.Phone, p.MapsURL,
		p.CreatedAt, p.ContactedAt, p.Origin))
	if errors.Is(err, sql.ErrNoRows) {
		return p, false, nil
	}
	if err != nil {
		return p, false, err
	}
	return saved, true, nil
}

// Jenis nomor telepon untuk menyaring daftar lead.
const (
	PhoneAll      = ""
	PhoneMobile   = "mobile"   // HP: 08..., 628..., +628...
	PhoneLandline = "landline" // berkode area: 021..., 022..., 0251...
	PhoneVoIP     = "voip"
	PhoneOther    = "other" // hotline seperti 1500xxx atau 0800
	PhoneNone     = "none"  // tidak punya nomor
)

// phoneType classifies normalized numbers. Singapore's series 3 is IP telephony.
const phoneType = `CASE
	WHEN phone !~ '[0-9]' THEN 'none'
	WHEN ` + whatsappNumber + ` ~ '^(628[1235789][0-9]{6,}|65[89][0-9]{7}|601[0-9]{8,9})$' THEN 'mobile'
	WHEN ` + whatsappNumber + ` ~ '^653[0-9]{7}$' THEN 'voip'
	WHEN ` + whatsappNumber + ` ~ '^(62[2-79][0-9]{6,}|656[0-9]{7}|60[3-9][0-9]{7,8})$' THEN 'landline'
	ELSE 'other'
END`

const phoneDigits = `regexp_replace(phone, '[^0-9]', '', 'g')`

// Local Singapore numbers need an address that identifies the country.
// Other foreign numbers should include + or 00 unless already in a recognized international format.
const whatsappNumber = `CASE
	WHEN btrim(phone) !~ '^\+?[0-9(][0-9[:space:]().-]*$' THEN ''
	WHEN ` + phoneDigits + ` ~ '^(00)?620?[1-9][0-9]{6,12}$' THEN regexp_replace(` + phoneDigits + `, '^(00)?620?', '62')
	WHEN btrim(phone) LIKE '+%' THEN ` + phoneDigits + `
	WHEN ` + phoneDigits + ` LIKE '00%' THEN substring(` + phoneDigits + ` FROM 3)
	WHEN ` + phoneDigits + ` ~ '^(65[3689][0-9]{7}|60[1-9][0-9]{7,9})$' THEN ` + phoneDigits + `
	WHEN ` + phoneDigits + ` ~ '^[3689][0-9]{7}$'
		AND address ~* '(^|[^[:alpha:]])singapore([[:space:],]+[0-9]{6})?[,[:space:]]*$' THEN '65' || ` + phoneDigits + `
	WHEN ` + phoneDigits + ` ~ '^0[1-9][0-9]{7,9}$'
		AND address ~* '(^|[^[:alpha:]])malaysia[,[:space:]]*$' THEN '60' || substring(` + phoneDigits + ` FROM 2)
	WHEN ` + phoneDigits + ` ~ '^0[2-9][0-9]{6,12}$'
		AND address !~* '(^|[^[:alpha:]])(singapore|malaysia|thailand|philippines|vietnam|viet nam|brunei|australia)[,[:space:]0-9]*$'
		THEN '62' || substring(` + phoneDigits + ` FROM 2)
	ELSE ''
END`

// columns dan scanPlace harus berurutan sama.
const columnsBeforePhone = `id, name, address, website, `
const columnsAfterPhone = `, maps_url, created_at, contacted_at, last_contacted_at, getcontact_name, lead_type, origin, `
const contactColumns = columnsAfterPhone + phoneType + ", " + whatsappNumber
const columns = columnsBeforePhone + "phone" + contactColumns

func scanPlace(row interface{ Scan(...any) error }) (scraper.Place, error) {
	var p scraper.Place
	var normalizedPhone string
	err := row.Scan(&p.ID, &p.Name, &p.Address, &p.Website, &p.Phone, &p.MapsURL, &p.CreatedAt, &p.ContactedAt, &p.LastContactedAt,
		&p.GetcontactName, &p.LeadType, &p.Origin, &p.PhoneType, &normalizedPhone)
	p.PhoneCountry = phonecountry.Label(normalizedPhone)
	p.CreatedAt = p.CreatedAt.UTC()
	if p.ContactedAt != nil {
		utc := p.ContactedAt.UTC()
		p.ContactedAt = &utc
	}
	if p.LastContactedAt != nil {
		utc := p.LastContactedAt.UTC()
		p.LastContactedAt = &utc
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
	Status                             string // StatusAll, StatusContacted, atau StatusNew
	Search                             string // dicari di nama, alamat, dan telepon
	HidePhoneSearch                    bool
	Name, Address, Getcontact, Website string
	CreatedDay                         string // YYYY-MM-DD di zona Asia/Jakarta
	Phone                              string // PhoneAll atau salah satu jenis nomor
	Country                            string // kode telepon negara, "all" untuk nomor internasional, atau kosong
	NormalizePhone                     bool   // kembalikan nomor internasional untuk WA Companion
	LeadType                           string // kosong berarti semua tipe
	Origin                             string // kosong berarti semua asal
	Limit                              int    // 0 berarti semua
	Offset                             int
}

const leadConditions = `($1 = '' OR name ILIKE $1 OR address ILIKE $1 OR ($2::boolean AND phone ILIKE $1))
  AND ($3 = '' OR lead_type = $3)
  AND ($4 = '' OR origin::text = $4)
  AND ($5 = '' OR name ILIKE $5)
  AND ($6 = '' OR address ILIKE $6)
  AND ($7 = '' OR getcontact_name ILIKE $7)
  AND ($8 = '' OR website ILIKE $8)
  AND ($9 = '' OR (
    created_at >= (NULLIF($9, '')::date::timestamp AT TIME ZONE 'Asia/Jakarta')
    AND created_at < ((NULLIF($9, '')::date + 1)::timestamp AT TIME ZONE 'Asia/Jakarta')
  ))
  AND ($10 = '' OR (` + whatsappNumber + ` ~ '^[1-9][0-9]{6,14}$'
    AND ($10 = 'all' OR left(` + whatsappNumber + `, length($10)) = $10)))`

func (f Filter) queryArgs() []any {
	return []any{searchPattern(f.Search), !f.HidePhoneSearch, f.LeadType, f.Origin,
		searchPattern(f.Name), searchPattern(f.Address), searchPattern(f.Getcontact),
		searchPattern(f.Website), f.CreatedDay, f.Country}
}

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
	selectedColumns := columns
	if f.NormalizePhone {
		selectedColumns = columnsBeforePhone + whatsappNumber + contactColumns
	}
	return s.query(`
		SELECT `+selectedColumns+` FROM places
		WHERE `+leadConditions+`
		  AND ($11 = '' OR ($11 = 'contacted' AND contacted_at IS NOT NULL)
		                OR ($11 = 'new' AND contacted_at IS NULL))
		  AND ($12 = '' OR $12 = `+phoneType+`)
		ORDER BY created_at DESC, id DESC
		LIMIT NULLIF($13::int, 0) OFFSET $14`,
		append(f.queryArgs(), f.Status, f.Phone, f.Limit, f.Offset)...)
}

// Counts adalah jumlah lead untuk tiap pilihan saringan.
type Counts struct {
	// Status berisi "all", "contacted", dan "new", dihitung dengan saringan
	// pencarian, jenis nomor, dan tipe lead.
	Status map[string]int
	// Phone berisi "all" dan tiap jenis nomor, dihitung dengan saringan
	// pencarian, status, dan tipe lead.
	Phone map[string]int
}

// Counts menghitung lead untuk saringan f. Limit dan Offset diabaikan.
func (s *Store) Counts(f Filter) (Counts, error) {
	c := Counts{
		Status: map[string]int{"all": 0, StatusContacted: 0, StatusNew: 0},
		Phone:  map[string]int{"all": 0, PhoneMobile: 0, PhoneLandline: 0, PhoneVoIP: 0, PhoneOther: 0, PhoneNone: 0},
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `
		SELECT contacted_at IS NOT NULL, `+phoneType+`, COUNT(*)
		FROM places WHERE `+leadConditions+`
		GROUP BY 1, 2`, f.queryArgs()...)
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var contacted bool
		var phone string
		var n int
		if err := rows.Scan(&contacted, &phone, &n); err != nil {
			return c, err
		}
		status := StatusNew
		if contacted {
			status = StatusContacted
		}
		if f.Phone == PhoneAll || f.Phone == phone {
			c.Status["all"] += n
			c.Status[status] += n
		}
		if f.Status == StatusAll || f.Status == status {
			c.Phone["all"] += n
			c.Phone[phone] += n
		}
	}
	return c, rows.Err()
}

// ErrNotFound berarti lead dengan ID tersebut tidak ada.
var ErrNotFound = errors.New("data tidak ditemukan")

// SetContacted menandai lead sudah atau belum dihubungi. Menandai ulang yang
// sudah dihubungi tidak mengubah waktu pertamanya.
func (s *Store) SetContacted(id int64, contacted bool) (scraper.Place, error) {
	return s.updateContact(id, contacted, "", false)
}

func (s *Store) MarkInvalidContacted(id int64) (scraper.Place, error) {
	return s.updateContact(id, true, "INVALID", false)
}

// CompleteWhatsAppIntro saves both fields together after the final intro.
func (s *Store) CompleteWhatsAppIntro(id int64) (scraper.Place, error) {
	return s.updateContact(id, true, "COLD", true)
}

func (s *Store) RecordLeadContact(id int64) (scraper.Place, error) {
	return s.updateContact(id, true, "", true)
}

func (s *Store) updateContact(id int64, contacted bool, leadType string, recordAgain bool) (scraper.Place, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	p, err := scanPlace(s.db.QueryRowContext(ctx, `
		UPDATE places
		SET contacted_at = CASE WHEN $2::boolean THEN COALESCE(contacted_at, $3::timestamptz) END,
			last_contacted_at = CASE WHEN $2 AND (contacted_at IS NULL OR $5::boolean)
				THEN GREATEST(last_contacted_at, $3::timestamptz) ELSE last_contacted_at END,
			lead_type = COALESCE(NULLIF($4, ''), lead_type)
		WHERE id = $1
		RETURNING `+columns,
		id, contacted, time.Now().UTC().Truncate(time.Second), leadType, recordAgain))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// SetGetcontactName menyimpan nama Getcontact sebuah lead; nama kosong
// menghapusnya.
func (s *Store) SetGetcontactName(id int64, name string) (scraper.Place, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	p, err := scanPlace(s.db.QueryRowContext(ctx,
		`UPDATE places SET getcontact_name = $2 WHERE id = $1 RETURNING `+columns,
		id, strings.TrimSpace(name)))
	if errors.Is(err, sql.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

func ValidLeadType(leadType string) bool {
	switch leadType {
	case "PENDING", "COLD", "WARM", "HOT", "CLOSE WON", "CLOSE LOST", "INVALID", "DO NOT CONTACT":
		return true
	default:
		return false
	}
}

func (s *Store) SetLeadType(id int64, leadType string) (scraper.Place, error) {
	if !ValidLeadType(leadType) {
		return scraper.Place{}, ErrInvalid
	}
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()
	p, err := scanPlace(s.db.QueryRowContext(ctx,
		`UPDATE places SET lead_type = $2 WHERE id = $1 RETURNING `+columns,
		id, leadType))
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
