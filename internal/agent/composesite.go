package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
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
			path := p.Base + "/" + name
			if fileExists(path) {
				continue
			}
			if err := e.writeFile(path, []byte(body), 0o644); err != nil {
				return err
			}
			if err := e.chown(path, s.User); err != nil {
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
		if err := checkCompose(cfg, base); err != nil {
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
func checkCompose(cfg []byte, base string) error {
	var c struct {
		Services map[string]map[string]json.RawMessage `json:"services"`
		Volumes  map[string]struct {
			Driver     string            `json:"driver"`
			DriverOpts map[string]string `json:"driver_opts"`
		} `json:"volumes"`
		Networks map[string]struct {
			Driver   string `json:"driver"`
			Name     string `json:"name"`
			External any    `json:"external"`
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
	for name, v := range c.Volumes {
		if v.Driver != "" && v.Driver != "local" || len(v.DriverOpts) > 0 {
			return refuse("volume %q: drivers and driver options are not allowed", name)
		}
	}
	for name, n := range c.Networks {
		if n.Driver == "host" || n.Driver == "macvlan" || n.Driver == "ipvlan" || n.Name == "host" {
			return refuse("network %q: host networking is not allowed", name)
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

type composeFileRef struct {
	File        string `json:"file"`
	Environment string `json:"environment"`
}

// forbidden service keys: each gives a container powers over the host.
var composeForbidden = []string{"privileged", "cap_add", "devices", "device_cgroup_rules", "cgroup_parent", "gpus", "runtime",
	"use_api_socket", "provider", "userns_mode", "credential_spec"}

func checkService(name string, svc map[string]json.RawMessage, inside func(what, p string) error) error {
	str := func(k string) string {
		var v string
		_ = json.Unmarshal(svc[k], &v)
		return v
	}
	for _, k := range composeForbidden {
		if raw, ok := svc[k]; ok && !emptyJSON(raw) {
			return refuse("service %q: %s is not allowed", name, k)
		}
	}
	for _, k := range []string{"network_mode", "pid", "ipc", "uts", "cgroup"} {
		v := str(k)
		if v == "host" || strings.HasPrefix(v, "container:") {
			return refuse("service %q: %s %q is not allowed", name, k, v)
		}
	}
	var secOpt []string
	_ = json.Unmarshal(svc["security_opt"], &secOpt)
	for _, o := range secOpt {
		if o != "no-new-privileges" && o != "no-new-privileges:true" {
			return refuse("service %q: security_opt %q is not allowed", name, o)
		}
	}
	var from []string
	_ = json.Unmarshal(svc["volumes_from"], &from)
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
		_ = json.Unmarshal(svc[k], &hooks)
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
	_ = json.Unmarshal(svc["volumes"], &vols)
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
	_ = json.Unmarshal(svc["ports"], &ports)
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
	if raw, ok := svc["build"]; ok {
		var b struct {
			Context            string            `json:"context"`
			AdditionalContexts map[string]string `json:"additional_contexts"`
			Network            string            `json:"network"`
			Privileged         bool              `json:"privileged"`
			Entitlements       []string          `json:"entitlements"`
			SSH                json.RawMessage   `json:"ssh"`
		}
		_ = json.Unmarshal(raw, &b)
		if b.Context != "" && !strings.Contains(b.Context, "://") {
			if err := inside("service "+name+": build context", b.Context); err != nil {
				return err
			}
		}
		for k, v := range b.AdditionalContexts {
			if !strings.Contains(v, "://") && !strings.HasPrefix(v, "service:") {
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
			_ = json.Unmarshal(it, &o)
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
