package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/kitepanel/kitepanel/internal/catalog"
)

func TestCaptureLogins(t *testing.T) {
	dir := t.TempDir()
	oldP, oldS, oldF := passwdFile, shadowFile, pureFile
	defer func() { passwdFile, shadowFile, pureFile = oldP, oldS, oldF }()
	passwdFile, shadowFile, pureFile = filepath.Join(dir, "passwd"), filepath.Join(dir, "shadow"), filepath.Join(dir, "pure")
	os.WriteFile(passwdFile, []byte("root:x:0:0:root:/root:/bin/bash\n"+
		"deploy:x:994:993:KitePanel SFTP a.com:/www/wwwroot/a.com:/usr/sbin/nologin\n"+
		"other:x:995:995:KitePanel SFTP b.com:/www/wwwroot/b.com:/usr/sbin/nologin\n"), 0o600)
	os.WriteFile(shadowFile, []byte("root:$y$root:1::::::\ndeploy:$y$j9T$abc$hash:20000:0:99999:7:::\n"), 0o600)
	os.WriteFile(pureFile, []byte("ftpa:$2y$10$x:994:993::/www/wwwroot/a.com/./::::::::::::\nftpb:$2y$10$y:995:995::/www/wwwroot/b.com/./::::::::::::\n"), 0o600)

	got := captureLogins("a.com")
	if len(got) != 2 || got[0].Name != "deploy" || got[0].Shadow != "$y$j9T$abc$hash" || got[1].Name != "ftpa" || got[1].Pure == "" {
		t.Fatalf("logins: %+v", got)
	}
	if u := sftpUsers(); len(u) != 2 || u["other"] != "b.com" {
		t.Fatalf("sftp users: %v", u)
	}
	if shadowHashRe.MatchString("x:y") || shadowHashRe.MatchString("a\nb") {
		t.Fatal("unsafe hash accepted")
	}
}

func TestOptionsIn(t *testing.T) {
	app := catalog.Default.App("php")
	pkgs := map[string]string{"php8.3-fpm": "1", "php8.3-mysql": "1", "php8.2-pgsql": "1"}
	got := optionsIn(app, "8.3", pkgs)
	if !slices.Contains(got, "mysql") || slices.Contains(got, "pgsql") {
		t.Fatalf("options: %v", got)
	}
}
