package store

import (
	"context"
	"database/sql"
	"time"
)

const whatsappHistorySettingsSchema = `
CREATE TABLE IF NOT EXISTS whatsapp_history_settings (
	singleton BOOLEAN PRIMARY KEY DEFAULT TRUE CHECK (singleton),

	retention_days INTEGER NOT NULL DEFAULT 30 CHECK (retention_days IN (7,14,30,45,60))
)`

const whatsappHistorySchema = `
CREATE TABLE IF NOT EXISTS whatsapp_history (
	chat_id TEXT NOT NULL,
	message_id TEXT NOT NULL,
	outgoing BOOLEAN NOT NULL,
	sent_at TIMESTAMPTZ NOT NULL,
	bubble_order BIGINT NOT NULL,
	body TEXT NOT NULL,
	kind TEXT NOT NULL,
	PRIMARY KEY (chat_id, message_id)
)`

type WhatsAppHistorySettings struct {
	RetentionDays int `json:"retentionDays"`
}

type WhatsAppMessage struct {
	ID       string    `json:"id"`
	Outgoing bool      `json:"outgoing"`
	SentAt   time.Time `json:"sentAt"`
	Body     string    `json:"body"`
	Kind     string    `json:"kind"`
}

type WhatsAppReplyStats struct {
	ContactedToday    int64    `json:"contactedToday"`
	NewToday          int64    `json:"newToday"`
	PendingLeads      int64    `json:"pendingLeads"`
	TotalLeads        int64    `json:"totalLeads"`
	ClientSeconds     *float64 `json:"clientSeconds"`
	ClientReplies     int64    `json:"clientReplies"`
	ConsultantSeconds *float64 `json:"consultantSeconds"`
	ConsultantReplies int64    `json:"consultantReplies"`
}

const whatsappCutoff = `CURRENT_TIMESTAMP - retention_days * INTERVAL '24 hours'`

func (s *Store) WhatsAppHistorySettings(ctx context.Context) (settings WhatsAppHistorySettings, err error) {
	err = s.db.QueryRowContext(ctx, `SELECT retention_days FROM whatsapp_history_settings`).Scan(&settings.RetentionDays)
	return
}

