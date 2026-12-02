package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gmapscraper/internal/scraper"
)

const testPassword = "rahasia-percobaan"

// browser meniru halaman dashboard yang dibuka di https://leads.example.com.
type browser struct {
	h      http.Handler
	cookie *http.Cookie
	ip     string
}

func (b *browser) do(method, path, body string, header ...string) *httptest.ResponseRecorder {
	h := map[string]string{"Host": "leads.example.com", "X-Real-IP": b.ip}
	if method != "GET" {
		h["Origin"] = "https://leads.example.com"
	}
	if b.cookie != nil {
		h["Cookie"] = b.cookie.Name + "=" + b.cookie.Value
	}
	if body != "" {
		h["Content-Type"] = "application/json"
	}
	for i := 0; i+1 < len(header); i += 2 {
		h[header[i]] = header[i+1]
	}
	r := httptest.NewRequest(method, "http://leads.example.com"+path, strings.NewReader(body))
	r.RemoteAddr = "172.18.0.1:5555" // dari reverse proxy
	for k, v := range h {
		if k == "Host" {
			r.Host = v
			continue
		}
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	if cookies := w.Result().Cookies(); len(cookies) == 1 {
		b.cookie = cookies[0]
	}
	return w
}

func (b *browser) login(user, password string) int {
	body, _ := json.Marshal(map[string]string{"username": user, "password": password})
	return b.do("POST", "/api/auth/login", string(body)).Code
}

func dashboard(t *testing.T, password string) (*browser, *Manager) {
	t.Helper()
	m, _, db := setup(t, fakeRun)
	if _, _, err := db.Insert(scraper.Place{Name: "A", MapsURL: "https://x/!1s0x1:0x1"}); err != nil {
		t.Fatal(err)
	}
	h := New(m, Config{Token: testToken, AdminUser: "admin", AdminPassword: password})
	return &browser{h: h, ip: "203.0.113.7"}, m
}

func TestPageIsPublicDataIsNot(t *testing.T) {
	b, _ := dashboard(t, testPassword)
	for path, contains := range map[string]string{"/": "login-form", "/app.js": "/api/leads", "/app.css": "{"} {
		w := b.do("GET", path, "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), contains) {
			t.Errorf("%s: %d", path, w.Code)
		}
		if w.Header().Get("Content-Security-Policy") == "" || w.Header().Get("Strict-Transport-Security") == "" {
			t.Errorf("%s: header keamanan tidak ada", path)
		}
	}
	if w := b.do("GET", "/tidak-ada", ""); w.Code != 404 {
		t.Errorf("halaman tidak ada: %d", w.Code)
	}
	for _, path := range []string{"/api/leads", "/api/leads/export?format=csv", "/api/places", "/api/jobs/current"} {
		if w := b.do("GET", path, ""); w.Code != 401 {
			t.Errorf("tanpa login %s: %d", path, w.Code)
		}
	}
	if w := b.do("PATCH", "/api/leads/1", `{"contacted":true}`); w.Code != 401 {
		t.Errorf("PATCH tanpa login: %d", w.Code)
	}
}

func TestLoginFlow(t *testing.T) {
	b, _ := dashboard(t, testPassword)
	if got := b.login("admin", "salah"); got != 401 {
		t.Fatalf("password salah: %d", got)
	}
	if got := b.login("Admin2", testPassword); got != 401 {
		t.Fatalf("username salah: %d", got)
	}
	if b.cookie != nil {
		t.Fatal("login gagal tidak boleh memberi cookie")
	}
	if got := b.login("admin", testPassword); got != 200 {
		t.Fatalf("login: %d", got)
	}
	c := b.cookie
	if c == nil || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode || c.MaxAge <= 0 {
		t.Fatalf("cookie: %+v", c)
	}
	if w := b.do("GET", "/api/auth/me", ""); !strings.Contains(w.Body.String(), `"authenticated":true`) {
		t.Errorf("me: %s", w.Body)
	}
	if w := b.do("GET", "/api/leads", ""); w.Code != 200 {
		t.Errorf("leads: %d %s", w.Code, w.Body)
	}

	// Cookie saja tidak cukup untuk mengubah data dari halaman lain.
	for _, origin := range []string{"", "https://abc.example.com", "http://leads.example.com", "chrome-extension://lain"} {
		if w := b.do("PATCH", "/api/leads/1", `{"contacted":true}`, "Origin", origin); w.Code != 403 {
			t.Errorf("origin %q: %d", origin, w.Code)
		}
	}

	stolen := *b.cookie
	if w := b.do("POST", "/api/auth/logout", ""); w.Code != 200 || b.cookie.MaxAge >= 0 {
		t.Errorf("logout: %d %+v", w.Code, b.cookie)
	}
	b.cookie = &stolen
	if w := b.do("GET", "/api/leads", ""); w.Code != 401 {
		t.Errorf("cookie lama setelah logout: %d", w.Code)
	}
}

func TestExtensionSession(t *testing.T) {
	a := newAuth("admin", testPassword)
	now := time.Now()
	a.now = func() time.Time { return now }
	mux := http.NewServeMux()
	a.register(mux, false)
	mux.HandleFunc("PATCH /api/leads/1", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	b := &browser{h: guard(testToken, a, mux), ip: "203.0.113.7"}
	const origin = "chrome-extension://test"
	me := b.do("GET", "/api/auth/me", "", "Origin", origin)
	var capabilities struct{ ExtensionLogin bool }
	if err := json.Unmarshal(me.Body.Bytes(), &capabilities); err != nil || me.Code != http.StatusOK || !capabilities.ExtensionLogin {
		t.Fatalf("fitur login ekstensi: status %d, err %v, body %s", me.Code, err, me.Body)
	}
	login := func() string {
		t.Helper()
		w := b.do("POST", "/api/auth/extension/login", `{"username":"admin","password":"`+testPassword+`"}`, "Origin", origin)
		var session struct{ Session string }
		if err := json.Unmarshal(w.Body.Bytes(), &session); err != nil || w.Code != http.StatusOK || len(session.Session) != 64 || b.cookie != nil {
			t.Fatalf("login ekstensi: status %d, err %v, cookie %v", w.Code, err, b.cookie != nil)
		}
		return session.Session
	}
	update := func(token string) int {
		return b.do("PATCH", "/api/leads/1", `{"contacted":true}`, "Origin", origin, "Authorization", "Session "+token).Code
	}
	if got := b.do("POST", "/api/auth/extension/login", `{"username":"admin","password":"salah"}`, "Origin", origin).Code; got != 401 {
		t.Fatalf("password salah: status %d", got)
	}
	token := login()
	if got := update(token); got != 204 {
		t.Fatalf("sesi ekstensi: status %d", got)
	}
	if got := b.do("PATCH", "/api/leads/1", `{"contacted":true}`, "Origin", origin, "Authorization", token).Code; got != 401 {
		t.Fatalf("sesi tanpa skema: status %d", got)
	}
	b.cookie = &http.Cookie{Name: sessionCookie, Value: token}
	if got := b.do("PATCH", "/api/leads/1", `{"contacted":true}`).Code; got != 401 {
		t.Fatalf("sesi ekstensi dipakai sebagai cookie: status %d", got)
	}
	b.cookie = nil
	if got := b.do("POST", "/api/auth/extension/logout", "", "Origin", origin, "Authorization", "Session "+token).Code; got != 200 {
		t.Fatalf("logout: status %d", got)
	}
	if got := update(token); got != 401 {
		t.Fatalf("sesi lama setelah logout: status %d", got)
	}
	token = login()
	now = now.Add(sessionTTL + time.Second)
	if got := update(token); got != 401 {
		t.Fatalf("sesi kedaluwarsa: status %d", got)
	}
}

func TestMarkContacted(t *testing.T) {
	b, _ := dashboard(t, testPassword)
	b.login("admin", testPassword)

	type list struct {
		Items  []scraper.Place
		Total  int
		Counts map[string]int
	}
	get := func(query string) (l list) {
		w := b.do("GET", "/api/leads"+query, "")
		if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || w.Code != 200 {
			t.Fatal(w.Code, w.Body, err)
		}
		return l
	}
	before := get("?status=new")
	if before.Total != 1 || len(before.Items) != 1 || before.Items[0].ContactedAt != nil {
		t.Fatalf("awal: %+v", before)
	}
	path := "/api/leads/" + strings.TrimSpace(string(mustJSON(before.Items[0].ID)))

	if w := b.do("PATCH", path, `{"contacted":true}`); w.Code != 200 || !strings.Contains(w.Body.String(), `"contactedAt":"`) {
		t.Fatalf("tandai: %d %s", w.Code, w.Body)
	}
	after := get("?status=contacted")
	if after.Total != 1 || after.Counts["new"] != 0 || after.Counts["contacted"] != 1 || get("?status=new").Total != 0 {
		t.Errorf("setelah ditandai: %+v", after)
	}
	csv := b.do("GET", "/api/leads/export?format=csv&status=contacted", "").Body.String()
	stamp := after.Items[0].ContactedAt.Local().Format("2006-01-02 15:04:05")
	if !strings.Contains(csv, "Dihubungi") || !strings.Contains(csv, stamp) {
		t.Errorf("export: %s", csv)
	}
	if w := b.do("GET", "/api/leads/export?format=csv&status=new", ""); w.Code != 404 {
		t.Errorf("export kosong: %d", w.Code)
	}
	if w := b.do("PATCH", path, `{"contacted":false}`); w.Code != 200 || get("?status=new").Total != 1 {
		t.Errorf("batal: %d", w.Code)
	}

	for _, c := range []struct {
		method, path, body string
		want               int
	}{
		{"PATCH", path, `{}`, 400},
		{"PATCH", path, `{"contacted":"ya"}`, 400},
		{"PATCH", "/api/leads/999999", `{"contacted":true}`, 404},
		{"PATCH", "/api/leads/abc", `{"contacted":true}`, 404},
		{"GET", "/api/leads?status=x", "", 400},
		{"GET", "/api/leads?phone=x", "", 400},
		{"GET", "/api/leads?phone=mobile", "", 200},
		{"GET", "/api/leads?phone=all", "", 200},
		// Data percobaan tidak punya nomor.
		{"GET", "/api/leads/export?format=csv&phone=none", "", 200},
		{"GET", "/api/leads/export?format=csv&phone=mobile", "", 404},
		{"GET", "/api/leads?page=0", "", 400},
		{"GET", "/api/leads?q=%00", "", 400},
		{"GET", "/api/leads?page=9", "", 200},
	} {
		if w := b.do(c.method, c.path, c.body); w.Code != c.want {
			t.Errorf("%s %s %s: %d, want %d", c.method, c.path, c.body, w.Code, c.want)
		}
	}
}

func mustJSON(v any) []byte {
	b, _ := json.Marshal(v)
	return b
}

func TestLoginRateLimit(t *testing.T) {
	m, _, _ := setup(t, fakeRun)
	a := newAuth("admin", testPassword)
	now := time.Now()
	a.now = func() time.Time { return now }
	mux := http.NewServeMux()
	a.register(mux, false)
	h := guard(testToken, a, mux)
	_ = m

	attacker := &browser{h: h, ip: "198.51.100.1"}
	for range maxFailuresPerIP {
		if got := attacker.login("admin", "salah"); got != 401 {
			t.Fatalf("percobaan: %d", got)
		}
	}
	if got := attacker.login("admin", testPassword); got != 429 {
		t.Errorf("setelah batas, password benar pun ditolak: %d", got)
	}
	if got := (&browser{h: h, ip: "198.51.100.2"}).login("admin", testPassword); got != 200 {
		t.Errorf("IP lain tetap bisa login: %d", got)
	}
	now = now.Add(loginWindow + time.Second)
	if got := attacker.login("admin", testPassword); got != 200 {
		t.Errorf("setelah jendela waktu lewat: %d", got)
	}
	// Sesi kedaluwarsa.
	now = now.Add(sessionTTL + time.Second)
	if w := attacker.do("GET", "/api/leads", ""); w.Code != 401 {
		t.Errorf("sesi kedaluwarsa: %d", w.Code)
	}
}

func TestLoginDisabledWithoutStrongPassword(t *testing.T) {
	for _, password := range []string{"", "pendek"} {
		b, _ := dashboard(t, password)
		if got := b.login("admin", password); got != 503 {
			t.Errorf("password %q: %d", password, got)
		}
		if w := b.do("GET", "/api/auth/me", ""); !strings.Contains(w.Body.String(), `"loginEnabled":false`) {
			t.Errorf("me: %s", w.Body)
		}
	}
}

func TestClientIP(t *testing.T) {
	for _, c := range []struct{ remote, header, want string }{
		{"172.18.0.1:1", "203.0.113.9", "203.0.113.9"},
		{"203.0.113.50:1", "10.0.0.1", "203.0.113.50"}, // header dari internet diabaikan
		{"127.0.0.1:1", "bukan-ip", "127.0.0.1"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		r.Header.Set("X-Real-IP", c.header)
		if got := clientIP(r); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}

func TestEditGetcontactName(t *testing.T) {
	b, _ := dashboard(t, testPassword)
	if w := b.do("PATCH", "/api/leads/1", `{"getcontactName":"Budi"}`); w.Code != 401 {
		t.Errorf("tanpa login: %d", w.Code)
	}
	b.login("admin", testPassword)

	lead := func() scraper.Place {
		var l struct{ Items []scraper.Place }
		w := b.do("GET", "/api/leads", "")
		if err := json.Unmarshal(w.Body.Bytes(), &l); err != nil || len(l.Items) != 1 {
			t.Fatal(w.Code, w.Body, err)
		}
		return l.Items[0]
	}
	path := "/api/leads/" + string(mustJSON(lead().ID))
	body := func(name string) string { return `{"getcontactName":` + string(mustJSON(name)) + `}` }

	longest := strings.Repeat("é", maxNameLength)
	for _, name := range []string{"  Pak Budi <Gudang>  ", longest, ""} {
		if w := b.do("PATCH", path, body(name)); w.Code != 200 {
			t.Fatalf("%q: %d %s", name, w.Code, w.Body)
		}
		if got := lead(); got.GetcontactName != strings.TrimSpace(name) || got.ContactedAt != nil {
			t.Errorf("%q tersimpan sebagai %+v", name, got)
		}
	}
	for _, c := range []struct {
		path, body string
		want       int
	}{
		{path, body(longest + "a"), 400},
		{path, body("a\x00b"), 400},
		{path, `{"getcontactName":1}`, 400},
		{path, `{"getcontactName":null}`, 400},
		{path, `{"getcontactName":"x","contacted":true}`, 400},
		{"/api/leads/999999", body("x"), 404},
	} {
		if w := b.do("PATCH", c.path, c.body); w.Code != c.want {
			t.Errorf("%s %s: %d, want %d", c.path, c.body, w.Code, c.want)
		}
	}
	if got := lead(); got.GetcontactName != "" || got.ContactedAt != nil {
		t.Errorf("permintaan yang ditolak tidak boleh mengubah data: %+v", got)
	}
}
