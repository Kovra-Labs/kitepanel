package agent

import (
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/kitepanel/kitepanel/internal/spec"
)

func TestPHPOverridesInPool(t *testing.T) {
	s := spec.Site{ID: tid(1), Domain: "a.com", User: "kp1", Type: "php", PHPVersion: "8.3", UploadMB: 64, Enabled: true,
		Extras: &spec.SiteExtras{PHP: &spec.PHPSettings{MemoryMB: 512, MaxExecution: 600, MaxChildren: 25, DisableExec: true}}}
	pool := RenderFPMPool(s, DefaultSitePaths(s.Domain), "www-data")
	for _, want := range []string{"pm.max_children = 25\n", "php_value[memory_limit] = 512M\n", "php_value[max_execution_time] = 600\n",
		"php_admin_value[disable_functions] = " + spec.DisabledExecFunctions + "\n"} {
		if !strings.Contains(pool, want) {
			t.Errorf("pool lacks %q", want)
		}
	}
	if v := RenderVhost(s, DefaultSitePaths(s.Domain), false); !strings.Contains(v, "fastcgi_read_timeout 630s;") {
		t.Error("nginx should wait as long as PHP may run")
	}
	s.Extras = nil
	if pool := RenderFPMPool(s, DefaultSitePaths(s.Domain), "www-data"); !strings.Contains(pool, "pm.max_children = 10\n") || strings.Contains(pool, "memory_limit") {
		t.Error("defaults changed")
	}
}

