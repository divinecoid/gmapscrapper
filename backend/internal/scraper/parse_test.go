package scraper

import "testing"

func TestBuildSearchURL(t *testing.T) {
	got, err := BuildSearchURL(" pabrik / plastik ", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "https://www.google.com/maps/search/pabrik%20%2F%20plastik?hl=id"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}

	lat, lng := -6.1592295, 106.6798958
	got, _ = BuildSearchURL("pabrik", Options{Lat: &lat, Lng: &lng})
	if want := "https://www.google.com/maps/search/pabrik/@-6.1592295,106.6798958,14z?hl=id"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}

	if _, err := BuildSearchURL("  ", Options{}); err == nil {
		t.Error("kata kunci kosong harus error")
	}
}

func TestPlaceKey(t *testing.T) {
	a := "https://www.google.com/maps/place/X/data=!4m7!3m6!1s0x2e69f60980d5cd09:0xcf02c429df9d8c6b!8m2?authuser=0"
	b := "https://www.google.com/maps/place/X+Y/data=!3m1!1s0x2e69f60980d5cd09:0xCF02C429DF9D8C6B!8m2?hl=en"
	if PlaceKey(a) != PlaceKey(b) {
		t.Errorf("tempat yang sama harus punya key sama: %s != %s", PlaceKey(a), PlaceKey(b))
	}
}

func TestCleanText(t *testing.T) {
	icon, nbsp := string(rune(0xe0c8)), string(rune(0xa0))
	if got := cleanText(icon + "\n Jl. Keamanan" + nbsp + "No.228  "); got != "Jl. Keamanan No.228" {
		t.Errorf("got %q", got)
	}
}

func TestCleanWebsite(t *testing.T) {
	cases := map[string]string{
		"http://pancabudi.com/": "http://pancabudi.com/",
		"https://www.google.com/url?q=https://pancabudi.com/&opi=1": "https://pancabudi.com/",
		"/url?q=http://contoh.co.id/":                               "http://contoh.co.id/",
		"https://contoh.com/url?q=abc":                              "https://contoh.com/url?q=abc",
		"javascript:alert(1)":                                       "",
		"":                                                          "",
	}
	for in, want := range cases {
		if got := cleanWebsite(in); got != want {
			t.Errorf("cleanWebsite(%q) = %q, want %q", in, got, want)
		}
	}
}
