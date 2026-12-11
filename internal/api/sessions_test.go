package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/config"
	"github.com/kitepanel/kitepanel/internal/hub"
	"github.com/kitepanel/kitepanel/internal/secure"
	"github.com/kitepanel/kitepanel/internal/store"
)

type testPanel struct {
	t   *testing.T
	s   *Server
	st  *store.Store
	h   http.Handler
	u   *store.User
	pw  string
	tok string // session cookie value
	csr string
}

func newTestPanel(t *testing.T, role string) *testPanel {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	sealer, err := secure.LoadSealer(dir)
	if err != nil {
		t.Fatal(err)
	}
	s := New(Options{Config: &config.Config{}, Store: st, Hub: hub.New(st), Sealer: sealer})
	pw := "correct-horse-battery-9"
	hash, _ := auth.HashPassword(pw)
	u := &store.User{Username: "alice", PasswordHash: hash, Role: role}
	if err := st.CreateUser(context.Background(), u); err != nil {
		t.Fatal(err)
	}
	return &testPanel{t: t, s: s, st: st, h: s.Handler(), u: u, pw: pw}
}

func (p *testPanel) do(method, path string, body any) (*httptest.ResponseRecorder, map[string]any) {
	p.t.Helper()
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	r := httptest.NewRequest(method, path, rd)
	r.RemoteAddr = "203.0.113.7:5000"
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if p.tok != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: p.tok})
	}
	if p.csr != "" {
		r.Header.Set("X-CSRF-Token", p.csr)
	}
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie {
			p.tok = c.Value
		}
	}
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

func (p *testPanel) login(code string) {
	p.t.Helper()
	w, out := p.do("POST", "/api/auth/login", map[string]string{"username": p.u.Username, "password": p.pw})
	if w.Code != 200 {
		p.t.Fatalf("login: %d %v", w.Code, out)
	}
	if out["mfa"] == true {
		if w, out := p.do("POST", "/api/auth/2fa/verify", map[string]string{"code": code}); w.Code != 200 {
			p.t.Fatalf("2fa: %d %v", w.Code, out)
		}
	}
	_, me := p.do("GET", "/api/auth/me", nil)
	p.csr, _ = me["csrf"].(string)
}

// expireSudo makes the session's last re-authentication older than the sudo window.
func (p *testPanel) expireSudo() {
	_, err := p.st.DB.Exec(`UPDATE sessions SET reauth_at=? WHERE token_hash=?`, time.Now().Add(-sudoWindow-time.Minute).Unix(), secure.Hash(p.tok))
	if err != nil {
		p.t.Fatal(err)
	}
}

func TestSudoModeGuardsSensitiveActions(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	// A fresh sign-in counts as a recent confirmation.
	if w, _ := p.do("PUT", "/api/settings", map[string]string{"session_hours": "8"}); w.Code != 200 {
		t.Fatalf("fresh login: %d", w.Code)
	}
	p.expireSudo()
	w, out := p.do("PUT", "/api/settings", map[string]string{"session_hours": "9"})
	if w.Code != 403 || out["reauth"] != true {
		t.Fatalf("want reauth 403, got %d %v", w.Code, out)
	}
	if w, _ := p.do("POST", "/api/auth/reauth", map[string]string{"password": "wrong"}); w.Code != 422 {
		t.Fatalf("wrong password: %d", w.Code)
	}
	if w, _ := p.do("POST", "/api/auth/reauth", map[string]string{"password": p.pw}); w.Code != 200 {
		t.Fatalf("reauth: %d", w.Code)
	}
	if w, _ := p.do("PUT", "/api/settings", map[string]string{"session_hours": "9"}); w.Code != 200 {
		t.Fatalf("after reauth: %d", w.Code)
	}
}

func TestReauthIsRateLimited(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	p.login("")
	for range 5 {
		p.do("POST", "/api/auth/reauth", map[string]string{"password": "nope"})
	}
	if w, _ := p.do("POST", "/api/auth/reauth", map[string]string{"password": p.pw}); w.Code != 429 {
		t.Fatalf("want 429, got %d", w.Code)
	}
}

