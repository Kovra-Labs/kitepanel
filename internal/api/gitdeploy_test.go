package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

func TestGitRepoValidation(t *testing.T) {
	for _, ok := range []string{"https://github.com/acme/site.git", "git@github.com:acme/site.git", "ssh://git@gitlab.example.com:2222/acme/site.git", "https://git.example.com/a/b"} {
		if !spec.ValidGitRepo(ok) {
			t.Errorf("rejected %s", ok)
		}
	}
	for _, bad := range []string{"http://github.com/a/b", "https://user:pass@github.com/a/b", "ext::sh -c touch% /tmp/pwned", "file:///etc", "-oProxyCommand=x@h:a",
		"git@-oProxyCommand=x:a", "https://github.com/a/../../b", "git@github.com:a b", "https://github.com/a/b\n"} {
		if spec.ValidGitRepo(bad) {
			t.Errorf("accepted %q", bad)
		}
	}
	for _, b := range []string{"-x", "a..b", "a/", "main.lock", "a b"} {
		if spec.ValidGitBranch(b) {
			t.Errorf("branch %q accepted", b)
		}
	}
}

func TestGitWebhook(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	p.login("")
	x := &store.Site{Domain: "a.test", Type: "static", SysUser: "kp1", UploadMB: 64, Enabled: true}
	if err := p.st.CreateSite(context.Background(), x); err != nil {
		t.Fatal(err)
	}
	if w, _ := p.do("POST", "/api/sites/"+x.ID+"/git/webhook", nil); w.Code != 409 {
		t.Fatalf("webhook without repo: %d", w.Code)
	}
	if w, _ := p.do("PUT", "/api/sites/"+x.ID+"/git", map[string]string{"repo": "file:///etc", "branch": "main"}); w.Code != 422 {
		t.Fatalf("bad repo: %d", w.Code)
	}
	if w, _ := p.do("PUT", "/api/sites/"+x.ID+"/git", map[string]string{"repo": "git@github.com:acme/site.git", "branch": "main", "dir": "/"}); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	w, out := p.do("POST", "/api/sites/"+x.ID+"/git/webhook", nil)
	path, _ := out["path"].(string)
	if w.Code != 200 || !strings.HasPrefix(path, "/api/hooks/git/"+x.ID+"/") {
		t.Fatalf("webhook: %d %v", w.Code, out)
	}
	token := path[strings.LastIndex(path, "/")+1:]
	stored, _ := p.st.SiteByID(context.Background(), x.ID)
	if strings.Contains(stored.Git, token) {
		t.Fatal("token stored in clear")
	}
	if w, out := p.do("GET", "/api/sites/"+x.ID+"/git", nil); out["webhook"] != true || out["dir"] != "." || strings.Contains(w.Body.String(), token) {
		t.Fatalf("GET: %v", out)
	}
	hook := func(path, body string) int {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.RemoteAddr = "198.51.100.9:4000"
		w := httptest.NewRecorder()
		p.h.ServeHTTP(w, r)
		return w.Code
	}
	if c := hook(path, `{"ref":"refs/heads/other"}`); c != 200 {
		t.Fatalf("other branch: %d", c)
	}
	// The right branch queues a deploy; no agent is online here, so it answers 409.
	if c := hook(path, `{"ref":"refs/heads/main"}`); c != 409 {
		t.Fatalf("deploy: %d", c)
	}
	for range 10 {
		hook("/api/hooks/git/"+x.ID+"/wrong", "{}")
	}
	if c := hook(path, "{}"); c != 429 {
		t.Fatalf("not rate limited: %d", c)
	}
}
