package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"

	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/tlsutil"
)

// Enroll exchanges a one-time token for this server's permanent credentials.
func Enroll(ctx context.Context, url, token, fingerprint, configPath string) error {
	url = strings.TrimRight(url, "/")
	client := &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{TLSClientConfig: tlsutil.PinnedConfig(fingerprint)}}
	body, _ := json.Marshal(map[string]string{"token": token})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url+"/api/agent/enroll", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("enrollment rejected: HTTP %d", res.StatusCode)
	}
	var out struct {
		ServerID FlexID `json:"server_id"`
		Secret   string `json:"secret"`
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return err
	}
	return (&Config{URL: url, ServerID: out.ServerID, Secret: out.Secret, Fingerprint: fingerprint}).Save(configPath)
}

type Agent struct {
	cfg      *Config
	version  string
	dryRun   bool
	interval time.Duration
	osInfo   OSInfo
	jobMu    sync.Mutex // one change at a time: apt holds a global lock anyway
	terms    *Terminals
	rpc      *RPC
}

func New(cfg *Config, version string, dryRun bool) *Agent {
	return &Agent{cfg: cfg, version: version, dryRun: dryRun, interval: 2 * time.Second, osInfo: ReadOSInfo(), terms: NewTerminals(),
		rpc: NewRPC(dryRun)}
}

// Run connects to the controller and reconnects with backoff until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	backoff := time.Second
	for ctx.Err() == nil {
		start := time.Now()
		err := a.session(ctx)
		if ctx.Err() != nil {
			return
		}
		if time.Since(start) > time.Minute {
			backoff = time.Second
		}
		slog.Warn("disconnected from controller", "err", err, "retry_in", backoff)
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

func (a *Agent) session(ctx context.Context) error {
	wsURL := "ws" + strings.TrimPrefix(a.cfg.URL, "http") + "/api/agent/ws"
	hc := &http.Client{Transport: &http.Transport{TLSClientConfig: tlsutil.PinnedConfig(a.cfg.Fingerprint)}}
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	conn, _, err := websocket.Dial(dctx, wsURL, &websocket.DialOptions{
		HTTPClient: hc,
		HTTPHeader: http.Header{"Authorization": {"Bearer " + string(a.cfg.ServerID) + "." + a.cfg.Secret}},
	})
	cancel()
	if err != nil {
		return err
	}
	defer conn.CloseNow()
	conn.SetReadLimit(8 << 20)
	slog.Info("connected to controller", "url", a.cfg.URL, "server_id", a.cfg.ServerID, "dry_run", a.dryRun)

	ctx, stop := context.WithCancel(ctx)
	defer stop()
	defer a.terms.CloseAll()
	out := make(chan []byte, 256)
	send := func(typ string, id string, data any) {
		b, err := protocol.Encode(typ, id, data)
		if err != nil {
			return
		}
		select {
		case out <- b:
		case <-ctx.Done():
		}
	}

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-out:
				wctx, c := context.WithTimeout(ctx, 15*time.Second)
				err := conn.Write(wctx, websocket.MessageText, b)
				c()
				if err != nil {
					stop()
					return
				}
			}
		}
	}()

	host, _ := os.Hostname()
	mem := readMeminfo()
	send(protocol.TypeHello, "", protocol.Hello{Hostname: host, OS: a.osInfo.ID, OSVersion: a.osInfo.VersionID, Codename: a.osInfo.Codename,
		Arch: runtime.GOARCH, AgentVersion: a.version, CPUs: runtime.NumCPU(), MemTotal: mem["MemTotal"], DryRun: a.dryRun})
	send(protocol.TypeApps, "", DetectApps(ctx))

	go func() {
		col := &Collector{}
		col.Collect() // prime rate counters
		t := time.NewTicker(a.interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				send(protocol.TypeMetrics, "", col.Collect())
			}
		}
	}()

	go func() { // service states change outside the panel too
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				send(protocol.TypeApps, "", DetectApps(ctx))
			}
		}
	}()

	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			return err
		}
		var env protocol.Envelope
		if json.Unmarshal(data, &env) != nil {
			continue
		}
		a.handle(ctx, env, send)
	}
}

func (a *Agent) handle(ctx context.Context, env protocol.Envelope, send func(string, string, any)) {
	switch env.Type {
	case protocol.TypeJob:
		var job protocol.Job
		if json.Unmarshal(env.Data, &job) == nil {
			go a.runJob(ctx, env.ID, job, send)
		}
	case protocol.TypeRequest:
		var req protocol.Request
		if json.Unmarshal(env.Data, &req) == nil {
			go func() { send(protocol.TypeResponse, env.ID, a.rpc.Answer(ctx, req)) }()
		}
	case protocol.TypeTermOpen:
		var o protocol.TermOpen
		if json.Unmarshal(env.Data, &o) != nil {
			return
		}
		if a.dryRun && fsSandbox != "" {
			// Development: folders live in the files sandbox and the agent cannot switch users.
			if o.Dir != "" {
				o.Dir = filepath.Join(fsSandbox, o.Dir)
			}
			if o.RunAs != "" {
				send(protocol.TypeTermOut, "", protocol.TermData{Session: o.Session, Data: []byte("\x1b[33m[dry-run: on a server this shell runs as " + o.RunAs + "]\x1b[0m\r\n")})
				o.RunAs = ""
			}
		}
		err := a.terms.Open(o,
			func(b []byte) { send(protocol.TypeTermOut, "", protocol.TermData{Session: o.Session, Data: b}) },
			func() { send(protocol.TypeTermExit, "", protocol.TermData{Session: o.Session}) })
		if err != nil {
			send(protocol.TypeTermOut, "", protocol.TermData{Session: o.Session, Data: []byte("\r\nkite-agent: " + err.Error() + "\r\n")})
			send(protocol.TypeTermExit, "", protocol.TermData{Session: o.Session})
		}
	case protocol.TypeTermInput, protocol.TypeTermSize, protocol.TypeTermClose:
		var d protocol.TermData
		if json.Unmarshal(env.Data, &d) != nil {
			return
		}
		switch env.Type {
		case protocol.TypeTermInput:
			a.terms.Input(d.Session, d.Data)
		case protocol.TypeTermSize:
			a.terms.Resize(d.Session, d.Cols, d.Rows)
		default:
			a.terms.Close(d.Session)
		}
	}
}

