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

func (s *Store) LeadWhatsAppNumber(ctx context.Context, id int64) (string, error) {
	var phone string
	err := s.db.QueryRowContext(ctx, "SELECT phone FROM places WHERE id=$1 AND "+phoneType+" = 'mobile'", id).Scan(&phone)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", err
	}
	digits := strings.TrimPrefix(strings.TrimPrefix(normalizePhone(phone), "62"), "0")
	number := "62" + strings.TrimPrefix(digits, "0")
	if len(number) > 15 {
		return "", ErrNotFound
	}
	return number, nil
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

	cursorChat, cursorMessage, hasCursor := strings.Cut(before, "/")
	if before != "" && !hasCursor {
		cursorChat, cursorMessage = chat, before
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT chat_id, message_id, outgoing, sent_at, body, kind
		FROM whatsapp_history CROSS JOIN whatsapp_history_settings
		WHERE chat_id IN ($1, (SELECT chat_id FROM whatsapp_chat_phones WHERE phone_chat=$1)) AND sent_at >= `+whatsappCutoff+`
		  AND ($2 = '' OR (sent_at, bubble_order, chat_id, message_id) < (
			SELECT sent_at, bubble_order, chat_id, message_id FROM whatsapp_history WHERE chat_id=$2 AND message_id=$3
            AND chat_id IN ($1, (SELECT chat_id FROM whatsapp_chat_phones WHERE phone_chat=$1))
		  ))
		ORDER BY sent_at DESC, bubble_order DESC, chat_id DESC, message_id DESC
		LIMIT $4`, chat, cursorChat, cursorMessage, leadConversationPageSize+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var oldestChat string
	for rows.Next() {
		var messageChat string
		var message WhatsAppMessage
		if err := rows.Scan(&messageChat, &message.ID, &message.Outgoing, &message.SentAt, &message.Body, &message.Kind); err != nil {
			return out, err
		}
		if len(out.Messages) == leadConversationPageSize {
			out.NextBefore = oldestChat + "/" + out.Messages[len(out.Messages)-1].ID
			break
		}
		oldestChat = messageChat
		out.Messages = append(out.Messages, message)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	slices.Reverse(out.Messages)
	return out, nil
}
