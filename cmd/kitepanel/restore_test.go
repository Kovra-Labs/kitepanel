package main

import (
	"archive/tar"
	"compress/gzip"
	"os"
	"path/filepath"
	"testing"
)

func writeTar(t *testing.T, path string, entries map[string]string, order []string) {
	f, _ := os.Create(path)
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, n := range order {
		tw.WriteHeader(&tar.Header{Name: n, Mode: 0o600, Size: int64(len(entries[n])), Typeflag: tar.TypeReg})
		tw.Write([]byte(entries[n]))
	}
	tw.Close()
	gz.Close()
	f.Close()
}

func TestExtractPanelBackup(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.tar.gz")
	writeTar(t, good, map[string]string{"kitepanel.db": "x", "secret.key": "k"}, []string{"kitepanel.db", "secret.key"})
	out := t.TempDir()
	if err := extractPanelBackup(good, out); err != nil {
		t.Fatal(err)
	}
	bad := map[string][]string{
		"traversal": {"kitepanel.db", "secret.key", "../evil"},
		"missing":   {"kitepanel.db"},
		"duplicate": {"kitepanel.db", "kitepanel.db", "secret.key"},
	}
	for name, order := range bad {
		p := filepath.Join(dir, name+".tar.gz")
		writeTar(t, p, map[string]string{"kitepanel.db": "x", "secret.key": "k", "../evil": "e"}, order)
		if err := extractPanelBackup(p, t.TempDir()); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dir), "evil")); err == nil {
		t.Error("wrote outside the folder")
	}
}

func TestExtractPanelFromFullBackup(t *testing.T) {
	dir := t.TempDir()
	inner := filepath.Join(dir, "panel_20261208-101010.tar.gz")
	writeTar(t, inner, map[string]string{"kitepanel.db": "x", "secret.key": "k"}, []string{"kitepanel.db", "secret.key"})
	data, _ := os.ReadFile(inner)
	full := filepath.Join(dir, "server_20261208-101010.tar")
	f, _ := os.Create(full)
	tw := tar.NewWriter(f)
	for _, e := range []struct{ n, b string }{{"./manifest.json", "{}"}, {"./panel/panel_20261208-101010.tar.gz", string(data)}} {
		tw.WriteHeader(&tar.Header{Name: e.n, Mode: 0o600, Size: int64(len(e.b)), Typeflag: tar.TypeReg})
		tw.Write([]byte(e.b))
	}
	tw.Close()
	f.Close()
	out := t.TempDir()
	if err := extractPanelBackup(full, out); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(out, "secret.key")); string(b) != "k" {
		t.Fatal("key not restored")
	}
	empty := filepath.Join(dir, "server_20261208-101011.tar")
	f, _ = os.Create(empty)
	tar.NewWriter(f).Close()
	f.Close()
	if err := extractPanelBackup(empty, t.TempDir()); err == nil {
		t.Fatal("full backup without panel data accepted")
	}
}