func enableTOTP(t *testing.T, p *testPanel) (secret string, codes []string) {
	t.Helper()
	_, out := p.do("POST", "/api/auth/2fa/setup", map[string]string{})
	secret, _ = out["secret"].(string)
	code := totpNow(secret)
	w, out := p.do("POST", "/api/auth/2fa/enable", map[string]string{"code": code})
	if w.Code != 200 {
		t.Fatalf("enable: %d %v", w.Code, out)
	}
	for _, c := range out["recovery_codes"].([]any) {
		codes = append(codes, c.(string))
	}
	if len(codes) != auth.RecoveryCodeCount {
		t.Fatalf("got %d recovery codes", len(codes))
	}
	return secret, codes
}

func totpNow(secret string) string { return auth.TOTPCode(secret, time.Now()) }

func TestRecoveryCodeSignsInOnce(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	_, codes := enableTOTP(t, p)
	p.do("POST", "/api/auth/logout", nil)
	p.tok, p.csr = "", ""
	p.login(codes[0])
	_, me := p.do("GET", "/api/auth/me", nil)
	if me["recovery_codes_left"] != float64(auth.RecoveryCodeCount-1) {
		t.Fatalf("codes left: %v", me["recovery_codes_left"])
	}
	// The same code cannot be used twice.
	p.tok, p.csr = "", ""
	p.do("POST", "/api/auth/login", map[string]string{"username": p.u.Username, "password": p.pw})
	if w, _ := p.do("POST", "/api/auth/2fa/verify", map[string]string{"code": codes[0]}); w.Code != 401 {
		t.Fatalf("reused code: %d", w.Code)
	}
}

func TestTooManyWrongCodesEndSignIn(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	enableTOTP(t, p)
	p.tok, p.csr = "", ""
	p.do("POST", "/api/auth/login", map[string]string{"username": p.u.Username, "password": p.pw})
	var last map[string]any
	for range maxMFAAttempts {
		_, last = p.do("POST", "/api/auth/2fa/verify", map[string]string{"code": "000000"})
	}
	if last["error"] != "session expired, log in again" {
		t.Fatalf("pending session not ended: %v", last)
	}
}

func TestDisable2FANeedsCode(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	_, codes := enableTOTP(t, p)
	if w, _ := p.do("POST", "/api/auth/2fa/disable", map[string]string{"password": p.pw}); w.Code != 422 {
		t.Fatalf("without code: %d", w.Code)
	}
	if w, out := p.do("POST", "/api/auth/2fa/disable", map[string]string{"password": p.pw, "code": codes[1]}); w.Code != 200 {
		t.Fatalf("with recovery code: %d %v", w.Code, out)
	}
}

func TestRequire2FAPolicy(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	p.login("")
	// Turning the policy on needs 2FA on the admin's own account.
	if w, _ := p.do("PUT", "/api/settings", map[string]string{"require_2fa": "admins"}); w.Code != 422 {
		t.Fatalf("policy without own 2FA: %d", w.Code)
	}
	if err := p.st.SetSettings(context.Background(), map[string]string{"require_2fa": "admins"}); err != nil {
		t.Fatal(err)
	}
	p.s.settings.reload()
	w, out := p.do("GET", "/api/sites", nil)
	if w.Code != 403 || out["setup_2fa"] != true {
		t.Fatalf("want setup_2fa, got %d %v", w.Code, out)
	}
	if _, me := p.do("GET", "/api/auth/me", nil); me["must_setup_2fa"] != true {
		t.Fatal("me must report must_setup_2fa")
	}
	enableTOTP(t, p)
	if w, _ := p.do("GET", "/api/auth/sessions", nil); w.Code != 200 {
		t.Fatalf("after setup: %d", w.Code)
	}
}

