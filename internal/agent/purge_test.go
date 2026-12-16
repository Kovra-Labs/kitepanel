package agent

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/protocol"
)

// purgeEnv points every path of a purge into a temp folder and fakes a host without packages.
func purgeEnv(t *testing.T) (*Executor, string, *[]string) {
	t.Helper()
	fakeProc(t, "")
	oldRoot, oldData, oldApt, oldFiles, oldApps := purgeRoot, mysqlDataDir, aptRoot, packageFiles, installedApps
	t.Cleanup(func() {
		purgeRoot, mysqlDataDir, aptRoot, packageFiles, installedApps = oldRoot, oldData, oldApt, oldFiles, oldApps
	})
	purgeRoot = t.TempDir()
	mysqlDataDir, aptRoot = purgeRoot+"/var/lib/mysql", purgeRoot+"/etc/apt"
	packageFiles = func(context.Context, string) map[string]bool { return nil }
	installedApps = noApps
	log := &[]string{}
	return &Executor{Log: func(s string) { *log = append(*log, s) }}, purgeRoot, log
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

// Every folder an app may delete must be its own: never a shared one such as /etc or /var/lib.
func TestCatalogDataPathsAreNarrow(t *testing.T) {
	for _, a := range catalog.Default.Apps {
		for _, v := range a.Versions {
			for _, p := range a.Data {
				p = catalog.Env{Version: v}.Expand(p)
				if !purgeable.MatchString(p) || filepath.Clean(p) != p {
					t.Errorf("%s: %s must not be deletable", a.ID, p)
				}
			}
		}
	}
	for _, p := range []string{"/", "/etc", "/var/lib", "/var/lib/", "/var/lib/*", "/etc/../home", "/home/x", "/www/wwwroot", "/usr/local", "/var/log/*"} {
		if purgeable.MatchString(p) && filepath.Clean(p) == p {
			t.Errorf("%s accepted", p)
		}
	}
}

func TestPurgeDataLeavesNothing(t *testing.T) {
	e, root, _ := purgeEnv(t)
	put(t, root+"/var/lib/mysql/aria_log_control", "")
	put(t, root+"/var/lib/mysql/shop/t.ibd", "x")
	put(t, root+"/etc/mysql/conf.d/99-kitepanel.cnf", "x")
	put(t, root+"/var/log/mysql/error.log", "x")
	put(t, root+"/var/lib/redis/dump.rdb", "x")
	if err := e.purgeData(t.Context(), catalog.Default.App("mariadb"), "11.8", false); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/var/lib/mysql", "/etc/mysql", "/var/log/mysql"} {
		if exists(root + p) {
			t.Errorf("%s is left", p)
		}
	}
	if !exists(root + "/var/lib/redis/dump.rdb") {
		t.Error("another app's data was deleted")
	}
}

// Only the removed version goes; a second PHP or PostgreSQL keeps its files.
func TestPurgeDataOneVersion(t *testing.T) {
	e, root, _ := purgeEnv(t)
	for _, v := range []string{"8.3", "8.4"} {
		put(t, root+"/etc/php/"+v+"/fpm/php.ini", "x")
		put(t, root+"/var/log/php"+v+"-fpm.log.1", "x")
	}
	if err := e.purgeData(t.Context(), catalog.Default.App("php"), "8.3", false); err != nil {
		t.Fatal(err)
	}
	if exists(root+"/etc/php/8.3") || exists(root+"/var/log/php8.3-fpm.log.1") {
		t.Error("8.3 is left")
	}
	if !exists(root+"/etc/php/8.4/fpm/php.ini") || !exists(root+"/var/log/php8.4-fpm.log.1") {
		t.Error("8.4 was deleted")
	}
}

