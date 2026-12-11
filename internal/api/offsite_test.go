package api

import (
	"context"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/auth"
)

func TestOffsiteSettingsKeepSecretsSealed(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	form := map[string]any{"enabled": true, "endpoint": "https://s3.eu-central-1.amazonaws.com/", "region": "eu-central-1", "bucket": "my-backups",
		"prefix": "/server-1/", "access_key": "AKIAEXAMPLE123", "secret_key": "super-secret-key-1", "passphrase": "a long passphrase here", "keep": 7}
	if w, _ := p.do("PUT", "/api/backups/offsite", form); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	kv, _ := p.st.Settings(context.Background())
	if strings.Contains(kv[offsiteKey], "super-secret") || strings.Contains(kv[offsiteKey], "AKIAEXAMPLE") {
		t.Fatal("stored unsealed")
	}
	w, out := p.do("GET", "/api/backups/offsite", nil)
	body := w.Body.String()
	if strings.Contains(body, "super-secret") || strings.Contains(body, "long passphrase") || out["secret_key_set"] != true || out["passphrase_set"] != true {
		t.Fatalf("GET leaked or lost secrets: %s", body)
	}
	if out["endpoint"] != "s3.eu-central-1.amazonaws.com" || out["prefix"] != "server-1" {
		t.Fatalf("not normalised: %v", out)
	}
	if w, _ := p.do("GET", "/api/settings", nil); strings.Contains(w.Body.String(), offsiteKey) {
		t.Fatal("settings list includes the off-site blob")
	}
	// Saving without secrets keeps them; jobs get them.
	delete(form, "secret_key")
	delete(form, "passphrase")
	if w, _ := p.do("PUT", "/api/backups/offsite", form); w.Code != 200 {
		t.Fatalf("resave: %d %s", w.Code, w.Body)
	}
	r := p.s.offsiteRemote(context.Background())
	if r == nil || r.SecretKey != "super-secret-key-1" || r.Passphrase != "a long passphrase here" || r.Keep != 7 {
		t.Fatalf("secrets lost: %+v", r)
	}
	form["clear_passphrase"] = true
	p.do("PUT", "/api/backups/offsite", form)
	if r := p.s.offsiteRemote(context.Background()); r.Passphrase != "" {
		t.Fatal("passphrase not cleared")
	}
	// Invalid input and a stale confirmation are refused.
	bad := map[string]any{"endpoint": "169.254.169.254/latest", "bucket": "b", "access_key": "AKIAEXAMPLE123", "secret_key": "x"}
	if w, _ := p.do("PUT", "/api/backups/offsite", bad); w.Code != 422 {
		t.Fatalf("bad endpoint: %d", w.Code)
	}
	p.expireSudo()
	if w, out := p.do("PUT", "/api/backups/offsite", form); w.Code != 403 || out["reauth"] != true {
		t.Fatalf("no sudo: %d", w.Code)
	}
	// Developers have no backup permission.
	d := newTestPanel(t, auth.RoleDeveloper)
	d.login("")
	if w, _ := d.do("GET", "/api/backups/offsite", nil); w.Code != 403 {
		t.Fatalf("developer: %d", w.Code)
	}
}
