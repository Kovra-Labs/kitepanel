package agent

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// Compose websites run the Docker Compose project in the website folder. The website user
// edits the compose file, but Docker is root: the agent resolves the file as the website user
// (so it reads only what that user can read), refuses anything that reaches the host, and
// runs exactly the resolved, checked copy, never the file itself.

const composeConfDir = "/etc/kitepanel/compose"

func composeConfPath(domain string) string { return composeConfDir + "/" + domain + ".json" }

// composeFiles are the names Docker Compose looks for, in its own order.
var composeFiles = []string{"compose.yaml", "compose.yml", "docker-compose.yaml", "docker-compose.yml"}

func hasComposeFile(dir string) bool {
	for _, f := range composeFiles {
		if fileExists(dir + "/" + f) {
			return true
		}
	}
	return false
}

// sampleCompose serves a starter page with nginx on the website's port.
func sampleCompose(s spec.Site) map[string]string {
	return map[string]string{
		"compose.yaml": "# Sample project created by KitePanel: replace it with your own.\n" +
			"# Publish the port Nginx proxies to on 127.0.0.1 only.\n" +
			"services:\n  web:\n    image: nginx:alpine\n    restart: unless-stopped\n    ports:\n" +
			"      - \"127.0.0.1:" + strconv.Itoa(s.AppPort) + ":80\"\n" +
			"    volumes:\n      - ./index.html:/usr/share/nginx/html/index.html:ro\n",
		"index.html": PlaceholderPage(s.Domain),
	}
}

// applyCompose prepares a compose website on save: the sample when asked for, and the
// containers stopped while the website is disabled. Containers are started from the App tab.
func (e *Executor) applyCompose(ctx context.Context, s spec.Site, p SitePaths, sample bool) error {
	if err := e.mkdirOwned(composeConfDir, 0o700, "root"); err != nil {
		return err
	}
	if sample && !hasComposeFile(p.Base) {
		for name, body := range sampleCompose(s) {
			if fileExists(p.Base + "/" + name) {
				continue
			}
			if err := e.writeOwned(p.Base, name, []byte(body), 0o644, s.User); err != nil {
				return err
			}
		}
		if !e.DryRun && !dockerAvailable() {
			e.Log("Docker is not installed: install it from the App Store, then click Start in the App tab")
			return nil
		}
		return e.composeUp(ctx, s)
	}
	if !s.Enabled && (e.DryRun || dockerAvailable()) {
		_ = e.cmd(ctx, "docker", "compose", "-p", spec.ComposeProject(s.Domain), "stop")
	}
	return nil
}

// removeCompose stops and removes the containers (volumes are kept) and the checked copy.
func (e *Executor) removeCompose(ctx context.Context, domain string) {
	if !fileExists(composeConfPath(domain)) && !e.DryRun {
		return
	}
	if e.DryRun || dockerAvailable() {
		_ = e.cmd(ctx, "docker", "compose", "-p", spec.ComposeProject(domain), "down", "--remove-orphans")
	}
	_ = e.removeFile(composeConfPath(domain))
}

// ComposeControl starts (build + recreate), stops or restarts a compose website.
func (e *Executor) ComposeControl(ctx context.Context, s spec.Site, op string) error {
	if !e.DryRun && !dockerAvailable() {
		return errors.New("Docker is not installed: install it from the App Store")
	}
	proj := spec.ComposeProject(s.Domain)
	switch op {
	case "start":
		return e.composeUp(ctx, s)
	case "stop":
		return e.cmd(ctx, "docker", "compose", "-p", proj, "stop")
	case "restart":
		// Docker follows the bind mounts again: the website user may have swapped a checked
		// folder for a link to the host since the start.
		if !e.DryRun {
			cfg, err := os.ReadFile(composeConfPath(s.Domain))
			if err != nil {
				return errors.New("restart failed: start the project first")
			}
			if err := checkCompose(cfg, spec.SiteBase(s.Domain), proj); err != nil {
				return err
			}
			if err := composeOwnsNames(ctx, cfg, proj); err != nil {
				return err
			}
			// After a failed start the saved copy is newer than the containers: check those too.
			if err := checkContainerMounts(ctx, spec.SiteBase(s.Domain), proj); err != nil {
				return err
			}
		}
		if err := e.cmd(ctx, "docker", "compose", "-p", proj, "restart"); err != nil {
			return errors.New("restart failed: start the project first")
		}
		return nil
	}
	return errors.New("invalid operation")
}