func TestPurgeKeepsWhatWebsitesUse(t *testing.T) {
	e, root, _ := purgeEnv(t)
	put(t, root+"/etc/letsencrypt/live/shop.com/fullchain.pem", "x")
	put(t, root+"/var/log/letsencrypt/letsencrypt.log", "x")
	put(t, root+"/etc/php/8.3/fpm/pool.d/kp-tools.conf", "x")
	if websitesUse("certbot", "") || websitesUse("nginx", "") || websitesUse("php", "8.3") {
		t.Fatal("no website uses anything yet")
	}
	put(t, root+"/etc/nginx/conf.d/kp-shop.com.conf", "ssl_certificate /etc/letsencrypt/live/shop.com/fullchain.pem;")
	put(t, root+"/etc/php/8.3/fpm/pool.d/kp-shop.com.conf", "x")
	if !websitesUse("certbot", "") || !websitesUse("nginx", "") || !websitesUse("php", "8.3") || websitesUse("php", "8.4") {
		t.Fatal("a website's files were not noticed")
	}
	if err := e.purgeData(t.Context(), catalog.Default.App("certbot"), "latest", true); err != nil {
		t.Fatal(err)
	}
	if !exists(root+"/etc/letsencrypt/live/shop.com/fullchain.pem") || exists(root+"/var/log/letsencrypt") {
		t.Error("certificates must stay, logs must go")
	}
}

// mysql-common can stay for another program: its files and the my.cnf link are not ours to delete.
func TestPurgeKeepsFilesOfOtherPackages(t *testing.T) {
	e, root, _ := purgeEnv(t)
	dir := root + "/etc/mysql"
	put(t, dir+"/my.cnf.fallback", "x")
	put(t, dir+"/conf.d/mysqldump.cnf", "x")
	put(t, dir+"/conf.d/99-kitepanel.cnf", "x")
	put(t, dir+"/mariadb.conf.d/50-server.cnf", "x")
	os.Symlink("/etc/alternatives/my.cnf", dir+"/my.cnf")
	out := "mysql-common: " + dir + "/my.cnf.fallback\nmysql-common:all: " + dir + "/conf.d/mysqldump.cnf\n" +
		"mariadb-server: " + dir + "/mariadb.conf.d/50-server.cnf\n"
	packageFiles = func(_ context.Context, d string) map[string]bool {
		return ownedPaths(out, d, map[string]string{"mysql-common": "5.8"}) // mariadb-server is gone
	}
	if err := e.purgePath(t.Context(), dir); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]bool{"my.cnf": true, "my.cnf.fallback": true, "conf.d/mysqldump.cnf": true, "conf.d/99-kitepanel.cnf": false, "mariadb.conf.d": false} {
		if exists(dir+"/"+p) != want {
			t.Errorf("%s: kept = %v, want %v", p, !want, want)
		}
	}
}

func TestPurgePathStopsAtMountsLinksAndRunningServers(t *testing.T) {
	e, root, _ := purgeEnv(t)
	vol := root + "/var/lib/docker/volumes/x/_data"
	put(t, vol+"/photo.jpg", "x")
	mounts := filepath.Join(procRoot, "self", "mountinfo")
	os.WriteFile(mounts, []byte("36 35 98:0 /home/me "+vol+" rw - ext4 /dev/sda1 rw\n"), 0o644)
	if err := e.purgePath(t.Context(), root+"/var/lib/docker"); err == nil || !exists(vol+"/photo.jpg") {
		t.Fatalf("deleted through a mount: %v", err)
	}

	put(t, root+"/data/mysql/ibdata1", "x")
	os.Symlink(root+"/data/mysql", mysqlDataDir)
	if err := e.purgePath(t.Context(), mysqlDataDir); err != nil || exists(mysqlDataDir) || !exists(root+"/data/mysql/ibdata1") {
		t.Fatalf("only the link may go: %v", err)
	}

	put(t, mysqlDataDir+"/ibdata1", "x")
	os.MkdirAll(procRoot+"/77", 0o755)
	os.Symlink(mysqlDataDir, procRoot+"/77/cwd")
	if err := e.purgePath(t.Context(), mysqlDataDir); err == nil || !exists(mysqlDataDir+"/ibdata1") {
		t.Fatalf("deleted the data of a running server: %v", err)
	}
	if err := e.moveAside(mysqlDataDir, "MariaDB"); err == nil || !strings.Contains(err.Error(), "running") {
		t.Fatalf("moved the data of a running server: %v", err)
	}
}

