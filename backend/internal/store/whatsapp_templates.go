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

type WhatsAppTemplateList struct {
	Templates         []WhatsAppTemplate `json:"templates"`
	DefaultTemplateID *int64             `json:"defaultTemplateId"`
}

const whatsappTemplateDefaultSchema = `
CREATE TABLE IF NOT EXISTS whatsapp_template_default (
	singleton BOOLEAN PRIMARY KEY CHECK (singleton),
	template_id BIGINT REFERENCES whatsapp_templates(id) ON DELETE SET NULL
)`

const whatsappTemplateSchema = `
CREATE TABLE IF NOT EXISTS whatsapp_templates (
	id BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	name TEXT NOT NULL UNIQUE,
	intro_1 TEXT NOT NULL,
	intro_2 TEXT NOT NULL,
	intro_3 TEXT NOT NULL
)`

const seedWhatsAppTemplates = `
WITH initialized AS (
	INSERT INTO whatsapp_template_default (singleton) VALUES (TRUE)
	ON CONFLICT (singleton) DO NOTHING
	RETURNING singleton
)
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
WHERE EXISTS (SELECT 1 FROM initialized) AND NOT EXISTS (SELECT 1 FROM whatsapp_templates)
ON CONFLICT (name) DO NOTHING`

func (s *Store) WhatsAppTemplates() (WhatsAppTemplateList, error) {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	rows, err := s.db.QueryContext(ctx, `
		SELECT t.id, t.name, t.intro_1, t.intro_2, t.intro_3, d.template_id IS NOT NULL
		FROM whatsapp_templates t LEFT JOIN whatsapp_template_default d ON d.template_id = t.id
		ORDER BY t.id`)
	if err != nil {
		return WhatsAppTemplateList{}, err
	}
	defer rows.Close()

	result := WhatsAppTemplateList{Templates: []WhatsAppTemplate{}}
	for rows.Next() {
		var t WhatsAppTemplate
		var isDefault bool
		if err := rows.Scan(&t.ID, &t.Name, &t.Intros[0], &t.Intros[1], &t.Intros[2], &isDefault); err != nil {
			return WhatsAppTemplateList{}, err
		}
		if isDefault {
			result.DefaultTemplateID = &t.ID
		}
		result.Templates = append(result.Templates, t)
	}
	return result, rows.Err()
}

func (s *Store) SetDefaultWhatsAppTemplate(id *int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO whatsapp_template_default (singleton, template_id) VALUES (TRUE, $1)
		ON CONFLICT (singleton) DO UPDATE SET template_id = EXCLUDED.template_id`, id)
	return err
}

func (s *Store) DeleteWhatsAppTemplate(id int64) error {
	ctx, cancel := context.WithTimeout(context.Background(), queryTimeout)
	defer cancel()

	var deletedID int64
	err := s.db.QueryRowContext(ctx, `DELETE FROM whatsapp_templates WHERE id = $1 RETURNING id`, id).Scan(&deletedID)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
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