func (s *Store) SetWhatsAppHistorySettings(ctx context.Context, settings WhatsAppHistorySettings) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE whatsapp_history_settings SET retention_days = $1`, settings.RetentionDays); err != nil {
		return 0, err
	}
	deleted, err := deleteExpiredWhatsAppHistory(ctx, tx)
	if err != nil {
		return 0, err
	}
	return deleted, tx.Commit()
}

func deleteExpiredWhatsAppHistory(ctx context.Context, tx *sql.Tx) (int64, error) {
	result, err := tx.ExecContext(ctx, `DELETE FROM whatsapp_history USING whatsapp_history_settings WHERE sent_at < `+whatsappCutoff)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *Store) PruneWhatsAppHistory(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var days int
	if err := tx.QueryRowContext(ctx, `SELECT retention_days FROM whatsapp_history_settings FOR SHARE`).Scan(&days); err != nil {
		return err
	}
	if _, err := deleteExpiredWhatsAppHistory(ctx, tx); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SaveWhatsAppHistory(ctx context.Context, chat string, messages []WhatsAppMessage) error {
	return s.SaveWhatsAppCapture(ctx, chat, "", messages)
}

const leadWhatsAppPhoneMatch = `p.phone ~ '^[[:space:]]*[+]?[0-9][0-9 ().-]*[[:space:]]*$'`

const leadWhatsAppChat = `CASE
			WHEN btrim(p.phone) LIKE '+%' THEN regexp_replace(p.phone, '[^0-9]', '', 'g')
			WHEN btrim(p.phone) LIKE '00%' THEN substr(regexp_replace(p.phone, '[^0-9]', '', 'g'), 3)
			WHEN btrim(p.phone) LIKE '0%' THEN '62' || substr(regexp_replace(p.phone, '[^0-9]', '', 'g'), 2)
			ELSE regexp_replace(p.phone, '[^0-9]', '', 'g')
		  END || '@c.us'`

func (s *Store) SaveWhatsAppCapture(ctx context.Context, chat, phoneChat string, messages []WhatsAppMessage) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var cutoff time.Time
	err = tx.QueryRowContext(ctx, `SELECT `+whatsappCutoff+` FROM whatsapp_history_settings FOR SHARE`).Scan(&cutoff)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, chat); err != nil {
		return err
	}

	if phoneChat != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO whatsapp_chat_phones(chat_id, phone_chat)
			VALUES ($1, $2) ON CONFLICT DO NOTHING`, chat, phoneChat); err != nil {
			return err
		}
	}

	// Existing bubbles anchor late arrivals and history loaded by scrolling.
	var previous WhatsAppMessage
	for i, message := range messages {
		if message.SentAt.Before(cutoff) {
			continue
		}
		var position int64
		err := tx.QueryRowContext(ctx, `SELECT bubble_order FROM whatsapp_history WHERE chat_id=$1 AND message_id=$2`, chat, message.ID).Scan(&position)
		if err == nil {
			previous = message
			continue
		}
		if err != sql.ErrNoRows {
			return err
		}

		if previous.SentAt.Equal(message.SentAt) {
			err = tx.QueryRowContext(ctx, `SELECT bubble_order + 1 FROM whatsapp_history WHERE chat_id=$1 AND message_id=$2`, chat, previous.ID).Scan(&position)
		} else {
			err = tx.QueryRowContext(ctx, `SELECT COALESCE(
				(SELECT bubble_order FROM whatsapp_history WHERE chat_id=$1 AND sent_at=$2 AND message_id = ANY($3)
				 ORDER BY bubble_order LIMIT 1),
				(SELECT MAX(bubble_order) + 1 FROM whatsapp_history WHERE chat_id=$1 AND sent_at=$2), 1)`,
				chat, message.SentAt, followingWhatsAppIDs(messages[i+1:], message.SentAt)).Scan(&position)
		}
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE whatsapp_history SET bubble_order=bubble_order+1
			WHERE chat_id=$1 AND sent_at=$2 AND bubble_order >= $3`, chat, message.SentAt, position); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO whatsapp_history
			(chat_id,message_id,outgoing,sent_at,bubble_order,body,kind) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
			chat, message.ID, message.Outgoing, message.SentAt, position, message.Body, message.Kind); err != nil {
			return err
		}
		previous = message
	}
	// Use the latest outgoing message, including captures retried after a phone mapping is learned.
	// GREATEST preserves manual follow-ups and prevents backfill from moving the timestamp backwards.
	if _, err := tx.ExecContext(ctx, `
		WITH target AS (
			SELECT COALESCE((SELECT phone_chat FROM whatsapp_chat_phones WHERE chat_id=$1),
			                CASE WHEN $1 LIKE '%@c.us' THEN $1 END) AS phone_chat,
			       MAX(sent_at) AS sent_at
			FROM whatsapp_history WHERE chat_id=$1 AND outgoing AND sent_at >= $2
		)
		UPDATE places AS p SET last_contacted_at = target.sent_at
		FROM target
		WHERE target.sent_at > COALESCE(p.last_contacted_at, '-infinity'::timestamptz)
		  AND `+leadWhatsAppPhoneMatch+`
		  AND `+leadWhatsAppChat+` = target.phone_chat`, chat, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}

func followingWhatsAppIDs(messages []WhatsAppMessage, sentAt time.Time) []string {
	ids := []string{}
	for _, message := range messages {
		if !message.SentAt.Equal(sentAt) {
			break
		}
		ids = append(ids, message.ID)
	}
	return ids
}

func (s *Store) WhatsAppReplyStats(ctx context.Context) (stats WhatsAppReplyStats, err error) {
	err = s.db.QueryRowContext(ctx, `
		WITH turns AS (
			SELECT outgoing, sent_at,
				LAG(outgoing) OVER chat AS previous_side,
				LAG(sent_at) OVER chat AS previous_time
			FROM whatsapp_history CROSS JOIN whatsapp_history_settings
			WHERE sent_at >= `+whatsappCutoff+`
			WINDOW chat AS (PARTITION BY chat_id ORDER BY sent_at, bubble_order, message_id)
		)
		SELECT AVG(EXTRACT(EPOCH FROM sent_at - previous_time)) FILTER (WHERE NOT outgoing),
		       COUNT(*) FILTER (WHERE NOT outgoing),
		       AVG(EXTRACT(EPOCH FROM sent_at - previous_time)) FILTER (WHERE outgoing),
		       COUNT(*) FILTER (WHERE outgoing)
		FROM turns WHERE outgoing <> previous_side
	`).Scan(&stats.ClientSeconds, &stats.ClientReplies, &stats.ConsultantSeconds, &stats.ConsultantReplies)
	if err != nil {
		return
	}
	err = s.db.QueryRowContext(ctx, `
		WITH bounds AS (SELECT date_trunc('day', now(), 'Asia/Jakarta') AS start_at)
		SELECT COUNT(*) FILTER (WHERE last_contacted_at BETWEEN start_at AND now()),
		       COUNT(*) FILTER (WHERE created_at BETWEEN start_at AND now()),
		       COUNT(*) FILTER (WHERE contacted_at IS NULL), COUNT(*)
		FROM places CROSS JOIN bounds
	`).Scan(&stats.ContactedToday, &stats.NewToday, &stats.PendingLeads, &stats.TotalLeads)
	return
}
