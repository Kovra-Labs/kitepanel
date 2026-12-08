package agent

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/kitepanel/kitepanel/internal/catalog"
)

// listeningPorts lists TCP ports in use on this host with the owning process; tests replace it.
var listeningPorts = func(ctx context.Context) map[int]string {
	out, _ := output(ctx, "ss", "-H", "-ltnp")
	used := map[int]string{}
	for _, l := range parseSS(out) {
		if _, ok := used[l.Port]; !ok || used[l.Port] == "" {
			used[l.Port] = l.Process
		}
	}
	return used
}

// pickPort returns a free port for an app about to be installed when its default port is
// already taken (another database, a Docker container…), or 0 when the default is free.
func (e *Executor) pickPort(ctx context.Context, app *catalog.App) int {
	if app.Port == 0 || app.Config == nil || e.DryRun {
		return 0
	}
	used := listeningPorts(ctx)
	owner, taken := used[app.Port]
	if !taken {
		return 0
	}
	for p := app.Port + 1; p < app.Port+100 && p <= 65535; p++ {
		if _, ok := used[p]; !ok {
			if owner == "" {
				owner = "another program"
			}
			e.Log(fmt.Sprintf("port %d is already used by %s: %s will listen on port %d", app.Port, owner, app.Name, p))
			return p
		}
	}
	e.Log(fmt.Sprintf("note: port %d is in use and no free port was found near it", app.Port))
	return 0
}

// setPort writes the port into the app's KitePanel config file, keeping its other settings.
func (e *Executor) setPort(app *catalog.App, env catalog.Env, port int) error {
	cfg := app.Config
	path := env.Expand(cfg.File)
	var line string
	switch cfg.Format {
	case "cnf":
		line = fmt.Sprintf("port = %d", port)
	case "redis":
		line = fmt.Sprintf("port %d", port)
	case "pg":
		line = fmt.Sprintf("port = '%d'", port)
	default:
		return fmt.Errorf("cannot set the port of %s", app.Name)
	}
	old, _ := os.ReadFile(path)
	var b strings.Builder
	header := false
	for _, l := range strings.Split(strings.TrimRight(string(old), "\n"), "\n") {
		if l == "" {
			continue
		}
		if k, _ := confKV(l); k == "port" {
			continue
		}
		header = header || strings.TrimSpace(l) == "[mysqld]"
		b.WriteString(l + "\n")
	}
	if b.Len() == 0 {
		b.WriteString("# Managed by KitePanel (App Store → Configure). Manual changes are overwritten.\n")
	}
	if cfg.Format == "cnf" && !header {
		b.WriteString("[mysqld]\n")
	}
	b.WriteString(line + "\n")
	if cfg.Include != "" {
		if err := e.ensureInclude(env.Expand(cfg.Include), path); err != nil {
			return err
		}
	}
	return e.writeFile(path, []byte(b.String()), 0o644)
}

// portFiles are read in order for an installed app's port: the KitePanel override first,
// then the main file the package ships.
var portFiles = map[string][]string{
	"postgresql": {"/etc/postgresql/{version}/main/postgresql.conf"},
	"redis":      {"/etc/redis/redis.conf"},
}

// appPort is the port an installed app is configured for (its default when not set).
func appPort(app *catalog.App, version string) int {
	if app.Port == 0 || app.Config == nil {
		return 0
	}
	env := catalog.Env{Version: version}
	for _, f := range append([]string{app.Config.File}, portFiles[app.ID]...) {
		if p := filePort(env.Expand(f)); p > 0 {
			return p
		}
	}
	return app.Port
}

// filePort reads a "port" setting from a cnf, pg or redis style file.
func filePort(path string) int {
	f, err := os.Open(path)
	if err != nil {
		return 0
	}
	defer f.Close()
	port := 0
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if k, v := confKV(sc.Text()); k == "port" {
			if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 65535 {
				port = n // the last one wins, as in the servers themselves
			}
		}
	}
	return port
}

// confKV splits "key = value", "key value" or "key = 'value'" and drops comments.
func confKV(line string) (string, string) {
	line = strings.TrimSpace(line)
	if line == "" || line[0] == '#' || line[0] == ';' || line[0] == '[' {
		return "", ""
	}
	if i := strings.Index(line, "#"); i >= 0 {
		line = strings.TrimSpace(line[:i])
	}
	k, v, ok := strings.Cut(line, "=")
	if !ok {
		f := strings.Fields(line)
		if len(f) < 2 {
			return "", ""
		}
		k, v = f[0], f[1]
	}
	return strings.ToLower(strings.TrimSpace(k)), strings.Trim(strings.TrimSpace(v), `'"`)
}
