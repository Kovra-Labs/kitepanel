package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// Repair checks the host (disk, packages, services, website configs) and fixes what is
// safe to fix: it restarts crashed services after a config test and rewrites website
// configs from the panel's records. Files it does not own are reported, never changed.
func (e *Executor) Repair(ctx context.Context, j spec.RepairJob) (json.RawMessage, error) {
	if err := j.Validate(); err != nil {
		return nil, err
	}
	r := &repairReport{e: e}
	e.repairSystem(ctx, r)
	handled := e.repairServices(ctx, r, j.Sites)
	e.repairFailedUnits(ctx, r, handled)
	e.repairSites(ctx, r, j.Sites)
	b, _ := json.Marshal(r.items)
	return b, nil
}

type repairReport struct {
	e     *Executor
	items []spec.RepairItem
}

func (r *repairReport) add(it spec.RepairItem) {
	r.items = append(r.items, it)
	line := fmt.Sprintf("[%s] %s: %s", it.Status, it.Name, it.Area)
	if it.Detail != "" {
		line += " - " + it.Detail
	}
	r.e.Log(line)
}

// System

func (e *Executor) repairSystem(ctx context.Context, r *repairReport) {
	seen := map[syscall.Fsid]bool{}
	for _, dir := range []string{"/", spec.WebRoot, spec.BackupRoot} {
		var st syscall.Statfs_t
		if syscall.Statfs(dir, &st) != nil || st.Blocks == 0 {
			continue
		}
		if seen[st.Fsid] {
			continue
		}
		seen[st.Fsid] = true
		used := st.Blocks - st.Bfree
		pct := float64(used) * 100 / float64(used+st.Bavail)
		it := spec.RepairItem{Area: "system", Name: "Disk space " + dir, Status: spec.RepairOK, Detail: fmt.Sprintf("%.0f%% used", pct)}
		switch {
		case pct >= 97:
			it.Status, it.Detail = spec.RepairFail, it.Detail+": services may crash; delete old backups or logs"
		case pct >= 90:
			it.Status, it.Detail = spec.RepairWarn, it.Detail+": free some space soon"
		}
		r.add(it)
	}

	if haveCmd("dpkg") {
		out, _ := output(ctx, "dpkg", "--audit")
		if strings.TrimSpace(out) == "" {
			r.add(spec.RepairItem{Area: "system", Name: "Package manager", Status: spec.RepairOK, Detail: "no half-installed packages"})
		} else if err := e.cmd(ctx, "dpkg", append(slices.Clone(dpkgFlags), "--configure", "-a")...); err != nil {
			r.add(spec.RepairItem{Area: "system", Name: "Package manager", Status: spec.RepairFail, Detail: "an interrupted install could not be finished", Log: tail(out, 15)})
		} else {
			r.add(spec.RepairItem{Area: "system", Name: "Package manager", Status: spec.RepairFixed, Detail: "finished an interrupted install (dpkg --configure -a)", Log: tail(out, 15)})
		}
	}
}

// Services

// configTest returns the command that validates a service's configuration, if any.
func configTest(service string) []string {
	switch {
	case service == "nginx":
		return []string{"nginx", "-t"}
	case service == "apache2":
		return []string{"apache2ctl", "configtest"}
	case strings.HasPrefix(service, "php") && strings.HasSuffix(service, "-fpm"):
		return []string{"php-fpm" + strings.TrimSuffix(strings.TrimPrefix(service, "php"), "-fpm"), "-t"}
	}
	return nil
}

func serviceState(ctx context.Context, name string) (active, enabled string) {
	a, _ := output(ctx, "systemctl", "is-active", name)
	en, _ := output(ctx, "systemctl", "is-enabled", name)
	return strings.TrimSpace(a), strings.TrimSpace(en)
}

func journalTail(ctx context.Context, unit string, n int) []string {
	out, _ := output(ctx, "journalctl", "-u", unit, "-n", fmt.Sprint(n), "--no-pager", "-o", "cat")
	return tail(out, n)
}

// logJournal copies a failed unit's last log lines into the job log, where the cause shows.
func (e *Executor) logJournal(ctx context.Context, unit string) {
	if e.DryRun {
		return
	}
	for _, l := range journalTail(ctx, unit, 15) {
		e.Log("  " + l)
	}
}