// composeUp resolves and checks the project, then builds and (re)creates its containers.
func (e *Executor) composeUp(ctx context.Context, s spec.Site) error {
	base := spec.SiteBase(s.Domain)
	if !hasComposeFile(base) && !e.DryRun {
		return errors.New("no compose.yaml in the website folder: upload your project first")
	}
	cfg, err := e.composeResolve(ctx, s)
	if err != nil {
		return err
	}
	if !e.DryRun {
		if err := checkCompose(cfg, base, spec.ComposeProject(s.Domain)); err != nil {
			return err
		}
		if err := composeOwnsNames(ctx, cfg, spec.ComposeProject(s.Domain)); err != nil {
			return err
		}
	}
	if err := e.mkdirOwned(composeConfDir, 0o700, "root"); err != nil {
		return err
	}
	conf := composeConfPath(s.Domain)
	if err := e.writeFile(conf, cfg, 0o600); err != nil {
		return err
	}
	if err := e.cmd(ctx, "docker", "compose", "-p", spec.ComposeProject(s.Domain), "--project-directory", base, "-f", conf,
		"up", "-d", "--build", "--remove-orphans"); err != nil {
		return errors.New("docker compose up failed (see log)")
	}
	return nil
}

// composeResolve runs `docker compose config` as the website user, so includes, env files
// and variables are read with that user's rights. It needs no access to Docker itself.
func (e *Executor) composeResolve(ctx context.Context, s spec.Site) ([]byte, error) {
	base := spec.SiteBase(s.Domain)
	e.Log("$ (as " + s.User + ") docker compose config")
	if e.DryRun {
		return []byte("{}"), nil
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	c := exec.CommandContext(ctx, "runuser", "-u", s.User, "--", "docker", "compose", "--project-directory", base,
		"-p", spec.ComposeProject(s.Domain), "config", "--format", "json")
	c.Dir = base
	c.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "HOME=" + spec.SiteDataDir(s.Domain, s.Flat), "LANG=C.UTF-8"}
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if len(msg) > 800 {
			msg = msg[:800]
		}
		e.Log(msg)
		return nil, errors.New("the compose file is invalid (see log)")
	}
	return out.Bytes(), nil
}

// composeRefusal is a reason the project may not run.
type composeRefusal struct{ msg string }

func (r composeRefusal) Error() string { return r.msg }

func refuse(format string, a ...any) error { return composeRefusal{fmt.Sprintf(format, a...)} }

// checkCompose refuses settings that give containers access to the host. base is the
// website folder: every host path (bind mount, build context, env file) must be inside it.
// project is the Compose project name: volumes and networks of others are refused.
func checkCompose(cfg []byte, base, project string) error {
	var c struct {
		Services map[string]map[string]json.RawMessage `json:"services"`
		Volumes  map[string]struct {
			Name       string            `json:"name"`
			External   json.RawMessage   `json:"external"`
			Driver     string            `json:"driver"`
			DriverOpts map[string]string `json:"driver_opts"`
		} `json:"volumes"`
		Networks map[string]struct {
			Driver   string          `json:"driver"`
			Name     string          `json:"name"`
			External json.RawMessage `json:"external"`
		} `json:"networks"`
		Configs map[string]composeFileRef `json:"configs"`
		Secrets map[string]composeFileRef `json:"secrets"`
		Models  json.RawMessage           `json:"models"`
	}
	if err := json.Unmarshal(cfg, &c); err != nil {
		return errors.New("could not read the resolved compose file")
	}
	if len(c.Services) == 0 {
		return refuse("the compose file has no services")
	}
	root, err := filepath.EvalSymlinks(base)
	if err != nil {
		return err
	}
	inside := func(what, p string) error {
		if !pathInside(root, p) {
			return refuse("%s %q is outside the website folder", what, p)
		}
		return nil
	}
	if len(c.Models) > 0 && string(c.Models) != "null" {
		return refuse("models are not allowed")
	}
	// Another project's volume or network holds that project's data and databases.
	foreign := func(name string, external json.RawMessage) bool {
		return !emptyJSON(external) || name != "" && !strings.HasPrefix(name, project+"_")
	}
	for name, v := range c.Volumes {
		if foreign(v.Name, v.External) {
			return refuse("volume %q: external volumes and custom volume names are not allowed", name)
		}
		if v.Driver != "" && v.Driver != "local" || len(v.DriverOpts) > 0 {
			return refuse("volume %q: drivers and driver options are not allowed", name)
		}
	}
	for name, n := range c.Networks {
		if n.Driver == "host" || n.Driver == "macvlan" || n.Driver == "ipvlan" || n.Name == "host" {
			return refuse("network %q: host networking is not allowed", name)
		}
		if foreign(n.Name, n.External) {
			return refuse("network %q: external networks and custom network names are not allowed", name)
		}
	}
	for kind, m := range map[string]map[string]composeFileRef{"config": c.Configs, "secret": c.Secrets} {
		for name, f := range m {
			if f.Environment != "" {
				return refuse("%s %q: values from the environment are not allowed", kind, name)
			}
			if f.File != "" {
				if err := inside(kind+" "+name, f.File); err != nil {
					return err
				}
			}
		}
	}
	for name, svc := range c.Services {
		if err := checkService(name, svc, inside); err != nil {
			return err
		}
	}
	return nil
}