// Installing MySQL over the data of a removed MariaDB keeps that data under another name.
func TestForeignDataIsMovedAside(t *testing.T) {
	e, root, _ := purgeEnv(t)
	put(t, mysqlDataDir+"/aria_log_control", "data")
	if err := e.clearForeignData("mariadb"); err != nil || !exists(mysqlDataDir) {
		t.Fatalf("its own data must stay: %v", err)
	}
	if err := e.clearForeignData("mysql"); err != nil {
		t.Fatal(err)
	}
	baks, _ := filepath.Glob(root + "/var/lib/mysql.mariadb-*.bak/aria_log_control")
	if exists(mysqlDataDir) || len(baks) != 1 {
		t.Fatalf("not moved: %v", baks)
	}
}

func TestPurgeRepos(t *testing.T) {
	e, root, _ := purgeEnv(t)
	src, key := aptRoot+"/sources.list.d/", aptRoot+"/keyrings/"
	env := catalog.Env{Distro: "ubuntu", Codename: "noble", Arch: "amd64", Version: "8.3"}
	for _, f := range []string{"ondrej-php", "ondrej-apache2"} {
		put(t, src+"kitepanel-"+f+".list", "deb [signed-by=/etc/apt/keyrings/ondrej.asc] x y main")
	}
	put(t, src+"kitepanel-mariadb.list", "deb [signed-by=/etc/apt/keyrings/mariadb.gpg] x y main")
	put(t, key+"ondrej.asc", "k")
	put(t, key+"mariadb.gpg", "k")

	installedApps = func(context.Context) []protocol.InstalledApp {
		return []protocol.InstalledApp{{ID: "php", Version: "8.4"}}
	}
	e.purgeRepos(t.Context(), catalog.Default.App("php"), env)
	if !exists(src + "kitepanel-ondrej-php.list") {
		t.Fatal("PHP 8.4 still needs the repository")
	}
	installedApps = noApps
	e.purgeRepos(t.Context(), catalog.Default.App("php"), env)
	if exists(src+"kitepanel-ondrej-php.list") || !exists(key+"ondrej.asc") {
		t.Fatal("the source must go, the key Apache shares must stay")
	}
	e.purgeRepos(t.Context(), catalog.Default.App("mariadb"), env)
	if exists(src+"kitepanel-mariadb.list") || exists(key+"mariadb.gpg") {
		t.Fatalf("MariaDB's repository is left in %s", root)
	}
}

func TestSimulatedRemovals(t *testing.T) {
	out := "Reading package lists...\nPurg mysql-server [8.4.1]\nRemv galera-4 [26.4]\nInst foo [1]\nPurg -x [1]\n"
	if got := simulatedRemovals(out); !slices.Equal(got, []string{"mysql-server", "galera-4"}) {
		t.Fatalf("got %v", got)
	}
}

// Without purge a removal keeps everything, as older panels and API clients expect.
func TestRemoveOnlyPurgesWhenAsked(t *testing.T) {
	fakeProc(t, "")
	for _, purge := range []bool{false, true} {
		var log []string
		e := &Executor{OS: OSInfo{ID: "ubuntu", Codename: "noble"}, DryRun: true, Log: func(s string) { log = append(log, s) }}
		data, err := e.Do(t.Context(), protocol.Job{Action: catalog.ActionRemove, App: "mysql", Version: "8.4", Purge: purge})
		if err != nil {
			t.Fatal(err)
		}
		all := strings.Join(log, "\n")
		if strings.Contains(all, "would delete /var/lib/mysql") != purge || strings.Contains(all, "purge -y") != purge || (string(data) == `{"purged":true}`) != purge {
			t.Errorf("purge=%v: %s\n%s", purge, data, all)
		}
	}
}

