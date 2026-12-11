package agent

import (
	"os"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/spec"
)

func fakeRuntimes(t *testing.T) (root, bin string) {
	oldRoot, oldBin := runtimeRoot, phpBinRoot
	runtimeRoot, phpBinRoot = t.TempDir(), t.TempDir()
	t.Cleanup(func() { runtimeRoot, phpBinRoot = oldRoot, oldBin })
	return runtimeRoot, phpBinRoot
}

func TestRuntimePath(t *testing.T) {
	root, bin := fakeRuntimes(t)
	for _, f := range []string{"php8.1", "phpize8.1", "php8.3"} {
		os.WriteFile(bin+"/"+f, []byte("#!/bin/sh\n"), 0o755)
	}
	os.MkdirAll(root+"/node/22/bin", 0o755)
	os.MkdirAll(root+"/python/cpython-3.12.4-linux/bin", 0o755)

	p := runtimePath(map[string]string{"php": "8.1", "nodejs": "22", "python": "3.12", "go": "1.26"})
	want := root + "/php/8.1/bin:" + root + "/node/22/bin:" + root + "/python/cpython-3.12.4-linux/bin:" + systemPath
	if p != want {
		t.Fatalf("PATH\n got %s\nwant %s", p, want)
	}
	if l, err := os.Readlink(root + "/php/8.1/bin/php"); err != nil || l != bin+"/php8.1" {
		t.Fatalf("php link: %q %v", l, err)
	}
	if l, _ := os.Readlink(root + "/php/8.1/bin/phpize"); l != bin+"/phpize8.1" {
		t.Fatalf("phpize link: %q", l)
	}
	if _, err := os.Lstat(root + "/php/8.1/bin/php-config"); err == nil {
		t.Fatal("php-config8.1 does not exist: no link expected")
	}

	// Not installed, invalid or missing: the system's own commands.
	os.RemoveAll(root + "/node")
	os.RemoveAll(root + "/python")
	for _, rt := range []map[string]string{nil, {"php": "8.0"}, {"php": "../../etc"}, {"ruby": "3"}, {"go": "1.26"}} {
		if p := runtimePath(rt); p != systemPath {
			t.Errorf("%v: %s", rt, p)
		}
	}

	// A folder name that is not shell-safe is never put in PATH.
	os.RemoveAll(root + "/python")
	os.MkdirAll(root+"/python/cpython-3.12.4 x;id/bin", 0o755)
	if p := runtimePath(map[string]string{"python": "3.12"}); p != systemPath {
		t.Fatalf("unsafe folder used: %s", p)
	}

	// Switching versions repoints nothing else: each version has its own folder.
	if p := runtimePath(map[string]string{"php": "8.3"}); !strings.HasPrefix(p, root+"/php/8.3/bin:") {
		t.Fatalf("php 8.3: %s", p)
	}
}

func TestCronScriptRuntimes(t *testing.T) {
	old := cronPath
	cronPath = func(rt map[string]string) string { return "/rt/php/" + rt["php"] + ":" + systemPath }
	t.Cleanup(func() { cronPath = old })

	c := spec.Cron{ID: tid(2), SiteID: tid(7), SiteDomain: "a.com", SiteUser: "kp7", Schedule: "@daily", Command: "php artisan schedule:run", Enabled: true,
		Runtimes: spec.Runtimes{"php": "8.1"}}
	out := RenderCron([]spec.Cron{c})
	want := "@daily kp7 PATH=/rt/php/8.1:" + systemPath + "; export PATH; cd /www/wwwroot/a.com && ( php artisan schedule:run ) >> "
	if !strings.Contains(out, want) {
		t.Fatalf("cron line:\n%s", out)
	}
	if err := (&spec.Cron{ID: tid(1), Schedule: "@daily", Command: "x", Runtimes: spec.Runtimes{"php": "5.6"}}).Validate(); err == nil {
		t.Fatal("unknown PHP version accepted")
	}
}

// With no version chosen, a shell gets the newest installed Node.js, Python and Go.
func TestRuntimePathNewestInstalled(t *testing.T) {
	root, _ := fakeRuntimes(t)
	for _, d := range []string{"/node/22/bin", "/node/24/bin", "/go/1.25/bin", "/python/cpython-3.12.4-linux/bin"} {
		os.MkdirAll(root+d, 0o755)
	}
	want := root + "/node/24/bin:" + root + "/python/cpython-3.12.4-linux/bin:" + root + "/go/1.25/bin:" + systemPath
	if p := runtimePath(nil); p != want {
		t.Fatalf("PATH\n got %s\nwant %s", p, want)
	}
	// A chosen version still wins.
	if p := runtimePath(map[string]string{"nodejs": "22"}); !strings.HasPrefix(p, root+"/node/22/bin:") {
		t.Fatalf("chosen version: %s", p)
	}
}

// A Laravel site's deploy command needs npm from the App Store and the site's own PHP.
func TestDeployCommandFindsSiteRuntimes(t *testing.T) {
	root, bin := fakeRuntimes(t)
	os.WriteFile(bin+"/php8.3", []byte("#!/bin/sh\n"), 0o755)
	os.MkdirAll(root+"/node/24/bin", 0o755)
	s := spec.Site{Domain: "shop.example", User: "kpshop", Type: "php", PHPVersion: "8.3"}
	env := strings.Join(commandEnv(s, s.Runtimes(nil)), "\n")
	if !strings.Contains(env, "PATH="+root+"/php/8.3/bin:"+root+"/node/24/bin:") {
		t.Fatalf("PATH lacks the site's PHP or Node.js:\n%s", env)
	}
	if !strings.Contains(env, "HOME="+spec.SiteDataDir(s.Domain, false)+"\n") {
		t.Fatalf("HOME:\n%s", env)
	}
}
