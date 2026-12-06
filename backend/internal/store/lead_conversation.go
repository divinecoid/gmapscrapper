package store

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"slices"
	"strings"
)

const leadConversationPageSize = 50

var whatsappPhoneFormat = regexp.MustCompile(`^\+?[0-9][0-9 ()\-.]*$`)

type LeadConversation struct {
	Name       string            `json:"name"`
	Phone      string            `json:"phone"`
	Messages   []WhatsAppMessage `json:"messages"`
	NextBefore string            `json:"nextBefore,omitempty"`
}

func whatsappChatForPhone(phone string) string {
	phone = strings.TrimSpace(phone)
	if !whatsappPhoneFormat.MatchString(phone) {
		return ""
	}

	digits := strings.NewReplacer("+", "", " ", "", "(", "", ")", "", "-", "", ".", "").Replace(phone)
	switch {
	case strings.HasPrefix(phone, "+"):
	case strings.HasPrefix(digits, "00"):
		digits = digits[2:]
	case strings.HasPrefix(digits, "0"):
		digits = "62" + digits[1:]
	case strings.HasPrefix(digits, "62"):
	default:
		return ""
	}
	if len(digits) < 7 || len(digits) > 15 || digits[0] == '0' {
		return ""
	}
	return digits + "@c.us"
}

func (s *Store) LeadConversation(ctx context.Context, id int64, before string) (LeadConversation, error) {
	out := LeadConversation{Messages: []WhatsAppMessage{}}
	err := s.db.QueryRowContext(ctx, `SELECT name, phone FROM places WHERE id=$1`, id).Scan(&out.Name, &out.Phone)
	if errors.Is(err, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if err != nil {
		return out, err
	}
	chat := whatsappChatForPhone(out.Phone)
	if chat == "" {
		return out, nil
	}

	rows, err := s.db.QueryContext(ctx, `
		SELECT message_id, outgoing, sent_at, body, kind
		FROM whatsapp_history CROSS JOIN whatsapp_history_settings
		WHERE chat_id=$1 AND sent_at >= `+whatsappCutoff+`
		  AND ($2 = '' OR (sent_at, bubble_order, message_id) < (
			SELECT sent_at, bubble_order, message_id FROM whatsapp_history WHERE chat_id=$1 AND message_id=$2
		  ))
		ORDER BY sent_at DESC, bubble_order DESC, message_id DESC
		LIMIT $3`, chat, before, leadConversationPageSize+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var message WhatsAppMessage
		if err := rows.Scan(&message.ID, &message.Outgoing, &message.SentAt, &message.Body, &message.Kind); err != nil {
			return out, err
		}
		out.Messages = append(out.Messages, message)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if len(out.Messages) > leadConversationPageSize {
		out.Messages = out.Messages[:leadConversationPageSize]
		out.NextBefore = out.Messages[len(out.Messages)-1].ID
	}
	slices.Reverse(out.Messages)
	return out, nil
}
