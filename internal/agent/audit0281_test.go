package agent

import (
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/spec"
)

func modeOf(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Mode().Perm()
}

// Website users must reach their own start script, and cron commands are root's business.
func TestFixConfigModes(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	root := t.TempDir()
	etc, units, cron := root+"/kitepanel", root+"/units", root+"/cron"
	os.Mkdir(etc, 0o750)
	os.Mkdir(etc+"/apps", 0o755)
	os.Mkdir(units, 0o755)
	os.WriteFile(cron, []byte("x"), 0o644)
	os.WriteFile(etc+"/apps/a.test.sh", []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(etc+"/apps/a.test.env", []byte("K=\"v\"\n"), 0o600)
	os.WriteFile(units+"/kp-app-a.test.service", []byte("[Service]\nUser="+me.Username+"\n"), 0o644)
	fixConfigModes(etc+"/apps", units, cron)
	for p, want := range map[string]os.FileMode{etc: 0o751, etc + "/apps": 0o711, etc + "/apps/a.test.sh": 0o750, etc + "/apps/a.test.env": 0o600, cron: 0o600} {
		if got := modeOf(t, p); got != want {
			t.Errorf("%s: mode %o, want %o", p, got, want)
		}
	}
	b, err := os.ReadFile("../../scripts/install.sh")
	if err != nil || !strings.Contains(string(b), "install -d -m 0751 -g kitepanel /etc/kitepanel\n") {
		t.Error("the installer must keep /etc/kitepanel passable")
	}
}

// Cron cuts a command at about 1000 characters: longer ones run from a script file.
func TestLongCronCommands(t *testing.T) {
	old := cronScriptDir
	cronScriptDir = t.TempDir()
	defer func() { cronScriptDir = old }()
	long := spec.Cron{ID: "01a25e14-0000-7000-8000-000000000001", Schedule: "@daily", Enabled: true,
		Command: "curl -d '" + strings.Repeat("%41", 320) + "' https://example.com"}
	short := spec.Cron{ID: "01a25e14-0000-7000-8000-000000000002", Schedule: "@daily", Enabled: true, Command: "date +%F"}
	for _, c := range []spec.Cron{long, short} {
		if err := c.Validate(); err != nil {
			t.Fatal(err)
		}
	}
	out := RenderCron([]spec.Cron{long, short})
	for _, l := range strings.Split(out, "\n") {
		if len(l) > 990 {
			t.Errorf("crontab line of %d characters", len(l))
		}
	}
	if !strings.Contains(out, "@daily root /bin/sh "+cronScriptFile(long.ID)+" >> ") || !strings.Contains(out, `date +\%F`) {
		t.Fatalf("crontab:\n%s", out)
	}
	stale := cronScriptFile("01a25e14-0000-7000-8000-000000000003")
	os.WriteFile(stale, nil, 0o600)
	e := NewExecutor(OSInfo{}, false, func(string) {})
	if os.Geteuid() != 0 { // mkdirOwned hands the folder to root
		if err := e.syncCronScripts([]spec.Cron{long}); err == nil {
			t.Fatal("expected the chown to fail")
		}
	}
	if err := e.syncCronScripts([]spec.Cron{short}); err != nil {
		t.Fatal(err)
	}
	if fileExists(stale) {
		t.Error("a script of a removed job is kept")
	}
}

func TestRemoveDeployKey(t *testing.T) {
	old := gitKeyRoot
	gitKeyRoot = t.TempDir()
	defer func() { gitKeyRoot = old }()
	dir := gitKeyDir("a.test")
	os.Mkdir(dir, 0o700)
	os.WriteFile(dir+"/id_ed25519", []byte("key"), 0o600)
	e := NewExecutor(OSInfo{}, false, func(string) {})
	e.removeDeployKey("a.test")
	if fileExists(dir) {
		t.Fatal("the deploy key of a deleted website is kept")
	}
	if e.removeAll(gitKeyRoot) == nil {
		t.Fatal("removed every website's key")
	}
}

// Deleting one SFTP login must not match the website's processes or another login.
func TestSFTPSessionPattern(t *testing.T) {
	re := regexp.MustCompile(sftpSessionPattern("bob"))
	for _, s := range []string{"sshd: bob@notty", "sshd-session: bob@internal-sftp", "sshd: bob [priv]", "sshd-session: bob [priv]"} {
		if !re.MatchString(s) {
			t.Errorf("%q not ended", s)
		}
	}
	for _, s := range []string{"node server.js", "php-fpm: pool a.test", "sshd: bobby@notty", "sshd: alice@pts/0", "sshd: /usr/sbin/sshd -D", "sh -c sshd: bob@x"} {
		if re.MatchString(s) {
			t.Errorf("%q would be killed", s)
		}
	}
}

// Root's key does not help when root may not log in.
func TestAuthorizedKeyOfWhoMayLogIn(t *testing.T) {
	root := t.TempDir()
	add := func(home, keys string) {
		os.MkdirAll(filepath.Join(root, home, ".ssh"), 0o700)
		os.WriteFile(filepath.Join(root, home, ".ssh/authorized_keys"), []byte(keys), 0o600)
	}
	add("root", "ssh-ed25519 AAAA root@x\n")
	add("home/bob", "# ssh-ed25519 AAAA old key\n\n")
	if !hasAuthorizedKey(root, true) {
		t.Error("root's key not found")
	}
	if hasAuthorizedKey(root, false) {
		t.Error("locked out: root may not log in and bob's key is a comment")
	}
	add("home/bob", `from="10.0.0.0/8" ecdsa-sha2-nistp256 AAAA bob`)
	if !hasAuthorizedKey(root, false) {
		t.Error("bob's key not found")
	}
}

func TestSiteLogSince(t *testing.T) {
	p := filepath.Join(t.TempDir(), "access.log")
	now := time.Now()
	line := func(ago time.Duration, path string) string {
		return fmt.Sprintf(`203.0.113.9 - - [%s] "GET %s HTTP/1.1" 200 10 "-" "x"`+"\n", now.Add(-ago).Format("02/Jan/2006:15:04:05 -0700"), path)
	}
	os.WriteFile(p, []byte(line(3*time.Hour, "/old1")+line(2*time.Hour, "/old2")+"not a log line\n"+line(time.Minute, "/new")), 0o644)
	v, err := readSiteLog(p, LogQuery{Log: "access", Since: now.Add(-time.Hour).Unix(), Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	page := v.(LogPage)
	if len(page.Entries) != 2 || page.Entries[0].Path != "/new" || page.Before != 0 {
		t.Fatalf("%+v", page)
	}
	// App output has no times: nothing is dropped, and paging goes on.
	os.WriteFile(p, []byte("one\ntwo\nthree\n"), 0o644)
	v, _ = readSiteLog(p, LogQuery{Log: "app", Since: now.Unix(), Limit: 2})
	if page = v.(LogPage); len(page.Entries) != 2 || page.Before == 0 {
		t.Fatalf("app log: %+v", page)
	}
}

// A website in "log only" mode must not get its visitors banned everywhere.
func TestAutoBanSkipsLogOnly(t *testing.T) {
	old := wafLogRoot
	wafLogRoot = t.TempDir()
	defer func() { wafLogRoot = old }()
	os.Mkdir(wafLogRoot+"/a.test", 0o755)
	path := wafLogRoot + "/a.test/waf.log"
	now := time.Now()
	run := func(mode, rule string) bool {
		w := &wafBanner{offsets: map[string]int64{path: 0}, hits: map[string][]int64{}, bans: map[string]WAFBan{}}
		w.cfg = spec.WAFConfig{AutoBan: spec.WAFAutoBan{Enabled: true, Threshold: 3, Minutes: 10}, Sites: []spec.WAFSite{{Domain: "a.test", Enabled: true, Mode: mode}}}
		os.WriteFile(path, []byte(strings.Repeat(fmt.Sprintf(`{"t":%d.5,"ip":"203.0.113.9","host":"a.test","m":"GET","u":"/","s":200,"r":"%s","ua":"x"}`+"\n", now.Unix(), rule), 5)), 0o644)
		return w.tick(now)
	}
	if run("log", "sqli") {
		t.Error("banned by a website in log-only mode")
	}
	if !run("block", "sqli") || !run("log", "cc") {
		t.Error("blocked requests no longer lead to a ban")
	}
}

func TestProtectedPathsByLayout(t *testing.T) {
	old, flat := FSScope{Root: "/www/wwwroot/a.test", Owner: "kp1"}, FSScope{Root: "/www/wwwroot/a.test", Owner: "kp1", Flat: true}
	if !protected(old, "public") || !protected(flat, ".") {
		t.Error("the panel's folders must stay protected")
	}
	for _, p := range []string{"app", "public", "logs", "tmp"} {
		if protected(flat, p) {
			t.Errorf("%s is the user's own folder in a flat website", p)
		}
	}
}

func TestRemoveCert(t *testing.T) {
	bin, etc := t.TempDir(), t.TempDir()
	log := filepath.Join(bin, "log")
	os.WriteFile(bin+"/certbot", []byte("#!/bin/sh\necho \"$*\" >> "+log+"\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	old := etcRoot
	etcRoot = etc
	defer func() { etcRoot = old }()
	os.MkdirAll(etc+"/letsencrypt/renewal", 0o755)
	os.MkdirAll(etc+"/postfix", 0o755)
	write := func(domain, body string) {
		os.WriteFile(etc+"/letsencrypt/renewal/"+domain+".conf", []byte(body), 0o600)
	}
	write("ours.test", "webroot_path = "+spec.ACMERoot+",\n")
	write("dns.test", "dns_cloudflare_credentials = "+dnsCredDir+"/dns.test.ini\n")
	write("theirs.test", "authenticator = standalone\n")
	write("mail.test", "webroot_path = "+spec.ACMERoot+",\n")
	os.WriteFile(etc+"/postfix/main.cf", []byte("smtpd_tls_cert_file = /etc/letsencrypt/live/mail.test/fullchain.pem\n"), 0o644)
	e := NewExecutor(OSInfo{}, false, func(string) {})
	for _, d := range []string{"ours.test", "dns.test", "theirs.test", "mail.test", "none.test"} {
		e.removeCert(t.Context(), d)
	}
	got, _ := os.ReadFile(log)
	want := "delete --cert-name ours.test --non-interactive\ndelete --cert-name dns.test --non-interactive\n"
	if string(got) != want {
		t.Fatalf("certbot calls:\n%s", got)
	}
}

// nginx and website users must get through the state folder, also when 0700 came first.
func TestOpenStateDir(t *testing.T) {
	closed := t.TempDir() + "/closed"
	if err := os.Mkdir(closed, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{closed, t.TempDir() + "/var/new"} {
		if err := openStateDir(dir); err != nil {
			t.Fatal(err)
		}
		if fi, err := os.Stat(dir); err != nil || fi.Mode().Perm() != 0o711 {
			t.Fatalf("%s: %v %v", dir, fi.Mode(), err)
		}
	}
}
