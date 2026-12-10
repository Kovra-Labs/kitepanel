package api

import (
	"net/http/httptest"
	"testing"
)

func TestPanelHost(t *testing.T) {
	for host, want := range map[string]string{
		"203.0.113.9:58046":  "203.0.113.9",
		"Panel.Example.com":  "panel.example.com",
		"[2001:db8::1]:7800": "2001:db8::1",
		"localhost:7800":     "",
		"127.0.0.1:7800":     "",
		"[::1]:7800":         "",
		"bad_host!":          "",
		"0.0.0.0":            "",
		"evil.com/../x:1":    "",
	} {
		r := httptest.NewRequest("GET", "/api/auth/me", nil)
		r.Host = host
		if got := panelHost(r); got != want {
			t.Errorf("%q: got %q, want %q", host, got, want)
		}
	}
}