// composeOwnsNames refuses existing volumes and networks of another project. A name cannot tell:
// volume "br_db" of shop.com and volume "db" of shop.com.br are both kp_shop_com_br_db.
func composeOwnsNames(ctx context.Context, cfg []byte, project string) error {
	type named struct {
		Name string `json:"name"`
	}
	var c struct {
		Volumes  map[string]named `json:"volumes"`
		Networks map[string]named `json:"networks"`
	}
	if err := json.Unmarshal(cfg, &c); err != nil {
		return errors.New("could not read the resolved compose file")
	}
	for kind, m := range map[string]map[string]named{"volume": c.Volumes, "network": c.Networks} {
		if len(m) == 0 {
			continue
		}
		all, err := dockerLines(ctx, kind, "ls", "--format", "{{.Name}}")
		if err != nil {
			return err
		}
		own, err := dockerLines(ctx, kind, "ls", "--format", "{{.Name}}", "--filter", "label=com.docker.compose.project="+project)
		if err != nil {
			return err
		}
		for key, v := range m {
			name := v.Name
			if name == "" {
				name = project + "_" + key
			}
			if slices.Contains(all, name) && !slices.Contains(own, name) {
				return refuse("%s %q belongs to another project: choose another name", kind, key)
			}
		}
	}
	return nil
}

// checkContainerMounts checks the host folders of the project's existing containers.
func checkContainerMounts(ctx context.Context, base, project string) error {
	root, err := filepath.EvalSymlinks(base)
	if err != nil {
		return err
	}
	ids, err := dockerLines(ctx, "ps", "-aq", "--filter", "label=com.docker.compose.project="+project)
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return errors.New("restart failed: start the project first")
	}
	lines, err := dockerLines(ctx, append([]string{"inspect", "--format", "{{json .Mounts}}"}, ids...)...)
	if err != nil {
		return err
	}
	for _, l := range lines {
		var mounts []struct{ Type, Source string }
		if err := json.Unmarshal([]byte(l), &mounts); err != nil {
			return errors.New("could not read the containers' mounts")
		}
		for _, m := range mounts {
			if m.Type == "bind" && !pathInside(root, m.Source) {
				return refuse("bind mount %q is outside the website folder", m.Source)
			}
		}
	}
	return nil
}

// dockerLines runs a docker query and returns its output lines.
func dockerLines(ctx context.Context, args ...string) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "docker", args...).Output()
	if err != nil {
		return nil, fmt.Errorf("docker %s failed: is Docker running?", args[0])
	}
	return strings.FieldsFunc(string(out), func(r rune) bool { return r == '\n' || r == '\r' }), nil
}

// remoteContext matches build contexts fetched from the network. A scheme further on in the
// text is a path: /www/wwwroot/site/x://../../../root must not pass as remote.
var remoteContext = regexp.MustCompile(`^(?i)(https?|git|ssh|docker-image)://`)

// safeBuildCache allows only caches kept in an image or a registry. buildx ignores the case of
// keys and spaces around them.
func safeBuildCache(entry string) bool {
	if strings.ContainsAny(entry, "\r\n") {
		return false
	}
	fields, err := csv.NewReader(strings.NewReader(entry)).Read()
	if err != nil {
		return false
	}
	if len(fields) == 1 && !strings.Contains(fields[0], "=") {
		return true // an image name
	}
	typed := false
	for _, f := range fields {
		k, v, _ := strings.Cut(f, "=")
		if strings.EqualFold(strings.TrimSpace(k), "type") {
			if v != "registry" && v != "inline" {
				return false
			}
			typed = true
		}
	}
	return typed
}

