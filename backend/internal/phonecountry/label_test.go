package phonecountry

import "testing"

func TestLabel(t *testing.T) {
	for number, want := range map[string]string{
		"6281212345678": "Indonesia",
		"6581234567":    "Singapura",
		"60387654321":   "Malaysia",
		"61412345678":   "Australia",
		"819012345678":  "Jepang",
		"14155550100":   "Internasional (+1)",
		"99912345678":   "",
		"":              "",
	} {
		if got := Label(number); got != want {
			t.Errorf("Label(%q) = %q, want %q", number, got, want)
		}
	}
}
