package main

import (
	"strings"
	"testing"
)

func TestCheckAccess(t *testing.T) {
	token := strings.Repeat("x", 24)
	cases := []struct {
		addr, token string
		ok          bool
	}{
		{"127.0.0.1:8787", "", true},
		{"localhost:8787", "", true},
		{"[::1]:8787", "", true},
		{"0.0.0.0:8787", "", false},
		{":8787", "", false},
		{"192.168.1.5:8787", "", false},
		{"0.0.0.0:8787", "pendek", false},
		{"0.0.0.0:8787", token, true},
		{"8787", token, false},
	}
	for _, c := range cases {
		if err := checkAccess(c.addr, c.token); (err == nil) != c.ok {
			t.Errorf("checkAccess(%q, %d karakter) = %v", c.addr, len(c.token), err)
		}
	}
}
