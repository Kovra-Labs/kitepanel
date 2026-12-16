package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

func noApps(context.Context) []protocol.InstalledApp { return nil }

func TestPreflightForeignMyCnf(t *testing.T) {
	fakeProc(t, "")
	oldCnf, oldApps, oldData := foreignMyCnf, installedApps, mysqlDataDir
	defer func() { foreignMyCnf, installedApps, mysqlDataDir = oldCnf, oldApps, oldData }()
	foreignMyCnf = filepath.Join(t.TempDir(), "my.cnf")
	installedApps = noApps
	mysqlDataDir = t.TempDir()
	ctx := context.Background()
	app := catalog.Default.App

	if err := preflight(ctx, app("mariadb")); err != nil {
		t.Fatalf("no file: %v", err)
	}
	os.WriteFile(foreignMyCnf, []byte("[mysqld]\nport = 3306\ndatadir = /www/server/data\n"), 0o600)
	err := preflight(ctx, app("mariadb"))
	if err == nil || !strings.Contains(err.Error(), "/www/server/data") {
		t.Fatalf("mariadb: %v", err)
	}
	if preflight(ctx, app("mysql")) == nil {
		t.Fatal("mysql must be checked too")
	}
	if err := preflight(ctx, app("nginx")); err != nil {
		t.Fatalf("nginx: %v", err)
	}

	// The check runs before any step, so nothing is downloaded or installed.
	var log []string
	e := &Executor{OS: OSInfo{ID: "ubuntu", Codename: "noble"}, DryRun: true, Log: func(s string) { log = append(log, s) }}
	if err := e.Run(ctx, protocol.Job{Action: "app.install", App: "mariadb", Version: "11.8"}); err == nil {
		t.Fatal("install ran despite a foreign my.cnf")
	}
	for _, l := range log {
		if strings.HasPrefix(l, "==> [") {
			t.Fatalf("a step ran: %q", l)
		}
	}
	if err := e.Run(ctx, protocol.Job{Action: "app.remove", App: "mariadb", Version: "11.8"}); err != nil {
		t.Fatalf("remove must not be blocked: %v", err)
	}
}

// The agent refuses a conflicting install even when the panel's app list is stale.
func TestPreflightConflictOnHost(t *testing.T) {
	fakeProc(t, "")
	oldCnf, oldApps, oldStates := foreignMyCnf, installedApps, unitStates
	defer func() { foreignMyCnf, installedApps, unitStates = oldCnf, oldApps, oldStates }()
	unitStates = func(context.Context, []string) []unitState { return nil }
	foreignMyCnf = filepath.Join(t.TempDir(), "absent")
	installedApps = func(context.Context) []protocol.InstalledApp {
		return []protocol.InstalledApp{{ID: "mariadb", Version: "11.8"}}
	}
	err := preflight(context.Background(), catalog.Default.App("mysql"))
	if err == nil || !strings.Contains(err.Error(), "MariaDB") {
		t.Fatalf("mysql over mariadb: %v", err)
	}
	if err := preflight(context.Background(), catalog.Default.App("nginx")); err != nil {
		t.Fatalf("nginx: %v", err)
	}
}

// A failed install takes back the repositories it added, and only those.
func TestFailedInstallRemovesAddedSources(t *testing.T) {
	dir := t.TempDir()
	existing, added := filepath.Join(dir, "old.list"), filepath.Join(dir, "new.list")
	os.WriteFile(existing, []byte("deb old\n"), 0o644)
	var log []string
	e := &Executor{Log: func(s string) { log = append(log, s) }}
	for _, p := range []string{existing, added} {
		if err := e.writeAptFile(p, []byte("deb x\n")); err != nil {
			t.Fatal(err)
		}
	}
	e.removeAdded()
	if _, err := os.Stat(added); !os.IsNotExist(err) {
		t.Fatal("new source was kept")
	}
	if _, err := os.Stat(existing); err != nil {
		t.Fatal("a source that existed before was removed")
	}
	if !strings.Contains(strings.Join(log, "\n"), "remove "+added) {
		t.Fatalf("removal not logged: %q", log)
	}
}

// Sources are kept once the packages are installed, even if a later step (the service) fails.
func TestRunStepsKeepsSourcesAfterPackagesInstalled(t *testing.T) {
	steps := []catalog.Step{{Op: "apt_key"}, {Op: "apt_source"}, {Op: "apt_install"}, {Op: "service"}}
	for _, c := range []struct {
		failAt string
		kept   bool
	}{{"apt_install", false}, {"service", true}} {
		dir := t.TempDir()
		src := filepath.Join(dir, "new.list")
		e := &Executor{Log: func(string) {}}
		err := e.runSteps(steps, true, func(st catalog.Step) error {
			if st.Op == "apt_source" {
				return e.writeAptFile(src, []byte("deb x\n"))
			}
			if st.Op == c.failAt {
				return errors.New("boom")
			}
			return nil
		})
		if err == nil {
			t.Fatal("want error")
		}
		if _, statErr := os.Stat(src); (statErr == nil) != c.kept {
			t.Errorf("fail at %s: source kept = %v, want %v", c.failAt, statErr == nil, c.kept)
		}
	}
}