// repairServices checks every service of installed software and of app websites.
// It returns the units it looked at.
func (e *Executor) repairServices(ctx context.Context, r *repairReport, sites []spec.Site) map[string]bool {
	handled := map[string]bool{}
	var units []string
	for _, a := range DetectApps(ctx) {
		if n, err := serviceName(a.ID, a.Version); err == nil && !handled[n] {
			handled[n] = true
			if a.Status == "" && catalog.Default.App(a.ID).PerSite {
				continue // its service is off on purpose
			}
			units = append(units, n)
		}
	}
	for _, s := range sites {
		if s.UsesWeb() && (fileExists(webUnitPath(s.Domain)) || e.DryRun) {
			n := strings.TrimSuffix(webUnitName(s.Domain), ".service")
			handled[n] = true
			if s.Enabled {
				units = append(units, n)
			}
		}
		if s.IsApp() && (fileExists(appUnitPath(s.Domain)) || e.DryRun) {
			n := strings.TrimSuffix(appUnitName(s.Domain), ".service")
			handled[n] = true
			units = append(units, n)
		}
	}
	if len(units) == 0 {
		r.add(spec.RepairItem{Area: "services", Name: "Services", Status: spec.RepairSkip, Detail: "no managed services installed"})
	}
	foreign := ""
	if !e.DryRun {
		foreign = foreignNginx()
	}
	for _, n := range units {
		if n == "nginx" && foreign != "" {
			// Restarting "nginx" would restart the other panel's server, not KitePanel's.
			r.add(spec.RepairItem{Area: "services", Name: "nginx", Status: spec.RepairFail, Detail: foreignNginxError(foreign).Error()})
			continue
		}
		e.repairService(ctx, r, n)
	}
	return handled
}

func (e *Executor) repairService(ctx context.Context, r *repairReport, name string) {
	if e.DryRun {
		r.add(spec.RepairItem{Area: "services", Name: name, Status: spec.RepairOK, Detail: "running (dry-run)"})
		return
	}
	active, enabled := serviceState(ctx, name)
	switch {
	case active == "active" || active == "reloading" || active == "activating":
		if err := myCnfConflict(name); err != nil {
			r.add(spec.RepairItem{Area: "services", Name: name, Status: spec.RepairWarn, Detail: "running, but its next restart will fail: " + err.Error()})
			return
		}
		r.add(spec.RepairItem{Area: "services", Name: name, Status: spec.RepairOK, Detail: "running"})
		return
	case active != "failed" && enabled != "enabled":
		r.add(spec.RepairItem{Area: "services", Name: name, Status: spec.RepairSkip, Detail: "stopped and disabled on purpose; start it from the App Store if needed"})
		return
	}
	logs := journalTail(ctx, name, 20)
	// Restarting would fail the same way: the fix is moving the other panel's file.
	if err := myCnfConflict(name); err != nil {
		r.add(spec.RepairItem{Area: "services", Name: name, Status: spec.RepairFail, Detail: err.Error() + ". It was not restarted", Log: logs})
		return
	}
	if t := configTest(name); t != nil && haveCmd(t[0]) {
		if out, err := output(ctx, t[0], t[1:]...); err != nil {
			r.add(spec.RepairItem{Area: "services", Name: name, Status: spec.RepairFail,
				Detail: "configuration test failed, so it was not restarted (" + strings.Join(t, " ") + ")", Log: tail(out, 20)})
			return
		}
	}
	_ = e.cmd(ctx, "systemctl", "reset-failed", name)
	if err := e.cmd(ctx, "systemctl", "restart", name); err == nil {
		time.Sleep(2 * time.Second)
		if a, _ := serviceState(ctx, name); a == "active" {
			r.add(spec.RepairItem{Area: "services", Name: name, Status: spec.RepairFixed, Detail: "was " + active + ", restarted", Log: logs})
			return
		}
	}
	r.add(spec.RepairItem{Area: "services", Name: name, Status: spec.RepairFail, Detail: "was " + active + " and does not stay up after a restart", Log: journalTail(ctx, name, 20)})
}

// repairFailedUnits reports other failed units; they are not KitePanel's, so they are left alone.
func (e *Executor) repairFailedUnits(ctx context.Context, r *repairReport, handled map[string]bool) {
	if !haveCmd("systemctl") {
		return
	}
	out, _ := output(ctx, "systemctl", "list-units", "--state=failed", "--type=service", "--no-legend", "--plain")
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) == 0 || !strings.HasSuffix(f[0], ".service") {
			continue
		}
		name := strings.TrimSuffix(f[0], ".service")
		if handled[name] || !serviceRe.MatchString(name) {
			continue
		}
		r.add(spec.RepairItem{Area: "services", Name: name, Status: spec.RepairWarn,
			Detail: "failed; not managed by KitePanel, so it was left alone. Check it in the Terminal", Log: journalTail(ctx, name, 15)})
	}
}

// Websites

var nginxErrFile = regexp.MustCompile(` in (/[^\s:]+):\d+`)

