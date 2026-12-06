package store

import "testing"

func TestWhatsAppChatForPhone(t *testing.T) {
	for phone, want := range map[string]string{
		"0812-3456-7890":              "6281234567890@c.us",
		"+62 (812) 3456 7890":         "6281234567890@c.us",
		"6281234567890":               "6281234567890@c.us",
		"0062 812 3456 7890":          "6281234567890@c.us",
		"+65 8123 4567":               "6581234567@c.us",
		"081234567890 / 081234567891": "",
		"6281234567890@lid":           "",
		"":                            "",
	} {
		if got := whatsappChatForPhone(phone); got != want {
			t.Errorf("whatsappChatForPhone(%q) = %q, want %q", phone, got, want)
		}
	}
}
