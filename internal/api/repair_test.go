package api

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitepanel/kitepanel/internal/config"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

func TestRepairPanelChecks(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	_ = os.Chmod(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "secret.key"), make([]byte, 32), 0o644)
	_ = os.Chmod(filepath.Join(dir, "kitepanel.db"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "tls.crt"), []byte("x"), 0o644) // public: left alone
	s := &Server{cfg: &config.Config{DataDir: dir}, store: st, version: "0.6.0-dev"}
	ctx := context.Background()

	if it := s.repairDatabase(ctx); it.Status != spec.RepairOK {
		t.Fatalf("database: %+v", it)
	}
	items := s.repairDataDir()
	if len(items) != 1 || items[0].Status != spec.RepairFixed || len(items[0].Log) < 3 || items[0].Log[0] != "data folder → 700" {
		t.Fatalf("data dir: %+v", items)
	}
	for f, want := range map[string]os.FileMode{"": 0o700, "secret.key": 0o600, "kitepanel.db": 0o600, "tls.crt": 0o644} {
		fi, _ := os.Stat(filepath.Join(dir, f))
		if fi.Mode().Perm() != want {
			t.Errorf("%s: %o", f, fi.Mode().Perm())
		}
	}
	if again := s.repairDataDir(); again[0].Status != spec.RepairOK {
		t.Fatalf("second run: %+v", again)
	}
	if it, replaced := s.repairBinary(ctx); it.Status != spec.RepairSkip || replaced {
		t.Fatalf("dev binary: %+v", it)
	}

	// Reports survive a restart but never come back as running.
	s.repairSave(ctx, &repairState{StartedAt: 1, JobID: "j", Running: true, Panel: items})
	s2 := &Server{cfg: s.cfg, store: st}
	if got := s2.repairGet(ctx); got == nil || got.Running || got.JobID != "j" {
		t.Fatalf("restored report %+v", got)
	}
}
