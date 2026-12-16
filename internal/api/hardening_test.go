package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/config"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/secure"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

// Knowing the password must not clear the counter of wrong 2FA codes.
func TestWrongCodesAddUpAcrossSignIns(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	p.login("")
	enableTOTP(t, p)
	p.tok, p.csr = "", ""
	wrong := 0
	for round := 0; wrong < 8; round++ {
		if w, _ := p.do("POST", "/api/auth/login", map[string]string{"username": p.u.Username, "password": p.pw}); w.Code != 200 {
			t.Fatalf("round %d after %d wrong codes: %d", round, wrong, w.Code)
		}
		for i := 0; i < maxMFAAttempts && wrong < 8; i++ {
			p.do("POST", "/api/auth/2fa/verify", map[string]string{"code": "abc"})
			wrong++
		}
	}
	if w, _ := p.do("POST", "/api/auth/login", map[string]string{"username": p.u.Username, "password": p.pw}); w.Code != 429 {
		t.Fatalf("still allowed after %d wrong codes: %d", wrong, w.Code)
	}
}

// An open session must not get new recovery codes without the password.
func TestEnable2FAOnlyOnce(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	p.login("")
	secret, _ := enableTOTP(t, p)
	if w, _ := p.do("POST", "/api/auth/2fa/enable", map[string]string{"code": auth.TOTPCode(secret, time.Now().Add(30*time.Second))}); w.Code != 409 {
		t.Fatalf("enabled again: %d", w.Code)
	}
}