// The agent stops the service itself: package scripts may be refused by policy-rc.d.
func TestRemoveStopsServiceFirst(t *testing.T) {
	fakeProc(t, "")
	for app, want := range map[string][2]string{
		"mariadb":    {"11.8", "$ systemctl stop mariadb"},
		"php":        {"8.3", "$ systemctl stop php8.3-fpm"},
		"postgresql": {"17", "$ systemctl stop postgresql@17-*"},
		"docker":     {"latest", "$ systemctl stop docker.socket docker containerd"},
	} {
		for _, purge := range []bool{false, true} {
			var log []string
			e := &Executor{OS: OSInfo{ID: "ubuntu", Codename: "noble"}, DryRun: true, Log: func(s string) { log = append(log, s) }}
			if err := e.Run(t.Context(), protocol.Job{Action: catalog.ActionRemove, App: app, Version: want[0], Purge: purge}); err != nil {
				t.Fatal(app, err)
			}
			stop := slices.Index(log, want[1])
			apt := slices.IndexFunc(log, func(l string) bool { return strings.HasPrefix(l, "==> [") })
			if stop < 0 || stop > apt {
				t.Errorf("%s purge=%v: not stopped first: %q", app, purge, log)
			}
		}
	}
}

// Software left running by an earlier removal is stopped before its app, or one it conflicts
// with, is installed. Anything still installed is never touched.
func TestStopOrphans(t *testing.T) {
	old := unitStates
	defer func() { unitStates = old }()
	for _, c := range []struct {
		app, version, exe string
		state             unitState
		stop              bool
	}{
		{"mysql", "8.4", "/usr/sbin/mariadbd (deleted)", unitState{"mariadb.service", "loaded", "active", "77"}, true},
		{"nginx", "mainline", "/usr/sbin/apache2 (deleted)", unitState{"apache2.service", "loaded", "active", "77"}, true},
		{"redis", "latest", "/usr/bin/redis-server (deleted)", unitState{"redis-server.service", "loaded", "active", "77"}, true},
		{"fail2ban", "latest", "/usr/bin/python3.12", unitState{"fail2ban.service", "not-found", "active", "77"}, true}, // Python itself stays
		{"nginx", "mainline", "/usr/sbin/apache2", unitState{"apache2.service", "loaded", "active", "77"}, false},
		{"nginx", "mainline", "", unitState{"apache2.service", "not-found", "inactive", "0"}, false},
	} {
		e, _, log := purgeEnv(t)
		os.MkdirAll(procRoot+"/77", 0o755)
		os.Symlink(c.exe, procRoot+"/77/exe")
		var asked []string
		unitStates = func(_ context.Context, units []string) []unitState { asked = units; return []unitState{c.state} }
		ctx, cancel := context.WithCancel(t.Context())
		cancel() // the stop is logged but never reaches this machine's systemd
		e.stopOrphans(ctx, catalog.Default.App(c.app), c.version)
		if got := slices.Contains(*log, "$ systemctl stop "+c.state.ID); got != c.stop {
			t.Errorf("%s: stopped %s = %v: %q", c.app, c.state.ID, got, *log)
		}
		if !slices.Contains(asked, strings.TrimSuffix(c.state.ID, ".service")) {
			t.Errorf("%s: asked only about %v", c.app, asked)
		}
	}
}

// A service that does not stop keeps its packages: removing them would leave it running on deleted files.
func TestRemoveRefusesWhileRunning(t *testing.T) {
	old := unitStates
	defer func() { unitStates = old }()
	unitStates = func(context.Context, []string) []unitState {
		return []unitState{{"redis-server.service", "loaded", "active", "77"}}
	}
	e, _, log := purgeEnv(t)
	e.OS = OSInfo{ID: "ubuntu", Codename: "noble"}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := e.Run(ctx, protocol.Job{Action: catalog.ActionRemove, App: "redis", Version: "latest", Purge: true})
	if err == nil || !strings.Contains(err.Error(), "does not stop") || strings.Contains(strings.Join(*log, "\n"), "apt") {
		t.Fatalf("%v: %q", err, *log)
	}
}

func TestParseUnits(t *testing.T) {
	got := parseUnits("MainPID=12\nId=a.service\nLoadState=not-found\nActiveState=active\n\nId=b.timer\nLoadState=loaded\nActiveState=inactive\n")
	want := []unitState{{"a.service", "not-found", "active", "12"}, {"b.timer", "loaded", "inactive", "0"}}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v", got)
	}
}
