package agent

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"golang.org/x/sys/unix"
)

func TestRotatedLog(t *testing.T) {
	for name, want := range map[string]bool{
		"syslog.1": true, "auth.log.2.gz": true, "dpkg.log.old": true, "eipp.log.xz": true, "kern.log.10.zst": true,
		"syslog": false, "access.log": false, "mysql-bin.000001": false, "php8.3-fpm.log": false, "btmp": false,
	} {
		if got := rotatedLog.MatchString(name); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
}

func TestParseDockerSize(t *testing.T) {
	for in, want := range map[string]int64{"0B": 0, "512kB": 512e3, "1.5GB": 1.5e9, "12MB": 12e6, "junk": 0} {
		if got := parseDockerSize(in); got != want {
			t.Errorf("%s: got %d, want %d", in, got, want)
		}
	}
}

// A symlinked folder (or file) inside the cleaned tree must never be followed.
func TestSafeDeleteIgnoresSymlinks(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(outside, "victim.gz"), []byte("x"), 0o600))
	must(os.Symlink(outside, filepath.Join(root, "link")))
	must(os.Symlink(filepath.Join(outside, "victim.gz"), filepath.Join(root, "file.gz")))
	must(os.MkdirAll(filepath.Join(root, "sub", "skipme"), 0o755))
	must(os.WriteFile(filepath.Join(root, "sub", "old.1"), []byte("abc"), 0o600))
	must(os.WriteFile(filepath.Join(root, "sub", "skipme", "x.1"), []byte("abc"), 0o600))
	must(os.WriteFile(filepath.Join(root, "keep.log"), []byte("abc"), 0o600))

	match := func(name string, _ *unix.Stat_t) bool { return rotatedLog.MatchString(name) }
	var seen []string
	safeWalk(root, 6, match, func(p string, _ int64) { seen = append(seen, p) }, "skipme")
	if want := []string{root + "/sub/old.1"}; !slices.Equal(seen, want) {
		t.Fatalf("walk saw %v, want %v", seen, want)
	}
	safeDelete(root, 6, match, func(string) {}, "skipme")
	if _, err := os.Stat(filepath.Join(outside, "victim.gz")); err != nil {
		t.Fatal("followed a symlink: ", err)
	}
	if _, err := os.Stat(filepath.Join(root, "sub", "old.1")); !os.IsNotExist(err) {
		t.Fatal("rotated log was not removed")
	}
	for _, keep := range []string{"keep.log", "sub/skipme/x.1", "file.gz"} {
		if _, err := os.Lstat(filepath.Join(root, keep)); err != nil {
			t.Fatalf("%s removed: %v", keep, err)
		}
	}
}

func TestOldBackups(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "site", "example.com")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, ts := range []string{"20260101-000000", "20260102-000000", "20260103-000000"} {
		if err := os.WriteFile(filepath.Join(dir, "example.com_"+ts+".tar.gz"), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got := oldBackups(base, 2)
	if want := []string{filepath.Join(dir, "example.com_20260101-000000.tar.gz")}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}