// Parallel guesses may not slip past the limit while the first ones are being checked.
func TestParallelGuessesAreLimited(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	for range 40 {
		p.s.captchaIP.Reset("203.0.113.7")
	}
	var mu sync.Mutex
	var wg sync.WaitGroup
	checked := 0
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"username":"alice","password":"nope"}`))
			r.RemoteAddr = "203.0.113.7:5000"
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			p.h.ServeHTTP(w, r)
			if w.Code == 401 && strings.Contains(w.Body.String(), "invalid username or password") {
				mu.Lock()
				checked++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if limit := 8 + maxPasswordChecks; checked > limit {
		t.Fatalf("%d passwords were checked, want at most %d", checked, limit)
	}
}

// A profile change by a user whose role was just changed must not bring the old role back.
func TestProfileUpdateKeepsRole(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	ctx := context.Background()
	fresh, _ := p.st.UserByID(ctx, p.u.ID)
	fresh.Role, fresh.Disabled = auth.RoleViewer, true
	_ = p.st.UpdateUser(ctx, fresh)
	if err := p.st.UpdateProfile(ctx, p.u.ID, "a@example.com", "dark"); err != nil {
		t.Fatal(err)
	}
	got, _ := p.st.UserByID(ctx, p.u.ID)
	if got.Role != auth.RoleViewer || !got.Disabled || got.Email != "a@example.com" || got.Theme != "dark" {
		t.Fatalf("%+v", got)
	}
}

func TestClientIPReadsEveryForwardedLine(t *testing.T) {
	s := &Server{cfg: &config.Config{TrustProxy: true}}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Add("X-Forwarded-For", "6.6.6.6") // sent by the client
	r.Header.Add("X-Forwarded-For", "198.51.100.4")
	if ip := s.clientIP(r); ip != "198.51.100.4" {
		t.Fatalf("got %s", ip)
	}
}

func TestHookIgnored(t *testing.T) {
	form := func(json string) string { return url.Values{"payload": {json}}.Encode() }
	const formType = "application/x-www-form-urlencoded"
	for _, tc := range []struct {
		name, event, ct, body string
		deploy                bool
	}{
		{"push", "push", "application/json", `{"ref":"refs/heads/main","after":"ab12"}`, true},
		{"other branch", "push", "application/json", `{"ref":"refs/heads/dev"}`, false},
		{"form push", "push", formType, form(`{"ref":"refs/heads/main"}`), true},
		{"form other branch", "push", formType, form(`{"ref":"refs/heads/dev"}`), false},
		{"ping", "ping", "application/json", `{"zen":"x"}`, false},
		{"deleted", "push", "application/json", `{"ref":"refs/heads/main","deleted":true}`, false},
		{"deleted on GitLab", "", "application/json", `{"ref":"refs/heads/main","after":"0000000000000000000000000000000000000000"}`, false},
		{"Bitbucket", "", "application/json", `{"push":{"changes":[{"new":{"type":"branch","name":"main"}}]}}`, true},
		{"Bitbucket other", "", "application/json", `{"push":{"changes":[{"new":{"type":"branch","name":"dev"}}]}}`, false},
		{"Bitbucket deleted", "", "application/json", `{"push":{"changes":[{"new":null}]}}`, false},
		{"curl", "", "", "", true},
	} {
		h := http.Header{"Content-Type": {tc.ct}}
		if tc.event != "" {
			h.Set("X-GitHub-Event", tc.event)
		}
		if why := hookIgnored(h, []byte(tc.body), "main"); (why == "") != tc.deploy {
			t.Errorf("%s: %q", tc.name, why)
		}
	}
}

// Old MySQL grants are narrowed once; without an agent the next connection tries again.
func TestFixDBGrants(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	ctx := context.Background()
	done := func() bool { kv, _ := p.st.Settings(ctx); return kv[dbGrantsFixedKey] != "" }
	_ = p.st.CreateDatabase(ctx, &store.Database{Engine: "mysql", Name: "shop_prod", Username: "shop"})
	p.s.fixDBGrants(ctx)
	if done() {
		t.Fatal("marked done without an agent")
	}
	p.s.onJobDone(ctx, &store.Job{Action: spec.ActionDBGrants, Params: "{}"}, protocol.JobResult{Error: "unknown action"})
	if done() {
		t.Fatal("marked done after a failed job")
	}
	p.s.onJobDone(ctx, &store.Job{Action: spec.ActionDBGrants, Params: "{}"}, protocol.JobResult{OK: true})
	if !done() {
		t.Fatal("not marked done")
	}
}

func TestSessionLive(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	p.login("")
	ctx, hash := context.Background(), secure.Hash(p.tok)
	if !p.s.sessionLive(ctx, hash) {
		t.Fatal("fresh session refused")
	}
	u, _ := p.st.UserByID(ctx, p.u.ID)
	u.Disabled = true
	_ = p.st.UpdateUser(ctx, u)
	if p.s.sessionLive(ctx, hash) {
		t.Fatal("disabled user")
	}
	u.Disabled = false
	_ = p.st.UpdateUser(ctx, u)
	_, _ = p.st.DB.Exec(`UPDATE sessions SET expires_at=? WHERE token_hash=?`, time.Now().Unix()-1, hash)
	if p.s.sessionLive(ctx, hash) {
		t.Fatal("expired session")
	}
}

// Blocking a network that holds the admin's own address locks them out like the address itself.
func TestOwnNetworkNotBlocked(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	for _, ip := range []string{"203.0.113.7", "203.0.113.0/24"} {
		if w, _ := p.do("PUT", "/api/waf/global", map[string]any{"blacklist": []string{ip}}); w.Code != 400 || !strings.Contains(w.Body.String(), "your own IP") {
			t.Errorf("%s: %d %s", ip, w.Code, w.Body)
		}
	}
}

// Parallel 2FA guesses may not exceed the attempts of one sign-in.
func TestParallel2FAGuessesAreLimited(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	p.login("")
	enableTOTP(t, p)
	p.tok, p.csr = "", ""
	if w, _ := p.do("POST", "/api/auth/login", map[string]string{"username": p.u.Username, "password": p.pw}); w.Code != 200 {
		t.Fatalf("login: %d", w.Code)
	}
	var wg sync.WaitGroup
	for range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequest("POST", "/api/auth/2fa/verify", strings.NewReader(`{"code":"abc"}`))
			r.RemoteAddr = "203.0.113.7:5000"
			r.Header.Set("Content-Type", "application/json")
			r.AddCookie(&http.Cookie{Name: sessionCookie, Value: p.tok})
			p.h.ServeHTTP(httptest.NewRecorder(), r)
		}()
	}
	wg.Wait()
	var checked int
	if err := p.st.DB.QueryRow(`SELECT COUNT(*) FROM audit_logs WHERE action='auth.2fa_failed'`).Scan(&checked); err != nil {
		t.Fatal(err)
	}
	if checked == 0 || checked > maxMFAAttempts {
		t.Fatalf("%d codes were checked, want 1 to %d", checked, maxMFAAttempts)
	}
}

func newTestSite(t *testing.T, p *testPanel) *store.Site {
	t.Helper()
	x := &store.Site{Domain: "example.com", Type: "node", RuntimeVersion: "22", AppPort: 3000, AppCommand: "node app.js",
		DocRoot: "public", SysUser: "kp_example", Enabled: true, Env: map[string]string{"DB_PASSWORD": "s3cret-value"}}
	p.s.sealEnv(x)
	if err := p.st.CreateSite(context.Background(), x); err != nil {
		t.Fatal(err)
	}
	if err := p.st.SetUserSites(context.Background(), p.u.ID, []string{x.ID}); err != nil {
		t.Fatal(err)
	}
	return x
}

// App secrets are for those who may change the website.
func TestViewerSeesNoEnvValues(t *testing.T) {
	for role, want := range map[string]bool{auth.RoleViewer: false, auth.RoleDeveloper: true, auth.RoleAdmin: true} {
		p := newTestPanel(t, role)
		x := newTestSite(t, p)
		p.login("")
		w, _ := p.do("GET", "/api/sites/"+x.ID, nil)
		if w.Code != 200 || !strings.Contains(w.Body.String(), "DB_PASSWORD") {
			t.Fatalf("%s: %d %s", role, w.Code, w.Body)
		}
		if got := strings.Contains(w.Body.String(), "s3cret-value"); got != want {
			t.Fatalf("%s sees the value: %v", role, got)
		}
	}
}

// A change queued behind the delete job would put the website back on the server.
func TestNoChangesWhileDeleting(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	x := newTestSite(t, p)
	ctx := context.Background()
	p.login("")
	_ = p.st.SetSiteGit(ctx, x.ID, `{"repo":"https://example.com/a.git","branch":"main","hook_hash":"`+secure.Hash("git-hook:tok")+`"}`)
	_ = p.st.SetSiteStatus(ctx, x.ID, "deleting")
	base := "/api/sites/" + x.ID
	for _, c := range []struct {
		method, path string
		body         any
	}{
		{"PUT", base, map[string]any{"type": "static"}},
		{"POST", base + "/ssl", map[string]any{}},
		{"POST", base + "/app", map[string]any{"op": "start"}},
		{"POST", base + "/build", map[string]any{}},
		{"PUT", base + "/extras", map[string]any{}},
		{"PUT", base + "/error-pages", map[string]any{"mode": "default"}},
		{"PUT", base + "/nginx", map[string]any{"reset": true}},
		{"POST", base + "/git/deploy", map[string]any{}},
		{"POST", "/api/hooks/git/" + x.ID + "/tok", map[string]any{}},
		{"POST", "/api/ftp", map[string]any{"site_id": x.ID, "username": "upload"}},
	} {
		if w, out := p.do(c.method, c.path, c.body); w.Code != 409 || out["error"] != errSiteDeleting {
			t.Errorf("%s %s: %d %v", c.method, c.path, w.Code, out)
		}
	}
	// A change that was already running ends without hiding the deletion.
	p.s.onJobDone(ctx, &store.Job{SiteID: &x.ID, Action: spec.ActionSiteApply}, protocol.JobResult{OK: true})
	if got, _ := p.st.SiteByID(ctx, x.ID); got.Status != "deleting" {
		t.Fatalf("status %q", got.Status)
	}
	// Without an agent the deletion is refused and the old status comes back.
	_ = p.st.SetSiteStatus(ctx, x.ID, "active")
	if w, _ := p.do("DELETE", base, nil); w.Code != 409 {
		t.Fatalf("delete: %d", w.Code)
	}
	if got, _ := p.st.SiteByID(ctx, x.ID); got.Status != "active" {
		t.Fatalf("status after a refused delete: %q", got.Status)
	}
}

// A disabled owner is not the active owner that must remain, and the last active one stays.
func TestLastActiveOwner(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	ctx := context.Background()
	p.login("")
	add := func(name string, disabled bool) *store.User {
		u := &store.User{Username: name, PasswordHash: "x", Role: auth.RoleOwner}
		if err := p.st.CreateUser(ctx, u); err != nil {
			t.Fatal(err)
		}
		u.Disabled = disabled
		_ = p.st.UpdateUser(ctx, u)
		return u
	}
	off, on := add("carol", true), add("dave", false)
	if w, out := p.do("DELETE", "/api/users/"+on.ID, nil); w.Code != 200 {
		t.Fatalf("second active owner: %d %v", w.Code, out)
	}
	if w, out := p.do("DELETE", "/api/users/"+off.ID, nil); w.Code != 200 {
		t.Fatalf("disabled owner: %d %v", w.Code, out)
	}
	if w, _ := p.do("DELETE", "/api/users/"+p.u.ID, nil); w.Code != 422 {
		t.Fatalf("last owner: %d", w.Code)
	}
}
