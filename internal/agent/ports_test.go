package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/spec"
)

func withPorts(t *testing.T, used map[int]string) {
	old := listeningPorts
	t.Cleanup(func() { listeningPorts = old })
	listeningPorts = func(context.Context) map[int]string { return used }
}

func TestPickPort(t *testing.T) {
	e := &Executor{Log: func(string) {}}
	app := catalog.Default.App("mysql")
	withPorts(t, map[int]string{22: "sshd"})
	if p := e.pickPort(context.Background(), app); p != 0 {
		t.Fatalf("free default must keep 3306, got %d", p)
	}
	withPorts(t, map[int]string{3306: "docker-proxy", 3307: "mysqld"})
	if p := e.pickPort(context.Background(), app); p != 3308 {
		t.Fatalf("want 3308, got %d", p)
	}
}

func TestSetPortKeepsSettings(t *testing.T) {
	dir := t.TempDir()
	e := &Executor{Log: func(string) {}}
	app := *catalog.Default.App("mysql")
	cfg := *app.Config
	cfg.File = filepath.Join(dir, "99-kitepanel.cnf")
	app.Config = &cfg
	if err := e.setPort(&app, catalog.Env{}, 3307); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(cfg.File)
	if !strings.Contains(string(b), "[mysqld]\nport = 3307\n") {
		t.Fatalf("new file: %q", b)
	}
	os.WriteFile(cfg.File, []byte("# x\n[mysqld]\nmax_connections = 200\nport = 3307\n"), 0o644)
	e.setPort(&app, catalog.Env{}, 3308)
	b, _ = os.ReadFile(cfg.File)
	if got := string(b); got != "# x\n[mysqld]\nmax_connections = 200\nport = 3308\n" {
		t.Fatalf("rewrite: %q", got)
	}
	if appPort(&app, "") != 3308 {
		t.Fatal("appPort must read the written port")
	}
}

func TestFilePortFormats(t *testing.T) {
	dir := t.TempDir()
	for content, want := range map[string]int{
		"port = 5433 # comment\n":          5433,
		"port '5434'\n":                    5434,
		"port = '5435'\n":                  5435,
		"bind 127.0.0.1\nport 6380\n":      6380,
		"# port 1111\n;port = 2222\n":      0,
		"port 6379\nport 6381\n":           6381,
		"[mysqld]\nport=3310\nsocket=/x\n": 3310,
	} {
		f := filepath.Join(dir, "c")
		os.WriteFile(f, []byte(content), 0o644)
		if got := filePort(f); got != want {
			t.Errorf("%q: got %d, want %d", content, got, want)
		}
	}
}

func TestDBNotTaken(t *testing.T) {
	old := dbQuery
	defer func() { dbQuery = old }()
	e := &Executor{Log: func(string) {}}
	d := spec.Database{Engine: "postgresql", Name: "shop", User: "shop", Password: "x"}
	dbQuery = func(_ context.Context, _, q string) (string, error) { return "0", nil }
	if err := e.dbNotTaken(context.Background(), d); err != nil {
		t.Fatalf("free names must pass: %v", err)
	}
	dbQuery = func(_ context.Context, _, q string) (string, error) {
		if strings.Contains(q, "pg_roles") {
			return "1", nil
		}
		return "0", nil
	}
	if err := e.dbNotTaken(context.Background(), d); err == nil || !strings.Contains(err.Error(), `user named "shop"`) {
		t.Fatalf("existing role must be refused: %v", err)
	}
	dbQuery = func(context.Context, string, string) (string, error) { return "", os.ErrNotExist }
	if err := e.dbNotTaken(context.Background(), d); err == nil || !strings.Contains(err.Error(), "cannot reach") {
		t.Fatalf("unreachable server: %v", err)
	}
}
