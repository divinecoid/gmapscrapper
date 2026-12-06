package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDashboardRoleRules(t *testing.T) {
	for _, tc := range []struct {
		role, method, route string
		allowed             bool
	}{
		{roleAdmin, "POST", "POST /api/users", true},
		{roleConsultant, "POST", "POST /api/leads", true},
		{roleConsultant, "PATCH", "PATCH /api/leads/{id}", true},
		{roleConsultant, "GET", "GET /api/leads/export", false},
		{roleConsultant, "PATCH", "PATCH /api/whatsapp-history/settings", false},
		{roleConsultant, "POST", "POST /api/users", false},
		{roleViewer, "GET", "GET /api/leads", true},
		{roleViewer, "GET", "GET /api/leads/{id}/conversation", false},
		{roleConsultant, "GET", "GET /api/leads/{id}/conversation", true},
		{roleViewer, "POST", "POST /api/leads", false},
		{roleViewer, "POST", "POST /api/whatsapp-history/messages", false},
		{"", "GET", "GET /api/leads", false},
	} {
		if got := roleAllowed(tc.role, tc.method, tc.route); got != tc.allowed {
			t.Errorf("%s %s: allowed=%t, want %t", tc.role, tc.route, got, tc.allowed)
		}
	}
}

func TestManagedDashboardUsersAndManualLead(t *testing.T) {
	admin, _ := dashboard(t, testPassword)
	if admin.login("admin", testPassword) != http.StatusOK {
		t.Fatal("admin could not log in")
	}
	expect := func(b *browser, method, path, body string, status int) string {
		t.Helper()
		res := b.do(method, path, body)
		if res.Code != status {
			t.Fatalf("%s %s: %d %s", method, path, res.Code, res.Body.String())
		}
		return res.Body.String()
	}
	expect(admin, "POST", "/api/users", `{"username":"sales","password":"a-good-password","role":"consultant"}`, 201)
	sales := &browser{h: admin.h, ip: "203.0.113.8"}
	if sales.login("sales", "a-good-password") != 200 {
		t.Fatal("consultant could not log in")
	}
	const rawPhone = "081234567890"
	var lead struct {
		ID        int64
		Phone     string
		CreatedAt time.Time
	}
	created := expect(sales, "POST", "/api/leads",
		`{"name":"Booth Selatan","origin":"Expo","phone":"081234567890","address":"Jalan Merdeka","website":"https://booth.example"}`, 201)
	if err := json.Unmarshal([]byte(created), &lead); err != nil || lead.Phone != "\u2022\u2022\u2022\u2022 7890" {
		t.Fatalf("unexpected create response: %s (%v)", created, err)
	}
	path := fmt.Sprintf("/api/leads/%d", lead.ID)
	masked := func(body string) {
		t.Helper()
		if strings.Contains(body, rawPhone) || strings.Contains(body, "6281234567890") ||
			!strings.Contains(body, "\u2022\u2022\u2022\u2022 7890") {
			t.Fatalf("unexpected phone in response: %s", body)
		}
	}
	masked(expect(sales, "PATCH", path, `{"getcontactName":"Kontak Booth"}`, 200))
	masked(expect(sales, "GET", path+"/conversation", "", 200))
	expect(sales, "GET", path+"/whatsapp", "", 403)
	expect(sales, "GET", "/api/leads/contacts", "", 403)
	day := lead.CreatedAt.In(time.FixedZone("WIB", 7*60*60)).Format(time.DateOnly)
	filters := "origin=Expo&name=selatan&address=merdeka&getcontact=kontak&website=booth.example&phone=mobile&created=" + day
	masked(expect(sales, "GET", "/api/leads?"+filters, "", 200))
	masked(expect(admin, "GET", "/api/leads/export?format=csv&"+filters, "", 200))
	for _, query := range []string{"q=" + rawPhone, filters + "&q=absent", "origin=Expo&created=2000-01-01"} {
		body := expect(sales, "GET", "/api/leads?"+query, "", 200)
		if !strings.Contains(body, `"total":0`) {
			t.Fatalf("unexpected filter results for %s: %s", query, body)
		}
	}
	expect(sales, "GET", "/api/leads?created=2026-02-30", "", 400)
	if body := expect(admin, "GET", "/api/leads/contacts?origin=Expo", "", 200); !strings.Contains(body, rawPhone) {
		t.Fatalf("admin WhatsApp contacts unavailable: %s", body)
	}
	redirect := admin.do("GET", path+"/whatsapp", "")
	if redirect.Code != 303 || redirect.Header().Get("Location") != "https://wa.me/6281234567890" {
		t.Fatalf("unexpected WhatsApp redirect: %d %s", redirect.Code, redirect.Header().Get("Location"))
	}
	expect(sales, "POST", "/api/leads", `{"name":"Booth Selatan","origin":"Expo","phone":"081234567890","address":"Jalan Merdeka"}`, 409)
	if body := expect(sales, "GET", "/api/leads?origin=Expo", "", 200); !strings.Contains(body, `"origin":"Expo"`) {
		t.Fatal("filtered result lacks manual lead:", body)
	}
	expect(sales, "GET", "/api/users", "", 403)
	expect(admin, "PATCH", "/api/users/sales", `{"role":"viewer","active":true}`, 200)
	expect(sales, "GET", "/api/leads", "", 401)
	if sales.login("sales", "a-good-password") != 200 {
		t.Fatal("viewer could not log in")
	}
	expect(sales, "GET", "/api/leads", "", 200)
	expect(sales, "POST", "/api/leads", `{"name":"Forbidden","origin":"Expo"}`, 403)
	expect(admin, "PATCH", "/api/users/sales", `{"role":"viewer","active":false}`, 200)
	expect(sales, "GET", "/api/leads", "", 401)
}
