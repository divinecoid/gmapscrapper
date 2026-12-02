package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

type WhatsAppTemplate struct {
	ID     int64     `json:"id"`
	Name   string    `json:"name"`
	Intros [3]string `json:"intros"`
}

const whatsappTemplateSchema = `
CREATE TABLE IF NOT EXISTS whatsapp_templates (
	id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	intro_1 TEXT NOT NULL,
	intro_2 TEXT NOT NULL,
	intro_3 TEXT NOT NULL
)`

const seedWhatsAppTemplates = `
INSERT INTO whatsapp_templates (name, intro_1, intro_2, intro_3)
SELECT * FROM (VALUES
	('Perkenalan umum',
	 'Halo kak, kenalin saya Nicholas Tantra dari DIVINE IT Consulting.',
	 'Kami biasa bantu bisnis merapikan proses kerja dan mengurangi biaya operasional lewat sistem dan AI.',
	 'Boleh tahu, sejauh ini penggunaan sistem dan AI di <COMPANY> sudah sampai tahap mana?'),
	('Pekerjaan berulang',
	 'Halo kak, salam kenal. Saya Nicholas Tantra dari DIVINE IT Consulting.',
	 'Kami bantu tim mengurangi pekerjaan berulang dengan sistem yang menyambungkan data dan alur kerja.',
	 'Kalau boleh tanya, di <COMPANY> ada pekerjaan rutin yang masih banyak dikerjakan manual?'),
	('Data dan pelaporan',
	 'Halo, perkenalkan saya Nicholas Tantra dari DIVINE IT Consulting. Boleh saya tanya soal proses kerja timnya?',
	 'Kami bantu perusahaan menyatukan data operasional supaya laporan lebih mudah disiapkan dan dicek.',
	 'Di <COMPANY>, laporan sehari-hari sudah ditarik dari satu sistem atau masih dihimpun dari beberapa sumber?'),
	('Mulai adopsi AI',
	 'Halo kak, Nicholas Tantra di sini dari DIVINE IT Consulting. Salam kenal.',
	 'Kami bantu tim memilih proses yang cocok dibantu AI, lalu menghubungkannya ke sistem kerja yang sudah dipakai.',
	 'Kalau <COMPANY> sedang mengeksplorasi AI, ada proses tertentu yang ingin dicoba terlebih dahulu?')
) AS defaults (name, intro_1, intro_2, intro_3)
WHERE NOT EXISTS (SELECT 1 FROM whatsapp_templates)
ON CONFLICT (name) DO NOTHING`

func (s *Store) WhatsAppTemplates() ([]WhatsAppTemplate, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	rows, err := s.db.QueryContext(ctx, `SELECT id, name, intro_1, intro_2, intro_3 FROM whatsapp_templates ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	templates := []WhatsAppTemplate{}
	for rows.Next() {
		var t WhatsAppTemplate
		if err := rows.Scan(&t.ID, &t.Name, &t.Intros[0], &t.Intros[1], &t.Intros[2]); err != nil {
			return nil, err
		}
		templates = append(templates, t)
	}
	return templates, rows.Err()
}

func (s *Store) SaveWhatsAppTemplate(t WhatsAppTemplate) (WhatsAppTemplate, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	if t.ID == 0 {
		err := s.db.QueryRowContext(ctx, `
			INSERT INTO whatsapp_templates (name, intro_1, intro_2, intro_3)
			VALUES ($1, $2, $3, $4) RETURNING id`, t.Name, t.Intros[0], t.Intros[1], t.Intros[2]).Scan(&t.ID)
		return t, err
	}

	err := s.db.QueryRowContext(ctx, `
		UPDATE whatsapp_templates SET name=$1, intro_1=$2, intro_2=$3, intro_3=$4
		WHERE id=$5 RETURNING id`, t.Name, t.Intros[0], t.Intros[1], t.Intros[2], t.ID).Scan(&t.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

func (s *Store) WhatsAppDrafts(leadID int64) ([3]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var drafts [3]string
	var company string
	err := s.db.QueryRowContext(ctx, `
		WITH ranked AS (
			SELECT intro_1, intro_2, intro_3,
				row_number() OVER (ORDER BY id) - 1 AS slot,
				count(*) OVER () AS total
			FROM whatsapp_templates
		)
		SELECT ranked.intro_1, ranked.intro_2, ranked.intro_3, p.name
		FROM places p JOIN ranked ON ranked.slot = (p.id - 1) % ranked.total
		WHERE p.id = $1`, leadID).Scan(&drafts[0], &drafts[1], &drafts[2], &company)
	if errors.Is(err, sql.ErrNoRows) {
		return drafts, ErrNotFound
	}
	if err != nil {
		return drafts, err
	}
	for i := range drafts {
		drafts[i] = strings.ReplaceAll(drafts[i], "<COMPANY>", strings.TrimSpace(company))
	}
	return drafts, nil
}
