package scraper

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode"
)

var placeIDPattern = regexp.MustCompile(`!1s(0x[0-9a-fA-F]+:0x[0-9a-fA-F]+)`)

// BuildSearchURL membuat URL pencarian Google Maps. Kalau Lat/Lng diisi,
// pencarian dipusatkan di area tersebut.
func BuildSearchURL(query string, opt Options) (string, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", errors.New("kata kunci kosong")
	}
	u := "https://www.google.com/maps/search/" + url.PathEscape(q)
	if opt.Lat != nil && opt.Lng != nil {
		zoom := opt.Zoom
		if zoom == 0 {
			zoom = 14
		}
		u += fmt.Sprintf("/@%.7f,%.7f,%dz", *opt.Lat, *opt.Lng, zoom)
	}
	return u + "?hl=id", nil
}

// PlaceKey mengembalikan identitas unik sebuah tempat dari URL-nya.
func PlaceKey(raw string) string {
	if m := placeIDPattern.FindStringSubmatch(raw); m != nil {
		return strings.ToLower(m[1])
	}
	if i := strings.IndexByte(raw, '?'); i >= 0 {
		return raw[:i]
	}
	return raw
}

// withLang memaksa bahasa tampilan supaya format datanya konsisten.
func withLang(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	q := u.Query()
	q.Set("hl", "id")
	u.RawQuery = q.Encode()
	return u.String()
}

// cleanText membuang karakter ikon (Private Use Area) dan spasi berlebih.
func cleanText(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Co, r):
			return -1
		case unicode.IsSpace(r):
			return ' '
		case unicode.IsControl(r), unicode.Is(unicode.Cf, r):
			return -1
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

// cleanWebsite membuka link redirect Google (google.com/url?q=...) dan
// menolak skema selain http/https.
func cleanWebsite(raw string) string {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	isGoogleRedirect := u.Path == "/url" && (u.Host == "" || strings.Contains(u.Host, "google."))
	if isGoogleRedirect {
		target := u.Query().Get("q")
		if target == "" {
			target = u.Query().Get("url")
		}
		if u, err = url.Parse(target); err != nil {
			return ""
		}
		raw = target
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return ""
	}
	return raw
}
