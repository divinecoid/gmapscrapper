package phonecountry

import (
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// Label names the numbering region of a normalized international number.
func Label(number string) string {
	if len(number) < 7 || len(number) > 15 {
		return ""
	}
	for length := 1; length <= 3; length++ {
		code := number[:length]
		iso, found := regionsByCallingCode[code]
		if !found {
			continue
		}
		if iso == "" {
			return "Internasional (+" + code + ")"
		}
		if region, err := language.ParseRegion(iso); err == nil {
			if name := display.Indonesian.Regions().Name(region); name != "" {
				return name
			}
		}
		return "Internasional (+" + code + ")"
	}
	return ""
}