type composeFileRef struct {
	File        string `json:"file"`
	Environment string `json:"environment"`
}

// forbidden service keys: each gives a container powers over the host.
var composeForbidden = []string{"privileged", "cap_add", "devices", "device_cgroup_rules", "cgroup_parent", "gpus", "runtime",
	"use_api_socket", "provider", "userns_mode", "credential_spec", "external_links"}

func checkService(name string, svc map[string]json.RawMessage, inside func(what, p string) error) error {
	// A value in a form these checks do not know is refused, never skipped.
	read := func(k string, v any) error {
		if raw := svc[k]; !emptyJSON(raw) && json.Unmarshal(raw, v) != nil {
			return refuse("service %q: %s has an unknown form", name, k)
		}
		return nil
	}
	for _, k := range composeForbidden {
		if raw, ok := svc[k]; ok && !emptyJSON(raw) {
			return refuse("service %q: %s is not allowed", name, k)
		}
	}
	var deploy struct {
		Resources struct {
			Reservations struct {
				Devices json.RawMessage `json:"devices"`
			} `json:"reservations"`
		} `json:"resources"`
	}
	if err := read("deploy", &deploy); err != nil {
		return err
	}
	if !emptyJSON(deploy.Resources.Reservations.Devices) { // the long form of "gpus"
		return refuse("service %q: reserving devices is not allowed", name)
	}
	for _, k := range []string{"network_mode", "pid", "ipc", "uts", "cgroup"} {
		var v string
		if err := read(k, &v); err != nil {
			return err
		}
		if v == "host" || strings.HasPrefix(v, "container:") {
			return refuse("service %q: %s %q is not allowed", name, k, v)
		}
		// Any other network mode is the name of a network, maybe another project's.
		if k == "network_mode" && v != "" && v != "none" && v != "bridge" && !strings.HasPrefix(v, "service:") {
			return refuse("service %q: %s %q is not allowed", name, k, v)
		}
	}
	var secOpt []string
	if err := read("security_opt", &secOpt); err != nil {
		return err
	}
	for _, o := range secOpt {
		if o != "no-new-privileges" && o != "no-new-privileges:true" {
			return refuse("service %q: security_opt %q is not allowed", name, o)
		}
	}
	var from []string
	if err := read("volumes_from", &from); err != nil {
		return err
	}
	for _, f := range from {
		if strings.HasPrefix(f, "container:") {
			return refuse("service %q: volumes_from another container is not allowed", name)
		}
	}
	var hooks []struct {
		Privileged bool `json:"privileged"`
	}
	for _, k := range []string{"post_start", "pre_stop"} {
		hooks = nil
		if err := read(k, &hooks); err != nil {
			return err
		}
		for _, h := range hooks {
			if h.Privileged {
				return refuse("service %q: privileged %s hooks are not allowed", name, k)
			}
		}
	}
	var vols []struct {
		Type   string `json:"type"`
		Source string `json:"source"`
	}
	if err := read("volumes", &vols); err != nil {
		return err
	}
	for _, v := range vols {
		switch v.Type {
		case "bind":
			if err := inside("service "+name+": bind mount", v.Source); err != nil {
				return err
			}
		case "volume", "tmpfs", "image", "":
		default:
			return refuse("service %q: %s mounts are not allowed", name, v.Type)
		}
	}
	var ports []struct {
		HostIP    string `json:"host_ip"`
		Published string `json:"published"`
		Target    int    `json:"target"`
	}
	if err := read("ports", &ports); err != nil {
		return err
	}
	for _, p := range ports {
		if p.HostIP != "127.0.0.1" {
			return refuse("service %q: publish port %d on 127.0.0.1 only (e.g. \"127.0.0.1:8080:%d\"): Nginx serves the website, and Docker's public ports bypass the firewall", name, p.Target, p.Target)
		}
	}
	if err := checkFileList(svc["env_file"], "service "+name+": env file", inside); err != nil {
		return err
	}
	if err := checkFileList(svc["label_file"], "service "+name+": label file", inside); err != nil {
		return err
	}
	if !emptyJSON(svc["build"]) {
		var b struct {
			Context            string            `json:"context"`
			Dockerfile         string            `json:"dockerfile"`
			CacheFrom          []string          `json:"cache_from"`
			CacheTo            []string          `json:"cache_to"`
			AdditionalContexts map[string]string `json:"additional_contexts"`
			Network            string            `json:"network"`
			Privileged         bool              `json:"privileged"`
			Entitlements       []string          `json:"entitlements"`
			SSH                json.RawMessage   `json:"ssh"`
		}
		if err := read("build", &b); err != nil {
			return err
		}
		if b.Context != "" && !remoteContext.MatchString(b.Context) {
			if err := inside("service "+name+": build context", b.Context); err != nil {
				return err
			}
			// Docker reads it as root and quotes lines it cannot parse in the log.
			if f := b.Dockerfile; f != "" {
				if !filepath.IsAbs(f) {
					f = filepath.Join(b.Context, f)
				}
				if err := inside("service "+name+": Dockerfile", f); err != nil {
					return err
				}
			}
		}
		for _, c := range append(b.CacheFrom, b.CacheTo...) {
			if !safeBuildCache(c) {
				return refuse("service %q: only registry and inline build caches are allowed", name)
			}
		}
		for k, v := range b.AdditionalContexts {
			if !remoteContext.MatchString(v) && !strings.HasPrefix(v, "service:") {
				if err := inside("service "+name+": build context "+k, v); err != nil {
					return err
				}
			}
		}
		if b.Network == "host" || b.Privileged || len(b.Entitlements) > 0 || !emptyJSON(b.SSH) {
			return refuse("service %q: build network host, privileged builds, entitlements and SSH forwarding are not allowed", name)
		}
	}
	return nil
}

