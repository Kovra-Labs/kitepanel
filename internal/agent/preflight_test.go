package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/protocol"
)

func TestPreflightForeignMyCnf(t *testing.T) {
	old := foreignMyCnf
	defer func() { foreignMyCnf = old }()
	foreignMyCnf = filepath.Join(t.TempDir(), "my.cnf")

	if err := preflight("mariadb"); err != nil {
		t.Fatalf("no file: %v", err)
	}
	os.WriteFile(foreignMyCnf, []byte("[mysqld]\nport = 3306\ndatadir = /www/server/data\n"), 0o600)
	err := preflight("mariadb")
	if err == nil || !strings.Contains(err.Error(), "/www/server/data") {
		t.Fatalf("mariadb: %v", err)
	}
	if preflight("mysql") == nil {
		t.Fatal("mysql must be checked too")
	}
	if err := preflight("nginx"); err != nil {
		t.Fatalf("nginx: %v", err)
	}

	// The check runs before any step, so nothing is downloaded or installed.
	var log []string
	e := &Executor{OS: OSInfo{ID: "ubuntu", Codename: "noble"}, DryRun: true, Log: func(s string) { log = append(log, s) }}
	if err := e.Run(context.Background(), protocol.Job{Action: "app.install", App: "mariadb", Version: "11.8"}); err == nil {
		t.Fatal("install ran despite a foreign my.cnf")
	}
	for _, l := range log {
		if strings.HasPrefix(l, "==> [") {
			t.Fatalf("a step ran: %q", l)
		}
	}
	if err := e.Run(context.Background(), protocol.Job{Action: "app.remove", App: "mariadb", Version: "11.8"}); err != nil {
		t.Fatalf("remove must not be blocked: %v", err)
	}
}
