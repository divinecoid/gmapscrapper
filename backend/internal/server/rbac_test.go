package server

import (
	"net/http"
	"strings"
	"testing"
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
	expect(sales, "POST", "/api/leads", `{"name":"Booth Selatan","origin":"Expo","phone":"081234567890"}`, 201)
	expect(sales, "POST", "/api/leads", `{"name":"Booth Selatan","origin":"Expo","phone":"081234567890"}`, 409)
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