func (e *Executor) repairSites(ctx context.Context, r *repairReport, sites []spec.Site) {
	if len(sites) == 0 {
		return
	}
	if e.DryRun {
		for _, s := range sites {
			r.add(spec.RepairItem{Area: "websites", Name: s.Domain, Status: spec.RepairSkip, Detail: "configs are not checked in dry-run"})
		}
		return
	}
	if !haveCmd("nginx") {
		r.add(spec.RepairItem{Area: "websites", Name: "nginx", Status: spec.RepairFail, Detail: "nginx is not installed: install it from the App Store"})
		return
	}
	known := map[string]spec.Site{}
	for _, s := range sites {
		known[s.Domain] = s
	}
	// A broken file blocks every reload, so clear those first.
	for range 5 {
		out, err := output(ctx, "nginx", "-t")
		if err == nil {
			break
		}
		m := nginxErrFile.FindStringSubmatch(out)
		if m == nil || filepath.Dir(m[1]) != nginxConfDir || !strings.HasPrefix(filepath.Base(m[1]), "kp-") {
			file := "unknown file"
			if m != nil {
				file = m[1]
			}
			r.add(spec.RepairItem{Area: "websites", Name: "nginx configuration", Status: spec.RepairFail,
				Detail: "error in " + file + ", which KitePanel does not manage: fix it in the Terminal", Log: tail(out, 15)})
			return
		}
		domain := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(m[1]), "kp-"), ".conf")
		if s, ok := known[domain]; ok {
			p := SitePathsFor(s)
			_ = e.ensureErrorPages(s, p)
			_ = e.writeFile(m[1], []byte(SiteVhost(s, p, s.SSL && fileExists(p.CertDir+"/fullchain.pem"))), vhostMode(s))
			r.add(spec.RepairItem{Area: "websites", Name: domain, Status: spec.RepairFixed, Detail: "broken nginx config rewritten", Log: tail(out, 8)})
			continue
		}
		aside := m[1] + ".broken-" + time.Now().Format("20060102-150405")
		if err := os.Rename(m[1], aside); err != nil {
			r.add(spec.RepairItem{Area: "websites", Name: domain, Status: spec.RepairFail, Detail: "broken config of an unknown website: " + err.Error()})
			return
		}
		r.add(spec.RepairItem{Area: "websites", Name: domain, Status: spec.RepairFixed, Detail: "broken config of a website the panel does not know was moved to " + aside})
	}
	for _, s := range sites {
		e.repairSite(ctx, r, s)
	}
}

func (e *Executor) repairSite(ctx context.Context, r *repairReport, s spec.Site) {
	p := SitePathsFor(s)
	var problems []string
	if _, err := user.Lookup(s.User); err != nil {
		problems = append(problems, "Linux user "+s.User+" missing")
	}
	if !fileExists(p.Base) {
		problems = append(problems, "website folder missing (recreated empty)")
	}
	certOK := fileExists(p.CertDir + "/fullchain.pem")
	if s.SSL && !certOK {
		r.add(spec.RepairItem{Area: "websites", Name: s.Domain, Status: spec.RepairWarn, Detail: "SSL certificate missing: served over HTTP until you issue SSL again"})
		s.SSL, s.ForceHTTPS = false, false
	}
	if cur, err := os.ReadFile(vhostPath(s.Domain)); err != nil {
		problems = append(problems, "nginx config missing")
	} else if !bytes.Equal(cur, []byte(SiteVhost(s, p, s.SSL))) {
		problems = append(problems, "nginx config changed")
	}
	if s.Type == "php" {
		if cur, err := os.ReadFile(poolPath(s.PHPVersion, s.Domain)); err != nil {
			problems = append(problems, "PHP-FPM pool missing")
		} else if !bytes.Equal(cur, []byte(RenderFPMPool(s, p, nginxUser()))) {
			problems = append(problems, "PHP-FPM pool changed")
		}
	}
	if s.UsesWeb() && s.Enabled {
		conf, err := os.ReadFile(webConfPath(s.Domain))
		unit, err2 := os.ReadFile(webUnitPath(s.Domain))
		if err != nil || err2 != nil {
			problems = append(problems, spec.WebServers[s.WebServer]+" config missing")
		} else if !bytes.Equal(conf, []byte(SiteWebConf(s, p, s.SSL))) || !bytes.Equal(unit, []byte(RenderWebUnit(s, p.LogDir))) {
			problems = append(problems, spec.WebServers[s.WebServer]+" config changed")
		}
	}
	if len(problems) == 0 {
		r.add(spec.RepairItem{Area: "websites", Name: s.Domain, Status: spec.RepairOK, Detail: "configs match the panel"})
		return
	}
	if _, err := e.SiteApply(ctx, s, false); err != nil {
		r.add(spec.RepairItem{Area: "websites", Name: s.Domain, Status: spec.RepairFail, Detail: strings.Join(problems, ", ") + ": " + err.Error()})
		return
	}
	r.add(spec.RepairItem{Area: "websites", Name: s.Domain, Status: spec.RepairFixed, Detail: strings.Join(problems, ", ") + "; rebuilt from the panel"})
}

// tail returns the last n non-empty lines of s.
func tail(s string, n int) []string {
	var out []string
	for _, l := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		if l = strings.TrimRight(l, "\r"); strings.TrimSpace(l) != "" {
			out = append(out, l)
		}
	}
	if len(out) > n {
		out = out[len(out)-n:]
	}
	return out
}
