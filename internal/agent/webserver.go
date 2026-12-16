package agent

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ourNginx is the nginx binary of the Ubuntu/Debian and nginx.org packages KitePanel manages.
const ourNginx = "/usr/sbin/nginx"

// procRoot and nginxUnit are variables for tests.
var (
	procRoot  = "/proc"
	nginxUnit = "/etc/systemd/system/nginx.service"
)

// foreignNginx finds an nginx that is not KitePanel's, such as BT/aaPanel's /www/server/nginx:
// a running one holds ports 80/443, and a replaced nginx.service makes "systemctl reload nginx"
// reload that one, so KitePanel's websites are never served (visitors get its pages or 502).
// Only root's processes on the host count: a website user's program or a container named nginx
// cannot hold the ports, and must not block work on every other website.
// It returns a description, or "" when there is none.
func foreignNginx() string {
	entries, _ := os.ReadDir(procRoot)
	for _, d := range entries {
		if _, err := strconv.Atoi(d.Name()); err != nil {
			continue
		}
		exe, err := os.Readlink(filepath.Join(procRoot, d.Name(), "exe"))
		if err != nil {
			continue
		}
		exe = strings.TrimSuffix(exe, " (deleted)")
		if filepath.Base(exe) == "nginx" && exe != ourNginx && hostProcess(d.Name()) {
			return "another nginx (" + exe + ") is running"
		}
	}
	if start := unitExecStart(nginxUnit); start != "" && !strings.Contains(start, ourNginx) {
		return nginxUnit + " starts another nginx (" + strings.Fields(start)[0] + ")"
	}
	return ""
}

// hostProcess reports whether a process runs as the agent's own user (root) and outside containers.
func hostProcess(pid string) bool {
	fi, err := os.Stat(filepath.Join(procRoot, pid))
	if err != nil {
		return false
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || int(st.Uid) != os.Geteuid() {
		return false
	}
	own, err1 := os.Readlink(filepath.Join(procRoot, "self", "ns", "pid"))
	ns, err2 := os.Readlink(filepath.Join(procRoot, pid, "ns", "pid"))
	return err1 != nil || err2 != nil || own == ns
}

// unitExecStart returns the first ExecStart command of a systemd unit file, "" if none.
func unitExecStart(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if ok && strings.TrimSpace(k) == "ExecStart" {
			v = strings.TrimLeft(strings.TrimSpace(v), "@-:+!")
			if strings.TrimSpace(v) != "" {
				return strings.TrimSpace(v)
			}
		}
	}
	return ""
}

// foreignNginxError explains how to hand ports 80/443 back to KitePanel's nginx.
func foreignNginxError(what string) error {
	return fmt.Errorf("%s, probably from another control panel (BT/aaPanel), so KitePanel's websites are not served: "+
		"visitors get that server's pages or 502 Bad Gateway. Stop it and start KitePanel's nginx: "+
		"sudo systemctl stop nginx && sudo systemctl disable nginx && "+
		"(test -f %s && sudo mv %s /root/nginx.service.other-panel.bak); "+
		"sudo systemctl daemon-reload && sudo %s -t && sudo systemctl enable --now nginx. "+
		"Websites still served by the other panel stop until they are added to KitePanel",
		what, nginxUnit, nginxUnit, ourNginx)
}

// checkNginx refuses work that only takes effect through KitePanel's nginx.
func checkNginx() error {
	if what := foreignNginx(); what != "" {
		return foreignNginxError(what)
	}
	return nil
}