// checkFileList checks env_file style lists: strings or {"path": ...} objects.
func checkFileList(raw json.RawMessage, what string, inside func(what, p string) error) error {
	if emptyJSON(raw) {
		return nil
	}
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil {
		items = []json.RawMessage{raw}
	}
	for _, it := range items {
		var p string
		if json.Unmarshal(it, &p) != nil {
			var o struct {
				Path string `json:"path"`
			}
			if json.Unmarshal(it, &o) != nil {
				return refuse("%s has an unknown form", what)
			}
			p = o.Path
		}
		if p != "" {
			if err := inside(what, p); err != nil {
				return err
			}
		}
	}
	return nil
}

func emptyJSON(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s == "" || s == "null" || s == "false" || s == "[]" || s == "{}" || s == `""` || s == "0"
}

// pathInside reports whether p, with symlinks resolved as far as it exists, is root or below it.
func pathInside(root, p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	p = filepath.Clean(p)
	rest := ""
	for {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			p = filepath.Join(r, rest)
			break
		}
		parent := filepath.Dir(p)
		if parent == p {
			return false
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
	return p == root || strings.HasPrefix(p, root+"/")
}

// composeStatus lists the project's containers.
func composeStatus(ctx context.Context, domain string) map[string]any {
	out, _ := exec.CommandContext(ctx, "docker", "compose", "-p", spec.ComposeProject(domain), "ps", "--all", "--format", "json").Output()
	type ctr struct {
		Name    string `json:"Name"`
		Service string `json:"Service"`
		State   string `json:"State"`
		Status  string `json:"Status"`
		Image   string `json:"Image"`
	}
	var list []ctr
	text := strings.TrimSpace(string(out))
	if strings.HasPrefix(text, "[") {
		_ = json.Unmarshal([]byte(text), &list)
	} else {
		for _, l := range strings.Split(text, "\n") {
			var c ctr
			if json.Unmarshal([]byte(l), &c) == nil && c.Name != "" {
				list = append(list, c)
			}
		}
	}
	running := 0
	for _, c := range list {
		if c.State == "running" {
			running++
		}
	}
	state := "inactive"
	if running > 0 {
		state = "active"
	}
	if list == nil {
		list = []ctr{}
	}
	return map[string]any{"state": state, "running": running, "containers": list}
}

// composeLogs returns the project's recent container output.
func composeLogs(ctx context.Context, domain string, lines int) string {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "docker", "compose", "-p", spec.ComposeProject(domain), "logs", "--no-color", "--tail", strconv.Itoa(lines)).CombinedOutput()
	if len(out) > 512*1024 {
		out = out[len(out)-512*1024:]
	}
	return string(out)
}