func TestIdleSessionExpires(t *testing.T) {
	p := newTestPanel(t, auth.RoleViewer)
	p.login("")
	if _, err := p.st.DB.Exec(`UPDATE sessions SET last_seen_at=?`, time.Now().Add(-3*time.Hour).Unix()); err != nil {
		t.Fatal(err)
	}
	if w, _ := p.do("GET", "/api/auth/me", nil); w.Code != 401 {
		t.Fatalf("idle session still valid: %d", w.Code)
	}
}

func TestListAndRevokeSessions(t *testing.T) {
	p := newTestPanel(t, auth.RoleViewer)
	p.login("")
	other := *p
	other.tok, other.csr = "", ""
	other.login("")
	w, _ := p.do("GET", "/api/auth/sessions", nil)
	var list []map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &list)
	if len(list) != 2 {
		t.Fatalf("want 2 sessions, got %d", len(list))
	}
	for _, ss := range list {
		if _, leak := ss["csrf"]; leak {
			t.Fatal("session list leaks the CSRF token")
		}
	}
	if w, _ := p.do("POST", "/api/auth/sessions/revoke-others", map[string]string{}); w.Code != 200 {
		t.Fatalf("revoke others: %d", w.Code)
	}
	if w, _ := other.do("GET", "/api/auth/me", nil); w.Code != 401 {
		t.Fatalf("revoked session still valid: %d", w.Code)
	}
	if w, _ := p.do("GET", "/api/auth/me", nil); w.Code != 200 {
		t.Fatalf("current session lost: %d", w.Code)
	}
}

func TestClientIPUsesRightmostForwardedFor(t *testing.T) {
	s := &Server{cfg: &config.Config{TrustProxy: true}}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set("X-Forwarded-For", "6.6.6.6, 198.51.100.4")
	if ip := s.clientIP(r); ip != "198.51.100.4" {
		t.Fatalf("got %s", ip)
	}
}

func TestReauthOncePerSignIn(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	if _, st := p.do("GET", "/api/auth/reauth", nil); st["window"] != float64(15*60) || st["once"] != false {
		t.Fatalf("default: %v", st)
	}
	// Changing the mode is itself sensitive.
	p.expireSudo()
	if w, _ := p.do("PUT", "/api/auth/reauth-mode", map[string]bool{"once": true}); w.Code != 403 {
		t.Fatalf("mode without confirmation: %d", w.Code)
	}
	p.do("POST", "/api/auth/reauth", map[string]string{"password": p.pw})
	if w, _ := p.do("PUT", "/api/auth/reauth-mode", map[string]bool{"once": true}); w.Code != 200 {
		t.Fatalf("set once: %d", w.Code)
	}
	// Long after the 15 minutes, the confirmation still holds for this sign-in.
	p.expireSudo()
	if w, _ := p.do("PUT", "/api/settings", map[string]string{"session_hours": "9"}); w.Code != 200 {
		t.Fatalf("once mode asked again: %d", w.Code)
	}
	if _, st := p.do("GET", "/api/auth/reauth", nil); st["active"] != true || st["once"] != true {
		t.Fatalf("status: %v", st)
	}
	// A session that never confirmed (reauth_at 0) is not unlocked by the mode.
	p.st.DB.Exec(`UPDATE sessions SET reauth_at=0 WHERE token_hash=?`, secure.Hash(p.tok))
	if w, _ := p.do("PUT", "/api/settings", map[string]string{"session_hours": "10"}); w.Code != 403 {
		t.Fatalf("unconfirmed session: %d", w.Code)
	}
	// Back to every 15 minutes: an old confirmation no longer counts.
	p.do("POST", "/api/auth/reauth", map[string]string{"password": p.pw})
	p.do("PUT", "/api/auth/reauth-mode", map[string]bool{"once": false})
	p.expireSudo()
	if w, _ := p.do("PUT", "/api/settings", map[string]string{"session_hours": "10"}); w.Code != 403 {
		t.Fatalf("window mode: %d", w.Code)
	}
}