func (a *Agent) runJob(ctx context.Context, id string, job protocol.Job, send func(string, string, any)) {
	log := func(line string) { send(protocol.TypeJobLog, id, protocol.JobLog{Line: line}) }
	if job.Action != spec.ActionCronRun { // a manual cron run must not block installs
		if !a.jobMu.TryLock() {
			log("waiting for the previous job to finish…")
			a.jobMu.Lock()
		}
		defer a.jobMu.Unlock()
	}
	jctx, cancel := context.WithTimeout(ctx, 45*time.Minute)
	defer cancel()
	data, err := NewExecutor(a.osInfo, a.dryRun, log).Do(jctx, job)
	res := protocol.JobResult{OK: err == nil, Data: data}
	if err != nil {
		res.Error = err.Error()
		log("ERROR: " + err.Error())
	}
	send(protocol.TypeJobResult, id, res)
	if a.dryRun && err == nil {
		dryRunApply(job)
	}
	if !strings.HasPrefix(job.Action, "app.") && job.Action != spec.ActionService && job.Action != spec.ActionRepair {
		return
	}
	send(protocol.TypeApps, "", DetectApps(ctx))
}

// DetectApps reports which catalog environments are installed on this host.
func DetectApps(ctx context.Context) []protocol.InstalledApp {
	pkgs := dpkgInstalledSet(ctx)
	dryRunMu.Lock()
	simulated := make(map[string]bool, len(dryRunState))
	for k, v := range dryRunState {
		simulated[k] = v
	}
	dryRunMu.Unlock()

	out := []protocol.InstalledApp{}
	for _, app := range catalog.Default.Apps {
		d := app.Detect
		if d.Dpkg != "" && !strings.Contains(d.Dpkg, "{version}") {
			// One package for all branches: match the branch against the installed package version.
			ver, ok := pkgs[d.Dpkg]
			if ok {
				out = append(out, protocol.InstalledApp{ID: app.ID, Version: branchOf(app.Versions, ver)})
				continue
			}
		}
		for _, v := range app.Versions {
			env := catalog.Env{Version: v}
			found := simulated[app.ID+"@"+v]
			switch {
			case found:
			case d.Dpkg != "" && strings.Contains(d.Dpkg, "{version}"):
				_, found = pkgs[env.Expand(d.Dpkg)]
			case d.Path != "":
				_, err := os.Stat(env.Expand(d.Path))
				found = err == nil
			case d.Glob != "":
				m, _ := filepath.Glob(env.Expand(d.Glob))
				found = len(m) > 0
			}
			if found {
				out = append(out, protocol.InstalledApp{ID: app.ID, Version: v})
			}
		}
	}
	addServiceStatus(ctx, out, simulated)
	return out
}

// addServiceStatus fills each app's systemd state with one `systemctl is-active` call.
func addServiceStatus(ctx context.Context, apps []protocol.InstalledApp, simulated map[string]bool) {
	var names []string
	var idx []int
	for i, a := range apps {
		if simulated[a.ID+"@"+a.Version] {
			apps[i].Status = "active"
			continue
		}
		if n, err := serviceName(a.ID, a.Version); err == nil {
			names = append(names, n)
			idx = append(idx, i)
		}
	}
	if len(names) == 0 {
		return
	}
	out, _ := exec.CommandContext(ctx, "systemctl", append([]string{"is-active"}, names...)...).Output()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	for j, i := range idx {
		if j < len(lines) {
			apps[i].Status = strings.TrimSpace(lines[j])
		}
	}
}

// branchOf maps a Debian package version (e.g. "1:11.4.5+maria~ubu2404") to a catalog branch.
func branchOf(branches []string, pkgVersion string) string {
	if _, after, ok := strings.Cut(pkgVersion, ":"); ok {
		pkgVersion = after
	}
	for _, b := range branches {
		if strings.HasPrefix(pkgVersion, b+".") {
			return b
		}
	}
	return branches[0]
}

// dpkgInstalledSet maps installed package names to their versions.
func dpkgInstalledSet(ctx context.Context) map[string]string {
	set := map[string]string{}
	out, err := exec.CommandContext(ctx, "dpkg-query", "-W", "-f=${Package} ${db:Status-Abbrev} ${Version}\n").Output()
	if err != nil {
		return set
	}
	for _, line := range strings.Split(string(out), "\n") {
		fs := strings.Fields(line)
		if len(fs) == 3 && strings.HasPrefix(fs[1], "ii") {
			set[fs[0]] = fs[2]
		}
	}
	return set
}

// dryRunState simulates installs so the full UI flow can be exercised without touching the host.
var (
	dryRunMu    sync.Mutex
	dryRunState = map[string]bool{}
)

func dryRunApply(job protocol.Job) {
	dryRunMu.Lock()
	defer dryRunMu.Unlock()
	key := job.App + "@" + job.Version
	switch job.Action {
	case catalog.ActionInstall:
		dryRunState[key] = true
	case catalog.ActionRemove:
		delete(dryRunState, key)
	}
}

var ErrNotEnrolled = errors.New("agent is not enrolled: run `kite-agent enroll` first")
