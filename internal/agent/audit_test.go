package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// A website user's program or a container named nginx must not block work on every website.
func TestForeignNginxIgnoresOthers(t *testing.T) {
	const exe = "/www/server/nginx/sbin/nginx"
	ns := func(pid, id string) {
		os.MkdirAll(filepath.Join(procRoot, pid, "ns"), 0o755)
		os.Symlink(id, filepath.Join(procRoot, pid, "ns", "pid"))
	}
	fakeProc(t, "", exe)
	ns("self", "pid:[1]")
	ns("1", "pid:[1]")
	if foreignNginx() == "" {
		t.Fatal("a host nginx of our own user must be found")
	}
	fakeProc(t, "", exe)
	ns("self", "pid:[1]")
	ns("1", "pid:[2]")
	if what := foreignNginx(); what != "" {
		t.Fatalf("container: %s", what)
	}
	// A real process of another user: only checkable when there is one.
	if os.Geteuid() != 0 {
		old := procRoot
		procRoot = "/proc"
		defer func() { procRoot = old }()
		if hostProcess("1") {
			t.Fatal("init belongs to root, not to this user")
		}
	}
}

// The folder of a config file may belong to the app's user, who can plant links.
func TestReplaceFileIgnoresPlantedLink(t *testing.T) {
	dir := t.TempDir()
	victim, conf := filepath.Join(dir, "victim"), filepath.Join(dir, "redis.conf")
	os.WriteFile(victim, []byte("keep"), 0o600)
	os.WriteFile(conf, []byte("old"), 0o640)
	os.Symlink(victim, conf+".kp-tmp")
	if err := replaceFile(conf, []byte("new"), 0o640, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("wrote through the link: %q", b)
	}
	fi, err := os.Lstat(conf)
	if b, _ := os.ReadFile(conf); err != nil || string(b) != "new" || fi.Mode() != 0o640 {
		t.Fatalf("%q %v %v", b, fi, err)
	}
	link := filepath.Join(dir, "link.conf")
	os.Symlink(victim, link)
	if b, _, err := readRegular(link); err != errNotRegular {
		t.Fatalf("read through a link: %q %v", b, err)
	}
}

func TestNewestPythonPatch(t *testing.T) {
	root, _ := fakeRuntimes(t)
	for _, v := range []string{"3.12.9", "3.12.10", "3.12.2"} {
		os.MkdirAll(root+"/python/cpython-"+v+"-linux-x86_64-gnu/bin", 0o755)
	}
	if got := runtimeBinFor("python", "3.12"); !strings.Contains(got, "cpython-3.12.10-") {
		t.Fatalf("got %s", got)
	}
}

// A failed save keeps the old file: without it the agent has no identity.
func TestConfigSaveIsAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "agent.json")
	if err := (&Config{URL: "https://a", Secret: "one"}).Save(p); err != nil {
		t.Fatal(err)
	}
	before, _ := os.Stat(p)
	if err := (&Config{URL: "https://a", Secret: "two"}).Save(p); err != nil {
		t.Fatal(err)
	}
	after, _ := os.Stat(p)
	if os.SameFile(before, after) {
		t.Fatal("the file was rewritten in place")
	}
	c, err := LoadConfig(p)
	if err != nil || c.Secret != "two" || after.Mode().Perm() != 0o600 {
		t.Fatalf("%+v %v %v", c, err, after.Mode())
	}
	if left, _ := filepath.Glob(dir + "/.agent-*"); len(left) != 0 {
		t.Fatalf("left behind: %v", left)
	}
}

// An unban during a slow nginx check must not be undone by the older list being written last.
func TestBanListNewestWins(t *testing.T) {
	oldDir, oldState := wafDir, wafBanState
	defer func() { wafDir, wafBanState = oldDir, oldState }()
	wafDir, wafBanState = t.TempDir(), filepath.Join(t.TempDir(), "bans.json")
	bin := t.TempDir()
	started := filepath.Join(bin, "started")
	// Only the first check is slow.
	os.WriteFile(bin+"/nginx", []byte(fmt.Sprintf("#!/bin/sh\nif [ ! -e %s ]; then : > %s; sleep 0.5; fi\n", started, started)), 0o755)
	os.WriteFile(bin+"/systemctl", []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))

	w := &wafBanner{bans: map[string]WAFBan{"203.0.113.9": {IP: "203.0.113.9", Until: time.Now().Add(time.Hour).Unix()}}}
	var wg sync.WaitGroup
	wg.Add(1)
	go func() { defer wg.Done(); w.apply(t.Context()) }()
	for range 200 {
		if _, err := os.Stat(started); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	w.Lock()
	delete(w.bans, "203.0.113.9")
	w.Unlock()
	w.apply(t.Context())
	wg.Wait()
	conf, _ := os.ReadFile(wafDir + "/bans.conf")
	state, _ := os.ReadFile(wafBanState)
	if strings.Contains(string(conf)+string(state), "203.0.113.9") {
		t.Fatalf("the unbanned address came back: %s %s", conf, state)
	}
}

// A create cut off by a lost connection still removes what it left behind.
func TestCutOffDBCreateCleansUp(t *testing.T) {
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	os.WriteFile(bin+"/mysql", []byte(`#!/bin/sh
in="$* $(cat)"
case "$in" in
*"SELECT COUNT"*) echo 0 ;;
*"CREATE DATABASE"*) echo create >>`+log+`; exec sleep 30 ;;
*"DROP DATABASE"*) echo drop >>`+log+` ;;
esac
`), 0o755)
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() {
		for range 1000 {
			if b, _ := os.ReadFile(log); len(b) > 0 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		cancel()
	}()
	e := &Executor{Log: func(string) {}}
	if err := e.Database(ctx, spec.ActionDBCreate, spec.Database{Engine: "mysql", Name: "shop", User: "shop", Password: "Abcdefgh12345"}); err == nil {
		t.Fatal("reported success")
	}
	if b, _ := os.ReadFile(log); string(b) != "create\ndrop\n" {
		t.Fatalf("ran %q", b)
	}
}
