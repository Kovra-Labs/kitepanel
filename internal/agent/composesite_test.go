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
		svc(`"build":{"context":"https://github.com/a/b.git","cache_from":["a/b:cache","type=registry,ref=a/b"],"cache_to":["type=inline"],"additional_contexts":{"n":"docker-image://nginx"}}`),
		svc(`"deploy":{"replicas":1,"resources":{"limits":{"cpus":"0.5","memory":"64M"}}}`),
		svc(`"security_opt":["no-new-privileges:true"],"network_mode":"bridge","privileged":false,"cap_add":[]`),
		`{"services":{"web":{"image":"nginx"}},"volumes":{"db":{"driver":"local","name":"kp_test_db"}},"networks":{"default":{"name":"kp_test_default"}},"secrets":{"s":{"file":"` + base + `/secret.txt"}}}`,
	}
	for i, c := range ok {
		if err := checkCompose([]byte(c), base, "kp_test"); err != nil {
			t.Errorf("ok[%d] refused: %v", i, err)
		}
	}
	bad := map[string]string{
		"privileged":      svc(`"privileged":true`),
		"cap_add":         svc(`"cap_add":["SYS_ADMIN"]`),
		"devices":         svc(`"devices":[{"source":"/dev/sda","target":"/dev/sda"}]`),
		"gpu":             svc(`"deploy":{"resources":{"reservations":{"devices":[{"capabilities":["gpu"]}]}}}`),
		"network_mode":    svc(`"network_mode":"host"`),
		"pid":             svc(`"pid":"host"`),
		"container:":      svc(`"ipc":"container:other"`),
		"security_opt":    svc(`"security_opt":["apparmor=unconfined"]`),
		"outside":         svc(`"volumes":[{"type":"bind","source":"/","target":"/host"}]`),
		"docker.sock":     svc(`"volumes":[{"type":"bind","source":"/var/run/docker.sock","target":"/s"}]`),
		"symlink":         svc(`"volumes":[{"type":"bind","source":"` + base + `/etc-link","target":"/e"}]`),
		"dotdot":          svc(`"volumes":[{"type":"bind","source":"` + base + `/../","target":"/e"}]`),
		"public port":     svc(`"ports":[{"host_ip":"","target":80,"published":"80"}]`),
		"build context":   svc(`"build":{"context":"/etc"}`),
		"build host":      svc(`"build":{"context":"` + base + `","network":"host"}`),
		"build ssh":       svc(`"build":{"context":"` + base + `","ssh":["default"]}`),
		"env_file":        svc(`"env_file":[{"path":"/etc/shadow"}]`),
		"use_api_socket":  svc(`"use_api_socket":true`),
		"hook":            svc(`"post_start":[{"command":"id","privileged":true}]`),
		"driver_opts":     `{"services":{"web":{"image":"nginx"}},"volumes":{"x":{"driver_opts":{"type":"none","o":"bind","device":"/etc"}}}}`,
		"host network":    `{"services":{"web":{"image":"nginx"}},"networks":{"h":{"name":"host","external":true}}}`,
		"secret env":      `{"services":{"web":{"image":"nginx"}},"secrets":{"s":{"environment":"AWS_SECRET"}}}`,
		"secret file":     `{"services":{"web":{"image":"nginx"}},"configs":{"c":{"file":"/etc/passwd"}}}`,
		"no services":     `{"services":{}}`,
		"foreign volume":  `{"services":{"web":{"image":"nginx"}},"volumes":{"x":{"name":"kp_shop_com_db","external":true}}}`,
		"volume name":     `{"services":{"web":{"image":"nginx"}},"volumes":{"x":{"name":"kp_testing_db"}}}`,
		"foreign network": `{"services":{"web":{"image":"nginx"}},"networks":{"x":{"name":"kp_shop_com_default"}}}`,
		"network by mode": svc(`"network_mode":"kp_shop_com_default"`),
		"dockerfile":      svc(`"build":{"context":"` + base + `","dockerfile":"/etc/shadow"}`),
		"dockerfile up":   svc(`"build":{"context":"` + base + `","dockerfile":"../../x"}`),
		"cache to host":   svc(`"build":{"context":"` + base + `","cache_to":["type=local,dest=/etc/cron.d"]}`),
		"cache any case":  svc(`"build":{"context":"` + base + `","cache_to":["Type=local,dest=/etc/cron.d"]}`),
		"cache spaces":    svc(`"build":{"context":"` + base + `","cache_from":["src=/root, type =local"]}`),
		"cache twice":     svc(`"build":{"context":"` + base + `","cache_to":["type=registry,ref=a/b,TYPE=local,dest=/x"]}`),
		"context scheme":  svc(`"build":{"context":"` + base + `/x://../../../../../etc"}`),
		"extra context":   svc(`"build":{"context":"` + base + `","additional_contexts":{"a":"` + base + `/x://../../../../../etc"}}`),
		"oci layout":      svc(`"build":{"context":"` + base + `","additional_contexts":{"a":"oci-layout:///root/img"}}`),
		"short volumes":   svc(`"volumes":["/etc:/host"]`),
		"odd ports":       svc(`"ports":["80:80"]`),
		"odd mode":        svc(`"network_mode":["host"]`),
	}
	for name, c := range bad {
		if err := checkCompose([]byte(c), base, "kp_test"); err == nil {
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
	if err := checkCompose(resolve(base, sample), base, "kp_test"); err != nil {
		t.Fatalf("sample refused: %v", err)
	}
	for name, file := range map[string]string{
		"public port": "services:\n  web:\n    image: nginx\n    ports: [\"8080:80\"]\n",
		"bind /etc":   "services:\n  web:\n    image: nginx\n    volumes: [\"/etc:/host\"]\n",
		"parent dir":  "services:\n  web:\n    image: nginx\n    volumes: [\"../:/up\"]\n",
		"privileged":  "services:\n  web:\n    image: nginx\n    privileged: true\n",
		"host net":    "services:\n  web:\n    image: nginx\n    network_mode: host\n",
		"build path":  "services:\n  web:\n    build: ./x://../../../../../../../../etc\n",
		"extra path":  "services:\n  web:\n    build:\n      context: .\n      additional_contexts:\n        a: ./x://../../../../../../../../etc\n",
		"cache case":  "services:\n  web:\n    build:\n      context: .\n      cache_to: [\"Type=local,dest=/tmp/x\"]\n",
		"long syntax": "services:\n  web:\n    image: nginx\n    volumes:\n      - type: bind\n        source: /root\n        target: /r\n",
	} {
		if err := checkCompose(resolve(base, file), base, "kp_test"); err == nil {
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

// fakeDockerQueries answers docker queries: args pattern -> output.
func fakeDockerQueries(t *testing.T, answers map[string]string) {
	bin := t.TempDir()
	sh := "#!/bin/sh\ncase \"$*\" in\n"
	for pat, out := range answers {
		sh += pat + ") cat <<'EOF'\n" + out + "\nEOF\n;;\n"
	}
	os.WriteFile(bin+"/docker", []byte(sh+"*) exit 1;;\nesac\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
}

// shop.com must not reach the volumes of shop.com.br, whose names start the same.
func TestComposeVolumeOfOtherWebsite(t *testing.T) {
	fakeDockerQueries(t, map[string]string{
		"volume*--filter*project=kp_shop_com":  "kp_shop_com_db",
		"network*--filter*project=kp_shop_com": "kp_shop_com_default",
		"volume*\\}":                           "kp_shop_com_db\nkp_shop_com_br_db",
		"network*\\}":                          "bridge\nkp_shop_com_default\nkp_shop_com_br_default",
	})
	for _, tc := range []struct {
		cfg string
		ok  bool
	}{
		{`{"volumes":{"db":{"name":"kp_shop_com_db"},"new":{"name":"kp_shop_com_new"}},"networks":{"default":{"name":"kp_shop_com_default"}}}`, true},
		{`{"volumes":{"x":{"name":"kp_shop_com_br_db"}}}`, false},
		{`{"volumes":{"br_db":{"name":"kp_shop_com_br_db"}}}`, false}, // the default name of key "br_db"
		{`{"volumes":{"br_db":{}}}`, false},
		{`{"networks":{"x":{"name":"kp_shop_com_br_default"}}}`, false},
	} {
		if err := composeOwnsNames(t.Context(), []byte(tc.cfg), "kp_shop_com"); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.cfg, err)
		}
	}
	fakeDockerQueries(t, nil)
	if composeOwnsNames(t.Context(), []byte(`{"volumes":{"db":{}}}`), "kp_shop_com") == nil {
		t.Error("accepted although Docker did not answer")
	}
}

// Restart follows the mounts of the containers that exist, whatever the saved copy says.
func TestRestartChecksContainerMounts(t *testing.T) {
	base := t.TempDir()
	os.Mkdir(base+"/my data", 0o755)
	fakeDockerQueries(t, map[string]string{"ps*": "c1\nc2", "inspect*": `[]
[{"Type":"volume","Name":"v","Source":"/var/lib/docker/volumes/v/_data"},{"Type":"bind","Source":"` + base + `/my data"}]`})
	if err := checkContainerMounts(t.Context(), base, "kp_a"); err != nil {
		t.Fatal(err)
	}
	os.Remove(base + "/my data")
	os.Symlink("/etc", base+"/my data")
	if checkContainerMounts(t.Context(), base, "kp_a") == nil {
		t.Fatal("a folder swapped for a link to the host was accepted")
	}
}

// TestComposeRealDocker runs the ownership and mount checks against a Docker daemon.
func TestComposeRealDocker(t *testing.T) {
	if exec.Command("docker", "info").Run() != nil || exec.Command("docker", "compose", "version").Run() != nil {
		t.Skip("no access to a Docker daemon")
	}
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("docker", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("docker %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return string(out)
	}
	// An empty image, so nothing is downloaded; containers are created but never started.
	const image, mine, other = "kitepanel-test-empty", "kp_kptest_com", "kp_kptest_com_br"
	tarball := filepath.Join(t.TempDir(), "empty.tar")
	os.WriteFile(tarball, make([]byte, 10240), 0o644)
	docker("import", tarball, image)
	base := t.TempDir()
	os.Mkdir(base+"/my data", 0o755)
	up := func(project, file string) []byte {
		t.Helper()
		f := filepath.Join(base, project+".yaml")
		os.WriteFile(f, []byte(file), 0o644)
		docker("compose", "-p", project, "-f", f, "create")
		out, err := exec.Command("docker", "compose", "-p", project, "-f", f, "config", "--format", "json").Output()
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Cleanup(func() {
		for _, p := range []string{mine, other} {
			_ = exec.Command("docker", "compose", "-p", p, "down", "-v").Run()
		}
		_ = exec.Command("docker", "volume", "rm", mine+"_db", other+"_db").Run()
		_ = exec.Command("docker", "rmi", image).Run()
	})
	svc := "services:\n  web:\n    image: " + image + "\n    command: x\n    volumes: [\"db:/db\", \"" + base + "/my data:/d\"]\nvolumes:\n  db: {}\n"
	up(other, svc)
	cfg := up(mine, svc)
	if err := composeOwnsNames(t.Context(), cfg, mine); err != nil {
		t.Errorf("own names refused: %v", err)
	}
	for _, c := range []string{`{"volumes":{"br_db":{}}}`, `{"networks":{"x":{"name":"` + other + `_default"}}}`} {
		if composeOwnsNames(t.Context(), []byte(c), mine) == nil {
			t.Errorf("accepted %s", c)
		}
	}
	if err := checkContainerMounts(t.Context(), base, mine); err != nil {
		t.Errorf("own folder refused: %v", err)
	}
	os.Remove(base + "/my data")
	os.Symlink("/etc", base+"/my data")
	if checkContainerMounts(t.Context(), base, mine) == nil {
		t.Error("a folder swapped for a link to the host was accepted")
	}
}
