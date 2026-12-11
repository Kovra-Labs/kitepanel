package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kitepanel/kitepanel/internal/auth"
)

const (
	testSiteKey = "6LcTESTsitekeyAAAAAAAAAAAAAAAAAAAAAAAAAA"
	testSecret  = "6LcTESTsecretBBBBBBBBBBBBBBBBBBBBBBBBBBB"
)

// fakeGoogle answers siteverify: a token "ok-<action>[-<score>]" passes, the secret must match.
func fakeGoogle(t *testing.T, host string) *atomic.Int32 {
	t.Helper()
	calls := &atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = r.ParseForm()
		res := recaptchaResult{Hostname: host}
		tok := r.Form.Get("response")
		switch {
		case r.Form.Get("secret") != testSecret:
			res.Errors = []string{"invalid-input-secret"}
		case strings.HasPrefix(tok, "ok-"):
			parts := strings.Split(tok, "-")
			res.Success, res.Action, res.Score = true, parts[1], 0.9
			if len(parts) > 2 {
				res.Score = 0.1
			}
		default:
			res.Errors = []string{"invalid-input-response"}
		}
		_ = json.NewEncoder(w).Encode(res)
	}))
	t.Cleanup(srv.Close)
	old := recaptchaVerifyURL
	recaptchaVerifyURL = srv.URL
	t.Cleanup(func() { recaptchaVerifyURL = old })
	return calls
}

func (p *testPanel) loginWith(body map[string]string) (int, map[string]any) {
	p.t.Helper()
	body["username"], body["password"] = p.u.Username, p.pw
	tok := p.tok
	p.tok = ""
	w, out := p.do("POST", "/api/auth/login", body)
	if w.Code != 200 {
		p.tok = tok
	}
	return w.Code, out
}

func TestRecaptchaSetupAndLogin(t *testing.T) {
	calls := fakeGoogle(t, "example.com") // httptest requests use Host example.com
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	csp := func() string {
		w, _ := p.do("GET", "/api/health", nil)
		return w.Header().Get("Content-Security-Policy")
	}
	if strings.Contains(csp(), "google") {
		t.Fatal("CSP allows Google before any key is saved")
	}
	if w, _ := p.do("PUT", "/api/settings/recaptcha", map[string]any{"site_key": testSiteKey, "secret": "6LcWRONGsecretCCCCCCCCCCCCCCCCCCCCCCCCC", "min_score": 0.5}); w.Code != 422 {
		t.Fatalf("wrong secret accepted: %d", w.Code)
	}
	if w, _ := p.do("PUT", "/api/settings/recaptcha", map[string]any{"site_key": testSiteKey, "secret": testSecret, "min_score": 0.4}); w.Code != 422 {
		t.Fatalf("odd score accepted: %d", w.Code)
	}
	// New keys are saved off, even when asked on.
	w, out := p.do("PUT", "/api/settings/recaptcha", map[string]any{"site_key": testSiteKey, "secret": testSecret, "min_score": 0.5, "enabled": true})
	if w.Code != 200 || out["enabled"] != false || out["keys_changed"] != true {
		t.Fatalf("save keys: %d %v", w.Code, out)
	}
	if !strings.Contains(csp(), "https://www.google.com/recaptcha/") {
		t.Fatal("CSP does not allow the reCAPTCHA script once keys are saved")
	}
	// The secret is sealed at rest and never sent back.
	var raw string
	p.st.DB.QueryRow(`SELECT value FROM settings WHERE key='recaptcha'`).Scan(&raw)
	if raw == "" || strings.Contains(raw, testSecret) {
		t.Fatalf("secret not sealed: %q", raw)
	}
	if _, g := p.do("GET", "/api/settings/recaptcha", nil); g["secret"] != nil || g["secret_set"] != true || g["site_key"] != testSiteKey {
		t.Fatalf("get: %v", g)
	}
	if _, all := p.do("GET", "/api/settings", nil); all["recaptcha"] != nil {
		t.Fatal("settings list shows the reCAPTCHA record")
	}
	// Turning on needs a working token for this host and action.
	on := map[string]any{"site_key": testSiteKey, "min_score": 0.5, "enabled": true}
	for _, tok := range []string{"", "bad", "ok-login"} {
		on["token"] = tok
		if w, _ := p.do("PUT", "/api/settings/recaptcha", on); w.Code != 422 {
			t.Fatalf("turned on with token %q: %d", tok, w.Code)
		}
	}
	on["token"] = "ok-settings"
	if w, out := p.do("PUT", "/api/settings/recaptcha", on); w.Code != 200 || out["enabled"] != true {
		t.Fatalf("turn on: %d %v", w.Code, out)
	}
	if _, pub := p.do("GET", "/api/settings/public", nil); pub["recaptcha_site_key"] != testSiteKey {
		t.Fatalf("public settings: %v", pub)
	}

	// Sign-in: a good token passes; anything else asks for the image code instead of refusing.
	if code, out := p.loginWith(map[string]string{"recaptcha": "ok-login"}); code != 200 {
		t.Fatalf("good token: %d %v", code, out)
	}
	for _, tok := range []string{"", "bad", "ok-settings", "ok-login-low"} {
		if code, out := p.loginWith(map[string]string{"recaptcha": tok}); code != 401 || out["captcha"] != true {
			t.Fatalf("token %q: %d %v", tok, code, out)
		}
	}
	// A made-up image code is checked, not a way around Google.
	before := calls.Load()
	if code, out := p.loginWith(map[string]string{"captcha_id": "x", "captcha": "12345"}); code != 401 || out["captcha"] != true {
		t.Fatalf("fake image code: %d %v", code, out)
	}
	if calls.Load() != before {
		t.Fatal("a typed code should skip Google")
	}
	// Google down: still only the image code is asked.
	recaptchaVerifyURL = "http://127.0.0.1:1/"
	p.s.forgetRecaptcha()
	if code, out := p.loginWith(map[string]string{"recaptcha": "ok-login"}); code != 401 || out["captcha"] != true {
		t.Fatalf("google down: %d %v", code, out)
	}
}

func TestRecaptchaOwnerOnly(t *testing.T) {
	fakeGoogle(t, "example.com")
	p := newTestPanel(t, auth.RoleAdmin)
	p.login("")
	if w, _ := p.do("GET", "/api/settings/recaptcha", nil); w.Code != 403 {
		t.Fatalf("admin read: %d", w.Code)
	}
	if w, _ := p.do("PUT", "/api/settings/recaptcha", map[string]any{"site_key": testSiteKey, "secret": testSecret, "min_score": 0.5}); w.Code != 403 {
		t.Fatalf("admin write: %d", w.Code)
	}
}

func TestRecaptchaUnreadableIsOff(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	// Sealed with another server's key, as after restoring its backup.
	p.st.SetSettings(t.Context(), map[string]string{recaptchaKey: "not-sealed-here"})
	if _, pub := p.do("GET", "/api/settings/public", nil); pub["recaptcha_site_key"] != nil {
		t.Fatal("unreadable settings turned reCAPTCHA on")
	}
	if code, _ := p.loginWith(map[string]string{}); code != 200 {
		t.Fatalf("login with unreadable settings: %d", code)
	}
}
