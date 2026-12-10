package agent

import (
	"archive/zip"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestZipRoundTrip(t *testing.T) {
	src := t.TempDir()
	os.MkdirAll(src+"/public/css", 0o755)
	os.MkdirAll(src+"/tmp", 0o755)
	os.MkdirAll(src+"/.kp/tmp", 0o755)
	os.WriteFile(src+"/public/index.php", []byte("<?php echo 1;"), 0o640)
	os.WriteFile(src+"/public/css/a.css", []byte("body{}"), 0o644)
	os.WriteFile(src+"/tmp/session", []byte("secret"), 0o600)
	os.WriteFile(src+"/.kp/tmp/x", []byte("x"), 0o600)
	os.WriteFile(src+"/.kp/keep", []byte("k"), 0o600)
	os.Symlink("public/index.php", src+"/current")

	var buf bytes.Buffer
	if err := ZipDir(src, &buf, func(m string) { t.Log(m) }); err != nil {
		t.Fatal(err)
	}
	dst := t.TempDir()
	if err := Unzip(bytes.NewReader(buf.Bytes()), int64(buf.Len()), dst); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(dst + "/public/index.php"); string(b) != "<?php echo 1;" {
		t.Fatalf("index.php: %q", b)
	}
	if fi, _ := os.Stat(dst + "/public/index.php"); fi.Mode().Perm() != 0o640 {
		t.Fatalf("mode %v", fi.Mode().Perm())
	}
	if l, err := os.Readlink(dst + "/current"); err != nil || l != "public/index.php" {
		t.Fatalf("symlink: %q %v", l, err)
	}
	if _, err := os.Stat(dst + "/.kp/keep"); err != nil {
		t.Fatal(".kp/keep missing")
	}
	for _, skipped := range []string{"/tmp", "/.kp/tmp"} {
		if _, err := os.Stat(dst + skipped); err == nil {
			t.Errorf("%s must not be archived", skipped)
		}
	}
}

func zipOf(t *testing.T, entries ...func(*zip.Writer)) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, e := range entries {
		e(zw)
	}
	zw.Close()
	return buf.Bytes()
}

func file(name, body string) func(*zip.Writer) {
	return func(zw *zip.Writer) {
		w, _ := zw.Create(name)
		w.Write([]byte(body))
	}
}

func link(name, target string) func(*zip.Writer) {
	return func(zw *zip.Writer) {
		h := &zip.FileHeader{Name: name}
		h.SetMode(fs.ModeSymlink | 0o777)
		w, _ := zw.CreateHeader(h)
		w.Write([]byte(target))
	}
}

func TestUnzipRejectsEscapes(t *testing.T) {
	outside := t.TempDir()
	cases := map[string][]byte{
		"dotdot":    zipOf(t, file("../evil", "x")),
		"absolute":  zipOf(t, file("/tmp/evil", "x")),
		"backslash": zipOf(t, file(`..\evil`, "x")),
		// A link out of the folder, then a file written through it.
		"through link": zipOf(t, link("out", outside), file("out/evil", "x")),
	}
	for name, z := range cases {
		dst := t.TempDir()
		err := Unzip(bytes.NewReader(z), int64(len(z)), dst)
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
		if _, err := os.Stat(filepath.Join(outside, "evil")); err == nil {
			t.Fatalf("%s: wrote outside the folder", name)
		}
		if _, err := os.Stat(filepath.Join(filepath.Dir(dst), "evil")); err == nil {
			t.Fatalf("%s: wrote next to the folder", name)
		}
	}
	// A file replacing an existing link is written as a file, not through the link.
	dst := t.TempDir()
	os.Symlink(outside+"/target", dst+"/f")
	z := zipOf(t, file("f", "data"))
	if err := Unzip(bytes.NewReader(z), int64(len(z)), dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside + "/target"); err == nil {
		t.Fatal("wrote through an existing link")
	}
	if fi, _ := os.Lstat(dst + "/f"); !fi.Mode().IsRegular() {
		t.Fatal("f must be a regular file")
	}
}
