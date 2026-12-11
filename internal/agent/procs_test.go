package agent

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/kitepanel/kitepanel/internal/protocol"
)

func TestReadStatHandlesSpacesInName(t *testing.T) {
	dir := t.TempDir()
	old := procRoot
	procRoot = dir
	defer func() { procRoot = old }()
	_ = os.MkdirAll(filepath.Join(dir, "42"), 0o755)
	stat := "42 (my (odd) proc) S 1 42 42 0 -1 4194560 100 0 0 0 250 50 0 0 20 0 3 0 500 1000 300 18446744073709551615"
	_ = os.WriteFile(filepath.Join(dir, "42", "stat"), []byte(stat), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "42", "cmdline"), []byte("mysql\x00-uroot\x00-psecret\x00--password=hunter2\x00"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "stat"), []byte("cpu 1 2 3\nbtime 1700000000\n"), 0o644)
	p, ok := readStat(42)
	if !ok || p.info.Name != "my (odd) proc" || p.info.PPID != 1 || p.ticks != 300 || p.info.Threads != 3 {
		t.Fatalf("parsed %+v ticks=%d", p.info, p.ticks)
	}
	if p.info.Start != 1700000000+5 {
		t.Fatalf("start %d", p.info.Start)
	}
	if cmd := procCmdline(42); cmd != "mysql -uroot -p*** --password=***" {
		t.Fatalf("cmdline not masked: %q", cmd)
	}
}

func TestProcessKillRefusesProtected(t *testing.T) {
	r := &RPC{DryRun: true}
	for _, pid := range []int{1, 2, os.Getpid()} {
		raw := []byte(`{"pid":` + strconv.Itoa(pid) + `}`)
		if _, err := r.processKill(context.Background(), protocol.Request{Params: raw}); err == nil {
			t.Errorf("pid %d not protected", pid)
		}
	}
	if _, err := r.processKill(context.Background(), protocol.Request{Params: []byte(`{"pid":1,"signal":"HUP"}`)}); err == nil {
		t.Error("unknown signal accepted")
	}
}

func TestListProcsFindsSelf(t *testing.T) {
	list, err := listProcs(context.Background(), "mem", 5000)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if p.PID == os.Getpid() {
			if p.MemRSS <= 0 || p.User == "" {
				t.Fatalf("self: %+v", p)
			}
			return
		}
	}
	t.Fatal("own process not listed")
}
