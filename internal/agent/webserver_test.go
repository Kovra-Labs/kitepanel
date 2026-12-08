package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeProc points foreignNginx at a fake /proc whose processes run the given binaries.
func fakeProc(t *testing.T, unit string, exes ...string) {
	oldProc, oldUnit := procRoot, nginxUnit
	t.Cleanup(func() { procRoot, nginxUnit = oldProc, oldUnit })
	procRoot = t.TempDir()
	for i, exe := range exes {
		dir := filepath.Join(procRoot, strings.Repeat("1", i+1))
		os.MkdirAll(dir, 0o755)
		os.Symlink(exe, filepath.Join(dir, "exe"))
	}
	os.MkdirAll(filepath.Join(procRoot, "self"), 0o755)
	nginxUnit = filepath.Join(t.TempDir(), "nginx.service")
	if unit != "" {
		os.WriteFile(nginxUnit, []byte(unit), 0o644)
	}
}

func TestForeignNginx(t *testing.T) {
	fakeProc(t, "", "/usr/sbin/sshd", "/usr/sbin/nginx")
	if what := foreignNginx(); what != "" {
		t.Fatalf("KitePanel's nginx is not foreign: %s", what)
	}

	fakeProc(t, "", "/www/server/nginx/sbin/nginx")
	if what := foreignNginx(); !strings.Contains(what, "/www/server/nginx/sbin/nginx") {
		t.Fatalf("BT nginx must be found: %q", what)
	}
	if err := checkNginx(); err == nil || !strings.Contains(err.Error(), "systemctl enable --now nginx") {
		t.Fatalf("error must say how to fix it: %v", err)
	}

	// Not running, but its unit took over nginx.service: a reboot would start it again.
	fakeProc(t, "[Service]\nType=forking\nExecStart=/www/server/nginx/sbin/nginx -c /www/server/nginx/conf/nginx.conf\n")
	if what := foreignNginx(); !strings.Contains(what, "starts another nginx (/www/server/nginx/sbin/nginx)") {
		t.Fatalf("foreign unit must be found: %q", what)
	}

	fakeProc(t, "[Service]\nExecStartPre=/usr/sbin/nginx -t -q\nExecStart=/usr/sbin/nginx -g 'daemon on;'\n")
	if what := foreignNginx(); what != "" {
		t.Fatalf("an override of KitePanel's nginx is fine: %q", what)
	}
}
