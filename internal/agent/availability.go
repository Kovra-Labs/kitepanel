package agent

import (
	"bufio"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/protocol"
)

// aptCandidates returns which of names apt can install from the configured repositories.
var aptCandidates = func(ctx context.Context, names []string) (map[string]bool, error) {
	c := exec.CommandContext(ctx, "apt-cache", append([]string{"policy"}, names...)...)
	c.Env = append(os.Environ(), "LC_ALL=C")
	out, err := c.Output()
	if err != nil {
		return nil, err
	}
	return parsePolicy(string(out)), nil
}

// parsePolicy reads `apt-cache policy` output; unknown packages print nothing.
func parsePolicy(out string) map[string]bool {
	ok := map[string]bool{}
	cur := ""
	for _, l := range strings.Split(out, "\n") {
		if l != "" && l[0] != ' ' && l[0] != '\t' && strings.HasSuffix(l, ":") {
			cur, _, _ = strings.Cut(strings.TrimSuffix(l, ":"), ":") // drop a ":arch" qualifier
			continue
		}
		if v, found := strings.CutPrefix(strings.TrimSpace(l), "Candidate:"); found && cur != "" {
			if v = strings.TrimSpace(v); v != "" && v != "(none)" {
				ok[cur] = true
			}
		}
	}
	return ok
}

// checkInstallable stops an install before apt-get when no repository offers its packages,
// with a clear message instead of one "Unable to locate package" per name.
func (e *Executor) checkInstallable(ctx context.Context, app *catalog.App, env catalog.Env, pkgs []string) error {
	if e.DryRun {
		return nil
	}
	have, err := aptCandidates(ctx, pkgs)
	if err != nil {
		return nil // apt-get reports the real problem
	}
	var missing []string
	for _, p := range pkgs {
		if !have[p] {
			missing = append(missing, p)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	e.Log("not available from any configured repository: " + strings.Join(missing, " "))
	if main := env.Expand(app.Detect.Dpkg); main != "" && slices.Contains(missing, main) {
		return fmt.Errorf("%s %s is not available for %s %s yet: no repository offers %s", app.Name, env.Version, env.Distro, env.Codename, main)
	}
	return fmt.Errorf("not available for %s %s: %s; deselect them and try again", env.Distro, env.Codename, strings.Join(missing, ", "))
}

// AppAvailability lists the versions of an app that cannot be installed on this host.
type AppAvailability struct {
	Unavailable []string `json:"unavailable"`
}

const availTTL = 30 * time.Minute

// resetAvailability forgets cached answers: an install may have added a repository.
func resetAvailability() {
	availCache.Lock()
	clear(availCache.at)
	availCache.Unlock()
}

var availCache = struct {
	sync.Mutex
	at  map[string]time.Time
	out map[string][]string
}{at: map[string]time.Time{}, out: map[string][]string{}}

func (r *RPC) appAvailability(ctx context.Context, req protocol.Request) (any, error) {
	var p struct {
		App string `json:"app"`
	}
	if err := params(req, &p); err != nil {
		return nil, err
	}
	app := catalog.Default.App(p.App)
	if app == nil {
		return nil, userErr("unknown app")
	}
	if r.DryRun {
		return AppAvailability{Unavailable: []string{}}, nil
	}
	availCache.Lock()
	defer availCache.Unlock() // one check at a time; the rest wait for the cached answer
	if t, ok := availCache.at[app.ID]; ok && time.Since(t) < availTTL {
		return AppAvailability{Unavailable: availCache.out[app.ID]}, nil
	}
	out, complete := unavailableVersions(ctx, app, ReadOSInfo(), DpkgArch())
	if complete {
		availCache.at[app.ID], availCache.out[app.ID] = time.Now(), out
	}
	return AppAvailability{Unavailable: out}, nil
}

// unavailableVersions checks each version's main package against the configured repositories
// and the package index of every repository its install would add. Only versions proven
// missing are returned; complete is false when an index could not be read.
func unavailableVersions(ctx context.Context, app *catalog.App, osInfo OSInfo, arch string) (out []string, complete bool) {
	out = []string{}
	if !strings.Contains(app.Detect.Dpkg, "{version}") || !osInfo.Supported() {
		return out, true // one package for every branch, or not an apt app: nothing to tell apart
	}
	names := make([]string, len(app.Versions))
	for i, v := range app.Versions {
		names[i] = catalog.Env{Version: v}.Expand(app.Detect.Dpkg)
	}
	have, err := aptCandidates(ctx, names)
	if err != nil {
		return out, false
	}
	fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	indexes := map[string]map[string]bool{} // index URL → packages offered (nil: unreadable)
	complete = true
	for i, v := range app.Versions {
		if have[names[i]] {
			continue
		}
		env := catalog.Env{Distro: osInfo.ID, Codename: osInfo.Codename, Arch: arch, Version: v}
		steps, _ := app.Plan(catalog.ActionInstall, env, nil)
		found, known := false, true
		for _, st := range steps {
			if st.Op != "apt_source" {
				continue
			}
			for _, u := range indexURLs(st.Line, arch) {
				idx, seen := indexes[u]
				if !seen {
					idx, _ = fetchIndex(fctx, u, names)
					indexes[u] = idx
				}
				if idx == nil {
					known = false
				} else if idx[names[i]] {
					found = true
				}
			}
		}
		switch {
		case found:
		case !known:
			complete = false // unsure: leave it installable
		default:
			out = append(out, v)
		}
	}
	return out, complete
}

// indexURLs returns the Packages.gz of each component of a one-line source that is not
// set up on the host yet (one that is is already covered by apt-cache).
func indexURLs(line, arch string) []string {
	uri, suite := aptLineRepo(line)
	if uri == "" || !strings.HasPrefix(uri, "https://") || aptRepoDefined(aptRoot, uri, suite, "") != "" {
		return nil
	}
	f := strings.Fields(line)
	i := slices.Index(f, suite)
	if i < 0 || strings.HasSuffix(suite, "/") {
		return nil
	}
	var out []string
	for _, comp := range f[i+1:] {
		out = append(out, uri+"/dists/"+suite+"/"+comp+"/binary-"+arch+"/Packages.gz")
	}
	return out
}

var indexClient = &http.Client{Timeout: 10 * time.Second}

// fetchIndex reads a repository's package list and returns which of want it offers.
// A missing index (HTTP 404) means the repository has nothing for this release.
func fetchIndex(ctx context.Context, url string, want []string) (map[string]bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "KitePanel-Agent")
	res, err := indexClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return map[string]bool{}, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", res.StatusCode)
	}
	gz, err := gzip.NewReader(io.LimitReader(res.Body, 32<<20))
	if err != nil {
		return nil, err
	}
	return scanIndex(io.LimitReader(gz, 256<<20), want)
}

func scanIndex(r io.Reader, want []string) (map[string]bool, error) {
	out := map[string]bool{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		if name, ok := strings.CutPrefix(sc.Text(), "Package: "); ok && slices.Contains(want, strings.TrimSpace(name)) {
			out[strings.TrimSpace(name)] = true
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
