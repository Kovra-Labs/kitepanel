package agent

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

// foreignMyCnf is read by MariaDB and MySQL before their own /etc/mysql config. Debian and
// Ubuntu packages never ship it, so it is a leftover of another panel (aaPanel, BT, …).
var foreignMyCnf = "/etc/my.cnf"

// preflight stops an install that is known to fail on this server, with a clear reason.
func preflight(appID string) error {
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
		"Move it away first: sudo mv %s %s.bak — existing data is not touched", foreignMyCnf, detail, foreignMyCnf, foreignMyCnf)
}
