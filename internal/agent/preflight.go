package agent

import (
	"bufio"
	"context"
	"fmt"
	"os"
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
	if app.ID != "mariadb" && app.ID != "mysql" {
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
		"Move it away first: sudo mv %s %s.bak — existing data is not touched", foreignMyCnf, detail, foreignMyCnf, foreignMyCnf)
}
