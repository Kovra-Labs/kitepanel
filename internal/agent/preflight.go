package agent

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/kitepanel/kitepanel/internal/catalog"
)

// foreignMyCnf is read by MariaDB and MySQL before their own /etc/mysql config. Debian and
// Ubuntu packages never ship it, so it is a leftover of another panel (aaPanel, BT, …).
var foreignMyCnf = "/etc/my.cnf"

// installedApps is DetectApps; tests replace it.
var installedApps = DetectApps

// preflight stops an install that is known to fail or to break this server, with a clear reason.
func preflight(ctx context.Context, app *catalog.App) error {
	// The panel checks conflicts too, but its list can be stale: apt would silently remove
	// the conflicting software (MySQL replacing MariaDB, with its service).
	for _, a := range installedApps(ctx) {
		if slices.Contains(app.Conflicts, a.ID) {
			other := a.ID
			if c := catalog.Default.App(a.ID); c != nil {
				other = c.Name
			}
			return fmt.Errorf("%s conflicts with %s %s, which is installed on this server: remove it first", app.Name, other, a.Version)
		}
	}
	if app.ID == "nginx" {
		return checkNginx()
	}
	if app.ID != "mariadb" && app.ID != "mysql" {
		return nil
	}
	if err := foreignDataDir(app.ID); err != nil {
		return err
	}
	return myCnfConflict(app.ID)
}

// myCnfConflict reports a foreign /etc/my.cnf for MariaDB and MySQL: it can appear after the
// install (another panel writes it) and makes every later start fail on that panel's datadir.
func myCnfConflict(appID string) error {
	if appID != "mariadb" && appID != "mysql" {
		return nil
	}
	f, err := os.Open(foreignMyCnf)
	if err != nil {
		return nil
	}
	defer f.Close()
	detail := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if ok && strings.TrimSpace(k) == "datadir" {
			detail = " (datadir = " + strings.TrimSpace(v) + ")"
			break
		}
	}
	return fmt.Errorf("%s from another control panel%s would override the database settings and stop the server from starting. "+
		"Move it away first: sudo mv %s %s.bak - existing data is not touched", foreignMyCnf, detail, foreignMyCnf, foreignMyCnf)
}

// mysqlDataDir is where the Debian and Ubuntu packages of MariaDB and MySQL keep their data.
var mysqlDataDir = "/var/lib/mysql"

// foreignDataDir refuses to install over the other engine's data: MySQL cannot open MariaDB
// files and the reverse, so the new server would not start. A removed server keeps its data.
func foreignDataDir(appID string) error {
	marker, owner := "aria_log_control", "MariaDB" // only MariaDB writes Aria logs
	if appID == "mariadb" {
		marker, owner = "mysql.ibd", "MySQL" // MySQL 8+ data dictionary
	}
	if _, err := os.Stat(filepath.Join(mysqlDataDir, marker)); err != nil {
		return nil
	}
	return fmt.Errorf("%s still holds %s data, which cannot be opened after the switch, so the database server would not start. "+
		"Back it up and start empty: sudo mv %s %s.%s.bak && sudo install -d -o mysql -g mysql -m 750 %s",
		mysqlDataDir, owner, mysqlDataDir, mysqlDataDir, strings.ToLower(owner), mysqlDataDir)
}

// installedPackages is dpkgInstalledSet; tests replace it.
var installedPackages = dpkgInstalledSet

// mysqlOtherBranch refuses to install a MySQL branch while packages of another branch are
// still in: apt cannot replace them (exact-version dependencies) and MySQL cannot downgrade.
func mysqlOtherBranch(ctx context.Context, version string) error {
	var pkgs []string
	branch := ""
	for pkg, ver := range installedPackages(ctx) {
		if !strings.HasPrefix(pkg, "mysql-community-") {
			continue
		}
		if _, v, ok := strings.Cut(ver, ":"); ok {
			ver = v
		}
		if ver == version || strings.HasPrefix(ver, version+".") {
			continue
		}
		pkgs = append(pkgs, pkg)
		if parts := strings.SplitN(ver, ".", 3); len(parts) >= 2 {
			branch = parts[0] + "." + parts[1]
		}
	}
	if len(pkgs) == 0 {
		return nil
	}
	slices.Sort(pkgs)
	return fmt.Errorf("packages of MySQL %s are still installed (%s), so MySQL %s cannot be installed. "+
		"Remove them first: sudo apt-get purge %s. %s may hold MySQL %s data, which MySQL %s cannot open: "+
		"if you do not need it, move it away: sudo mv %s %s.%s.bak",
		branch, strings.Join(pkgs, ", "), version, strings.Join(pkgs, " "), mysqlDataDir, branch, version, mysqlDataDir, mysqlDataDir, branch)
}