// TestNginxSiteExtrasLive runs a real nginx with redirects, password protection and maintenance mode.
func TestNginxSiteExtrasLive(t *testing.T) {
	if _, err := exec.LookPath("nginx"); err != nil {
		t.Skip("nginx not installed")
	}
	dir := t.TempDir()
	free, _ := net.Listen("tcp", "127.0.0.1:0")
	listen := free.Addr().String()
	free.Close()
	hash, _ := bcrypt.GenerateFromPassword([]byte("letmein-123"), 8)

	var confs []string
	mk := func(s spec.Site) {
		s.Normalize()
		if err := s.Validate(); err != nil {
			t.Fatal(err)
		}
		p := testPaths(t, dir, s.Domain)
		os.MkdirAll(p.Errors, 0o755)
		for _, c := range spec.ErrorCodes {
			os.WriteFile(filepath.Join(p.Errors, strconv.Itoa(c)+".html"), []byte(spec.DefaultErrorPage(c)), 0o644)
		}
		os.WriteFile(p.Base+"/public/index.html", []byte("HOME-"+s.Domain), 0o644)
		os.MkdirAll(p.ACME+"/.well-known/acme-challenge", 0o755)
		os.WriteFile(p.ACME+"/.well-known/acme-challenge/tok", []byte("ACME"), 0o644)
		c := RenderVhost(s, p, false)
		c = strings.ReplaceAll(c, "listen 80;", "listen "+listen+";")
		c = strings.ReplaceAll(c, "listen [::]:80;\n", "")
		c = strings.ReplaceAll(c, "include "+wafDir+"/sites/"+s.Domain+".con[f];\n", "")
		if protectOn(s) {
			hp := filepath.Join(dir, s.Domain+".htpasswd")
			os.WriteFile(hp, []byte(RenderHtpasswd(s)), 0o644)
			c = strings.ReplaceAll(c, htpasswdPath(s.Domain), hp)
		}
		f := filepath.Join(dir, s.Domain+".conf")
		os.WriteFile(f, []byte(c), 0o644)
		confs = append(confs, f)
	}
	base := func(n int, domain string, e *spec.SiteExtras) spec.Site {
		return spec.Site{ID: tid(n), User: "kp" + strconv.Itoa(n), Domain: domain, Type: "static", Enabled: true, UploadMB: 1, Extras: e}
	}
	mk(base(1, "redir.test", &spec.SiteExtras{Redirects: []spec.Redirect{
		{From: "/old", To: "/new", Code: 301},
		{From: "/blog/", To: "https://blog.example.com/", Code: 308, Prefix: true},
		{From: "/go", To: "https://example.com/x?a=1#top", Code: 302},
		{From: "/top", To: "/", Code: 302, Prefix: true},
	}}))
	mk(base(2, "lock.test", &spec.SiteExtras{Protect: &spec.Protect{Enabled: true, Path: "/admin", Users: []spec.ProtectUser{{Name: "boss", Hash: string(hash)}}}}))
	mk(base(3, "all.test", &spec.SiteExtras{Protect: &spec.Protect{Enabled: true, Path: "/", Users: []spec.ProtectUser{{Name: "boss", Hash: string(hash)}}}}))
	mk(base(4, "maint.test", &spec.SiteExtras{Maintenance: &spec.Maintenance{Enabled: true}}))
	mk(base(5, "maintok.test", &spec.SiteExtras{Maintenance: &spec.Maintenance{Enabled: true, AllowIPs: []string{"127.0.0.0/8"}}}))

	main := "pid " + dir + "/nginx.pid;\nerror_log " + dir + "/err.log;\ndaemon off;\nevents {}\nhttp {\n  access_log off;\n" + tempPaths(dir) + "  include " + dir + "/maps.conf;\n"
	os.WriteFile(dir+"/maps.conf", []byte(NginxMaps), 0o644)
	for _, c := range confs {
		main += "  include " + c + ";\n"
	}
	main += "}\n"
	os.WriteFile(dir+"/nginx.conf", []byte(main), 0o644)
	if out, err := exec.Command("nginx", "-t", "-p", dir, "-c", dir+"/nginx.conf", "-e", dir+"/err.log").CombinedOutput(); err != nil {
		t.Fatalf("nginx -t: %v\n%s", err, out)
	}
	cmd := exec.Command("nginx", "-p", dir, "-c", dir+"/nginx.conf", "-e", dir+"/err.log")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	time.Sleep(700 * time.Millisecond)

	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	type res struct {
		code       int
		loc, body  string
		authHeader string
	}
	get := func(host, path, user, pass string) res {
		req, _ := http.NewRequest("GET", "http://"+listen+path, nil)
		req.Host = host
		if user != "" {
			req.SetBasicAuth(user, pass)
		}
		r, err := client.Do(req)
		if err != nil {
			e, _ := os.ReadFile(dir + "/err.log")
			t.Fatalf("%v\n%s", err, e)
		}
		b, _ := io.ReadAll(r.Body)
		r.Body.Close()
		return res{r.StatusCode, r.Header.Get("Location"), string(b), r.Header.Get("WWW-Authenticate")}
	}
	for _, tc := range []struct {
		host, path, user, pass string
		code                   int
		loc, body              string
	}{
		{"redir.test", "/old", "", "", 301, "/new", ""},
		{"redir.test", "/old?x=1", "", "", 301, "/new?x=1", ""},
		{"redir.test", "/old/deeper", "", "", 404, "", ""},
		{"redir.test", "/blog", "", "", 308, "https://blog.example.com", ""},
		{"redir.test", "/blog/post/1?c=2", "", "", 308, "https://blog.example.com/post/1?c=2", ""},
		{"redir.test", "/blogger", "", "", 404, "", ""},
		{"redir.test", "/go?y=2", "", "", 302, "https://example.com/x?a=1#top", ""},
		{"redir.test", "/top", "", "", 302, "/", ""},
		{"redir.test", "/top/a/b?c=2", "", "", 302, "/a/b?c=2", ""},
		{"redir.test", "/top/%5Cevil.example", "", "", 404, "", ""},
		{"redir.test", "/top//evil.example", "", "", 302, "/evil.example", ""},
		{"redir.test", "/blog/x%0d%0aSet-Cookie:%20a=b", "", "", 404, "", ""},
		{"redir.test", "/blog/x%0dSet-Cookie:%20a=b", "", "", 404, "", ""},
		{"redir.test", "/", "", "", 200, "", "HOME-redir.test"},
		{"lock.test", "/", "", "", 200, "", "HOME-lock.test"},
		{"lock.test", "/admin", "", "", 401, "", "<h1>401</h1>"},
		{"lock.test", "/admin/x", "boss", "wrong-pass", 401, "", ""},
		{"lock.test", "/index.php/admin", "", "", 401, "", ""},
		{"lock.test", "/index.php/admin/x", "", "", 401, "", ""},
		{"lock.test", "/%69ndex.php//admin", "", "", 401, "", ""},
		{"lock.test", "/other/admin", "", "", 404, "", ""},
		{"lock.test", "/administrator", "", "", 404, "", ""},
		{"lock.test", "/admin/", "boss", "letmein-123", 404, "", ""},
		{"all.test", "/", "", "", 401, "", ""},
		{"all.test", "/", "boss", "letmein-123", 200, "", "HOME-all.test"},
		{"all.test", "/.well-known/acme-challenge/tok", "", "", 200, "", "ACME"},
		{"maint.test", "/", "", "", 503, "", "<h1>503</h1>"},
		{"maint.test", "/.well-known/acme-challenge/tok", "", "", 200, "", "ACME"},
		{"maintok.test", "/", "", "", 200, "", "HOME-maintok.test"},
	} {
		r := get(tc.host, tc.path, tc.user, tc.pass)
		// nginx makes relative redirects absolute on this server's own address.
		if r.code != tc.code || !strings.HasSuffix(r.loc, tc.loc) || (tc.loc == "") != (r.loc == "") || !strings.Contains(r.body, tc.body) {
			t.Errorf("%s%s: got %d loc=%q body=%.60q", tc.host, tc.path, r.code, r.loc, r.body)
		}
		if r.code == 401 && !strings.Contains(r.authHeader, "Basic") {
			t.Errorf("%s%s: 401 without a password prompt", tc.host, tc.path)
		}
	}
}
