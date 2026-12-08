package agent

import (
	"context"
	"testing"

	"github.com/kitepanel/kitepanel/internal/spec"
)

func TestAppFileAllowList(t *testing.T) {
	if _, f, err := appFile("php", "8.4", "/etc/php/8.4/fpm/php.ini"); err != nil || f.Test[0] != "php-fpm8.4" {
		t.Fatalf("php.ini not resolved: %v %v", f, err)
	}
	for _, c := range [][3]string{
		{"php", "8.4", "/etc/shadow"},
		{"php", "8.4", "/etc/php/8.3/fpm/php.ini"},        // other version
		{"php", "9.9", "/etc/php/9.9/fpm/php.ini"},        // unknown version
		{"nginx", "stable", "/etc/nginx/../shadow"},       // cleaned path is not listed
		{"composer", "latest", "/usr/local/bin/composer"}, // app without files
		{"nope", "1", "/etc/nginx/nginx.conf"},
	} {
		if _, _, err := appFile(c[0], c[1], c[2]); err == nil {
			t.Errorf("%v allowed", c)
		}
	}
	e := &Executor{DryRun: true, Log: func(string) {}}
	bad := spec.AppFile{App: "docker", Version: "latest", Path: "/etc/docker/daemon.json", Content: "{oops"}
	if e.AppFileWrite(context.Background(), bad) == nil {
		t.Error("invalid daemon.json accepted")
	}
	if (spec.AppFile{Path: "/etc/x", Content: "a\x00b"}).Validate() == nil {
		t.Error("NUL byte accepted")
	}
}