func TestForeignData(t *testing.T) {
	old := mysqlDataDir
	defer func() { mysqlDataDir = old }()
	mysqlDataDir = t.TempDir()
	if foreignData("mysql") != "" || foreignData("mariadb") != "" {
		t.Fatal("empty data folder must pass")
	}
	os.WriteFile(filepath.Join(mysqlDataDir, "aria_log_control"), nil, 0o600)
	if got := foreignData("mysql"); got != "MariaDB" {
		t.Fatalf("mysql over mariadb data: %q", got)
	}
	if foreignData("mariadb") != "" || foreignData("nginx") != "" {
		t.Fatal("mariadb reinstall over its own data must pass")
	}
	os.Remove(filepath.Join(mysqlDataDir, "aria_log_control"))
	os.WriteFile(filepath.Join(mysqlDataDir, "mysql.ibd"), nil, 0o600)
	if got := foreignData("mariadb"); got != "MySQL" {
		t.Fatalf("mariadb over mysql data: %q", got)
	}
	if foreignData("mysql") != "" {
		t.Fatal("mysql reinstall over its own data must pass")
	}
}

func TestSecureMySQLRoot(t *testing.T) {
	old := mysqlRoot
	defer func() { mysqlRoot = old }()
	for _, c := range []struct {
		login string
		alter bool
	}{
		{"auth_socket\t0\n", false},           // already socket
		{"caching_sha2_password\t0\n", false}, // has a password: leave it
		{"caching_sha2_password\t1\n", true},  // no password: lock it
	} {
		var queries []string
		mysqlRoot = func(_ context.Context, q string) (string, error) {
			queries = append(queries, q)
			if q == rootLoginQuery {
				return c.login, nil
			}
			return "", nil
		}
		(&Executor{Log: func(string) {}}).secureMySQLRoot(context.Background())
		altered := strings.Contains(strings.Join(queries, ";"), "IDENTIFIED WITH auth_socket")
		if altered != c.alter {
			t.Errorf("%q: altered = %v", c.login, altered)
		}
	}
}

func TestMySQLOtherBranch(t *testing.T) {
	old := installedPackages
	defer func() { installedPackages = old }()
	set := func(m map[string]string) { installedPackages = func(context.Context) map[string]string { return m } }

	set(map[string]string{"mysql-common": "1:11.8.10+maria~ubu2604", "nginx": "1.29.0"})
	if err := mysqlOtherBranch(context.Background(), "8.4"); err != nil {
		t.Fatalf("no MySQL packages must pass: %v", err)
	}
	set(map[string]string{"mysql-community-client": "8.4.13.1-1ubuntu26.04"})
	if err := mysqlOtherBranch(context.Background(), "8.4"); err != nil {
		t.Fatalf("same branch must pass: %v", err)
	}
	set(map[string]string{"mysql-community-client": "9.7.4.1-1ubuntu26.04", "mysql-community-server-core": "9.7.4.1-1ubuntu26.04"})
	err := mysqlOtherBranch(context.Background(), "8.4")
	if err == nil || !strings.Contains(err.Error(), "MySQL 9.7") ||
		!strings.Contains(err.Error(), "apt-get purge mysql-community-client mysql-community-server-core") {
		t.Fatalf("9.7 leftovers must block 8.4: %v", err)
	}
	set(map[string]string{"mysql-community-client": "8.4.13.1-1ubuntu26.04"})
	if mysqlOtherBranch(context.Background(), "9.7") == nil {
		t.Fatal("8.4 packages must block 9.7")
	}
}

// A my.cnf written by another panel after the install blocks starts and config changes with
// its reason, instead of a bare "systemctl start failed"; stopping still works.
func TestServiceControlForeignMyCnf(t *testing.T) {
	old := foreignMyCnf
	defer func() { foreignMyCnf = old }()
	foreignMyCnf = filepath.Join(t.TempDir(), "my.cnf")
	os.WriteFile(foreignMyCnf, []byte("[mysqld]\ndatadir = /www/server/data\n"), 0o644)

	var log []string
	e := &Executor{DryRun: true, Log: func(s string) { log = append(log, s) }}
	ctx := context.Background()
	for _, op := range []string{"start", "restart", "reload"} {
		err := e.ServiceControl(ctx, spec.Service{App: "mariadb", Version: "11.8", Op: op})
		if err == nil || !strings.Contains(err.Error(), "/www/server/data") {
			t.Fatalf("%s: %v", op, err)
		}
	}
	if len(log) != 0 {
		t.Fatalf("systemctl ran: %q", log)
	}
	if err := e.ServiceControl(ctx, spec.Service{App: "mariadb", Version: "11.8", Op: "stop"}); err != nil {
		t.Fatalf("stop must not be blocked: %v", err)
	}
	if err := e.AppConfig(ctx, spec.AppConfig{App: "mariadb", Version: "11.8", Values: map[string]string{}}); err == nil ||
		!strings.Contains(err.Error(), "my.cnf") {
		t.Fatalf("config: %v", err)
	}
	if myCnfConflict("redis") != nil {
		t.Fatal("other apps are not affected")
	}
	os.Remove(foreignMyCnf)
	if err := e.ServiceControl(ctx, spec.Service{App: "mariadb", Version: "11.8", Op: "start"}); err != nil {
		t.Fatalf("no file: %v", err)
	}
}
