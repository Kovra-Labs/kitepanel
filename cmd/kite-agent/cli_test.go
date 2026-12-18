package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/kitepanel/kitepanel"
)

func TestInstallCLI(t *testing.T) {
	script := kitepanel.CLIScript()
	if !bytes.Contains(script, []byte(cliMarker)) {
		t.Fatal("embedded script lacks the marker")
	}
	dir := t.TempDir()
	if err := installCLI(dir, script); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "kitepanel")
	if b, _ := os.ReadFile(path); !bytes.Equal(b, script) {
		t.Fatal("script not written")
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o755 {
		t.Fatalf("mode %v", fi.Mode())
	}
	if l, _ := os.Readlink(filepath.Join(dir, "kp")); l != "kitepanel" {
		t.Fatalf("kp link %q", l)
	}
	// An older copy of ours is replaced.
	os.WriteFile(path, []byte("#!/bin/sh\n"+cliMarker+" old\n"), 0o755)
	if err := installCLI(dir, script); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, script) {
		t.Fatal("old copy not replaced")
	}

	// Files of someone else are kept.
	other := t.TempDir()
	os.WriteFile(filepath.Join(other, "kitepanel"), []byte("#!/bin/sh\necho mine\n"), 0o755)
	os.WriteFile(filepath.Join(other, "kp"), []byte("mine"), 0o755)
	if err := installCLI(other, script); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(other, "kitepanel")); string(b) != "#!/bin/sh\necho mine\n" {
		t.Fatal("foreign kitepanel overwritten")
	}
	if b, _ := os.ReadFile(filepath.Join(other, "kp")); string(b) != "mine" {
		t.Fatal("foreign kp overwritten")
	}
}
