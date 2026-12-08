package agent

import (
	"context"
	"os/exec"
	"strings"
)

// rootLoginQuery reports how root@localhost logs in: its plugin and whether it has no password.
const rootLoginQuery = "SELECT plugin, authentication_string = '' FROM mysql.user WHERE user = 'root' AND host = 'localhost'"

// mysqlRoot runs a query as root over the local socket (the agent's own login).
var mysqlRoot = func(ctx context.Context, query string) (string, error) {
	out, err := exec.CommandContext(ctx, mysqlCLI(), "--protocol=socket", "-uroot", "-N", "-B", "-e", query).Output()
	return string(out), err
}

// secureMySQLRoot makes root@localhost log in through the local socket only. A fresh MySQL
// data folder can leave root without a password, open to every user on the server.
func (e *Executor) secureMySQLRoot(ctx context.Context) {
	if e.DryRun {
		return
	}
	out, err := mysqlRoot(ctx, rootLoginQuery)
	if err != nil {
		e.Log("note: could not check how the MySQL root user logs in")
		return
	}
	f := strings.Fields(out)
	if len(f) != 2 || f[0] == "auth_socket" || f[1] != "1" {
		return // socket login already, or root has a password
	}
	e.Log("==> MySQL root had no password: switching it to socket login (auth_socket)")
	_, _ = mysqlRoot(ctx, "INSTALL PLUGIN auth_socket SONAME 'auth_socket.so'") // fails harmlessly when loaded
	if _, err := mysqlRoot(ctx, "ALTER USER 'root'@'localhost' IDENTIFIED WITH auth_socket"); err != nil {
		e.Log("WARNING: could not switch MySQL root to socket login; set a root password by hand")
		return
	}
	e.Log("MySQL root now logs in only as the server's root user, without a password")
}
