package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"gmapscraper/internal/importer"
	"gmapscraper/internal/scraper"
)

const testToken = "token-percobaan-0123456789abcdef"

func TestTokenMode(t *testing.T) {
	m, _, _ := setup(t, fakeRun)
	h := New(m, Config{Token: testToken})
	public := map[string]string{"Host": "gmaps.example.com"}
	with := func(auth string, extra ...string) map[string]string {
		header := map[string]string{"Host": "gmaps.example.com", "Authorization": auth}
		if len(extra) == 1 {
			header["Origin"] = extra[0]
		}
		return header
	}

	for _, c := range []struct {
		method, path string
		header       map[string]string
		want         int
	}{
		{"GET", "/api/health", public, 200},
		{"GET", "/api/places", public, 401},
		{"GET", "/api/places/export?format=csv", public, 401},
		{"GET", "/api/jobs/current", public, 401},
		{"POST", "/api/jobs", public, 401},
		{"POST", "/api/jobs/current/stop", public, 401},
		{"POST", "/api/places/import", public, 401},
		{"GET", "/api/places", with("Bearer salah"), 401},
		{"GET", "/api/places", with(testToken), 401}, // tanpa "Bearer "
		{"GET", "/api/places", with("Bearer " + testToken), 200},
		{"GET", "/api/places", with("Bearer "+testToken, "chrome-extension://abc"), 200},
		{"GET", "/api/places", with("Bearer "+testToken, "https://evil.example"), 403},
		// Preflight CORS tidak membawa token.
		{"OPTIONS", "/api/jobs", map[string]string{"Origin": "chrome-extension://abc"}, 204},
	} {
		w := call(h, c.method, c.path, "", c.header)
		if w.Code != c.want {
			t.Errorf("%s %s %v: status %d, want %d", c.method, c.path, c.header, w.Code, c.want)
		}
		if c.method == "OPTIONS" && !strings.Contains(w.Header().Get("Access-Control-Allow-Headers"), "Authorization") {
			t.Error("header Authorization harus diizinkan CORS")
		}
	}

	var health struct{ ShowBrowser bool }
	if err := json.Unmarshal(call(h, "GET", "/api/health", "", public).Body.Bytes(), &health); err != nil || health.ShowBrowser {
		t.Errorf("mode server tidak boleh menawarkan jendela browser: %+v %v", health, err)
	}
}

func TestShowBrowserOnlyLocal(t *testing.T) {
	got := make(chan bool, 1)
	run := func(_ context.Context, opt scraper.Options, _ scraper.Events) error {
		got <- opt.ShowBrowser
		return nil
	}
	for token, want := range map[string]bool{"": true, testToken: false} {
		m, _, _ := setup(t, run)
		h := New(m, Config{Token: token})
		header := map[string]string{"Authorization": "Bearer " + token}
		if w := call(h, "POST", "/api/jobs", `{"queries":["a"],"showBrowser":true}`, header); w.Code != 202 {
			t.Fatalf("start: %d %s", w.Code, w.Body)
		}
		wait(t, m)
		if show := <-got; show != want {
			t.Errorf("token %q: ShowBrowser %v, want %v", token, show, want)
		}
	}
}

func TestImportEndpoint(t *testing.T) {
	_, h, db := setup(t, fakeRun)
	csv := "No,Nama Bisnis,Alamat,Website,Nomor Telepon,Link Google Maps\n" +
		"1,A,Jl. A,,,https://www.google.com/maps/place/a/data=!1s0x1:0x1\n"
	asCSV := map[string]string{"Content-Type": "text/csv"}

	for i, want := range []importer.Summary{{Read: 1, Inserted: 1}, {Read: 1, Duplicate: 1}} {
		w := call(h, "POST", "/api/places/import?name=20261129-153840_x.csv", csv, asCSV)
		var got importer.Summary
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || w.Code != 200 || got != want {
			t.Errorf("import ke-%d: %d %s, want %+v", i+1, w.Code, w.Body, want)
		}
	}
	if n, _ := db.Count(); n != 1 {
		t.Errorf("isi database %d", n)
	}

	for _, c := range []struct {
		body   string
		header map[string]string
		want   int
	}{
		{"a,b\n1,2\n", asCSV, http.StatusBadRequest},
		{csv, map[string]string{"Content-Type": "text/plain"}, http.StatusUnsupportedMediaType},
		{csv + strings.Repeat("x", maxImportBytes), asCSV, http.StatusRequestEntityTooLarge},
	} {
		if got := call(h, "POST", "/api/places/import", c.body, c.header).Code; got != c.want {
			t.Errorf("%.20q: status %d, want %d", c.body, got, c.want)
		}
	}
}
