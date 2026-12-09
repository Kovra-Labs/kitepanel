package agent

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/spec"
)

func TestCheckCompose(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "site")
	os.MkdirAll(base+"/data", 0o755)
	os.Symlink("/etc", base+"/etc-link")
	svc := func(body string) string {
		return `{"services":{"web":{"image":"nginx",` + body + `}}}`
	}
	ok := []string{
		svc(`"ports":[{"host_ip":"127.0.0.1","target":80,"published":"8080"}]`),
		svc(`"volumes":[{"type":"bind","source":"` + base + `/data","target":"/d"},{"type":"bind","source":"` + base + `/new/dir","target":"/n"},{"type":"volume","source":"db","target":"/v"}]`),
		svc(`"build":{"context":"` + base + `","dockerfile":"Dockerfile"},"env_file":[{"path":"` + base + `/.env","required":true}]`),
		svc(`"security_opt":["no-new-privileges:true"],"network_mode":"bridge","privileged":false,"cap_add":[]`),
		`{"services":{"web":{"image":"nginx"}},"volumes":{"db":{"driver":"local"}},"secrets":{"s":{"file":"` + base + `/secret.txt"}}}`,
	}
	for i, c := range ok {
		if err := checkCompose([]byte(c), base); err != nil {
			t.Errorf("ok[%d] refused: %v", i, err)
		}
	}
	bad := map[string]string{
		"privileged":     svc(`"privileged":true`),
		"cap_add":        svc(`"cap_add":["SYS_ADMIN"]`),
		"devices":        svc(`"devices":[{"source":"/dev/sda","target":"/dev/sda"}]`),
		"network_mode":   svc(`"network_mode":"host"`),
		"pid":            svc(`"pid":"host"`),
		"container:":     svc(`"ipc":"container:other"`),
		"security_opt":   svc(`"security_opt":["apparmor=unconfined"]`),
		"outside":        svc(`"volumes":[{"type":"bind","source":"/","target":"/host"}]`),
		"docker.sock":    svc(`"volumes":[{"type":"bind","source":"/var/run/docker.sock","target":"/s"}]`),
		"symlink":        svc(`"volumes":[{"type":"bind","source":"` + base + `/etc-link","target":"/e"}]`),
		"dotdot":         svc(`"volumes":[{"type":"bind","source":"` + base + `/../","target":"/e"}]`),
		"public port":    svc(`"ports":[{"host_ip":"","target":80,"published":"80"}]`),
		"build context":  svc(`"build":{"context":"/etc"}`),
		"build host":     svc(`"build":{"context":"` + base + `","network":"host"}`),
		"build ssh":      svc(`"build":{"context":"` + base + `","ssh":["default"]}`),
		"env_file":       svc(`"env_file":[{"path":"/etc/shadow"}]`),
		"use_api_socket": svc(`"use_api_socket":true`),
		"hook":           svc(`"post_start":[{"command":"id","privileged":true}]`),
		"driver_opts":    `{"services":{"web":{"image":"nginx"}},"volumes":{"x":{"driver_opts":{"type":"none","o":"bind","device":"/etc"}}}}`,
		"host network":   `{"services":{"web":{"image":"nginx"}},"networks":{"h":{"name":"host","external":true}}}`,
		"secret env":     `{"services":{"web":{"image":"nginx"}},"secrets":{"s":{"environment":"AWS_SECRET"}}}`,
		"secret file":    `{"services":{"web":{"image":"nginx"}},"configs":{"c":{"file":"/etc/passwd"}}}`,
		"no services":    `{"services":{}}`,
	}
	for name, c := range bad {
		if err := checkCompose([]byte(c), base); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestSampleComposePasses(t *testing.T) {
	if !strings.Contains(sampleCompose(spec.Site{Domain: "a.com", AppPort: 8123})["compose.yaml"], `"127.0.0.1:8123:80"`) {
		t.Fatal("sample must publish on 127.0.0.1")
	}
}

// TestCheckComposeReal feeds real `docker compose config` output to the checks.
func TestCheckComposeReal(t *testing.T) {
	if exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("docker compose not installed")
	}
	resolve := func(dir, file string) []byte {
		os.WriteFile(dir+"/compose.yaml", []byte(file), 0o644)
		c := exec.Command("docker", "compose", "--project-directory", dir, "-p", "kp_test", "config", "--format", "json")
		c.Dir = dir
		out, err := c.Output()
		if err != nil {
			t.Fatalf("config: %v", err)
		}
		return out
	}
	base := t.TempDir()
	os.WriteFile(base+"/index.html", []byte("x"), 0o644)
	sample := sampleCompose(spec.Site{Domain: "a.com", AppPort: 8123})["compose.yaml"]
	if err := checkCompose(resolve(base, sample), base); err != nil {
		t.Fatalf("sample refused: %v", err)
	}
	for name, file := range map[string]string{
		"public port": "services:\n  web:\n    image: nginx\n    ports: [\"8080:80\"]\n",
		"bind /etc":   "services:\n  web:\n    image: nginx\n    volumes: [\"/etc:/host\"]\n",
		"parent dir":  "services:\n  web:\n    image: nginx\n    volumes: [\"../:/up\"]\n",
		"privileged":  "services:\n  web:\n    image: nginx\n    privileged: true\n",
		"host net":    "services:\n  web:\n    image: nginx\n    network_mode: host\n",
		"long syntax": "services:\n  web:\n    image: nginx\n    volumes:\n      - type: bind\n        source: /root\n        target: /r\n",
	} {
		if err := checkCompose(resolve(base, file), base); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestComposeSiteApply: a new compose website gets the sample project, is started, and
// Nginx proxies to its port.
func TestComposeSiteApply(t *testing.T) {
	s := spec.Site{ID: tid(7), User: "kp7", Domain: "c.example.com", Type: "compose", AppPort: 8123, Enabled: true, UploadMB: 64, DocRoot: ".", Flat: true, StarterPage: true}
	var log []string
	e := &Executor{DryRun: true, Log: func(s string) { log = append(log, s) }}
	if _, err := e.SiteApply(t.Context(), s, false); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(log, "\n")
	for _, want := range []string{
		"write " + spec.SiteBase(s.Domain) + "/compose.yaml",
		"(as kp7) docker compose config",
		"docker compose -p kp_c_example_com --project-directory " + spec.SiteBase(s.Domain) + " -f /etc/kitepanel/compose/c.example.com.json up -d --build --remove-orphans",
		"proxy_pass http://127.0.0.1:8123",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(all, "fpm/pool.d/kp-c.example.com.conf ---") {
		t.Error("compose websites need no PHP")
	}
}

// TestDockerAccess: the website user joins the docker group only when asked.
func TestDockerAccess(t *testing.T) {
	if _, err := user.LookupGroup("docker"); err != nil {
		t.Skip("no docker group on this machine")
	}
	for _, on := range []bool{true, false} {
		var log []string
		e := &Executor{DryRun: true, Log: func(s string) { log = append(log, s) }}
		e.applyDockerAccess(t.Context(), spec.Site{User: "kp-none", DockerAccess: on})
		got := strings.Contains(strings.Join(log, "\n"), "gpasswd -a kp-none docker")
		if got != on {
			t.Errorf("docker_access=%v: gpasswd -a logged=%v", on, got)
		}
	}
}
