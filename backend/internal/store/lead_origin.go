package store

import (
	"context"
	"database/sql"
	"errors"

	"gmapscraper/internal/scraper"
)

const leadOriginSchema = `
DO $$ BEGIN
 CREATE TYPE lead_origin AS ENUM ('Google Maps', 'Business Meeting', 'Expo', 'Relasi', 'Website', 'Media Sosial', 'Lainnya');
EXCEPTION WHEN duplicate_object THEN NULL;
END $$`

const DefaultLeadOrigin = "Google Maps"

func ValidLeadOrigin(origin string) bool {
	switch origin {
	case DefaultLeadOrigin, "Business Meeting", "Expo", "Relasi", "Website", "Media Sosial", "Lainnya":
		return true
	default:
		return false
	}
}

func (s *Store) SetLeadOrigin(ctx context.Context, id int64, origin string) (scraper.Place, error) {
	lead, err := scanPlace(s.db.QueryRowContext(ctx, `UPDATE places SET origin=$1 WHERE id=$2 RETURNING `+columns, origin, id))
	if errors.Is(err, sql.ErrNoRows) {
		return lead, ErrNotFound
	}
	return lead, err
}
