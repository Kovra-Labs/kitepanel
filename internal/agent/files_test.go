package agent

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// sandbox maps the scope roots into a temp dir for the test.
func sandbox(t *testing.T) (string, FSScope, FSScope) {
	dir := t.TempDir()
	old := fsSandbox
	fsSandbox = dir
	t.Cleanup(func() { fsSandbox = old })
	site := FSScope{Root: "/www/wwwroot/a.example.com", Owner: "kp1"}
	os.MkdirAll(dir+"/www/wwwroot/a.example.com/app", 0o755)
	os.WriteFile(dir+"/etc-secret", []byte("TOP SECRET"), 0o600)
	return dir, FSScope{Root: "/"}, site
}

func call(t *testing.T, fn func(context.Context, *os.Root, fsReq) (any, error), q fsReq) (any, error) {
	t.Helper()
	root, err := openScope(q.Scope)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	out, err := fn(context.Background(), root, q)
	return out, fsErr(err)
}

func TestFilesScopeEscapes(t *testing.T) {
	dir, _, site := sandbox(t)
	base := dir + "/www/wwwroot/a.example.com"
	// symlink and hard link planted by the site user
	os.Symlink(dir+"/etc-secret", base+"/app/link")
	os.Symlink("../../../../etc-secret", base+"/app/rel")
	if err := os.Link(dir+"/etc-secret", base+"/app/hard"); err != nil {
		t.Skip("hard links not supported here")
	}
	for _, p := range []string{"/../../etc-secret", "../../../etc-secret", "/app/link", "/app/rel"} {
		out, err := call(t, fsRead, fsReq{Scope: site, Path: p})
		if err == nil {
			if m, _ := out.(map[string]any); m != nil && strings.Contains(m["content"].(string), "SECRET") {
				t.Errorf("read %s escaped the website folder", p)
			}
		}
	}
	if _, err := call(t, fsRead, fsReq{Scope: site, Path: "/app/hard"}); err == nil || !strings.Contains(err.Error(), "hard-linked") {
		t.Errorf("hard link read allowed: %v", err)
	}
	c := "pwned"
	if _, err := call(t, fsWrite, fsReq{Scope: site, Path: "/app/hard", Content: &c}); err == nil {
		t.Error("hard link write allowed")
	}
	if b, _ := os.ReadFile(dir + "/etc-secret"); string(b) != "TOP SECRET" {
		t.Fatal("secret file modified")
	}
	if _, err := call(t, fsWrite, fsReq{Scope: site, Path: "/app/link", Content: &c}); err == nil {
		t.Error("write through escaping symlink allowed")
	}
	if b, _ := os.ReadFile(dir + "/etc-secret"); string(b) != "TOP SECRET" {
		t.Fatal("secret file modified via symlink")
	}
	if _, err := call(t, fsChmod, fsReq{Scope: site, Path: "/app", Mode: "4755"}); err == nil {
		t.Error("setuid allowed in website scope")
	}
	if _, err := call(t, fsChown, fsReq{Scope: site, Path: "/app", Owner: "root"}); err == nil {
		t.Error("chown allowed in website scope")
	}
	if _, err := call(t, fsDelete, fsReq{Scope: site, Paths: []string{"/"}}); err == nil {
		t.Error("deleting the website root allowed")
	}
	if (FSScope{Root: "/etc", Owner: "kp1"}).Validate() == nil || (FSScope{Root: "/www/wwwroot/../etc", Owner: "kp1"}).Validate() == nil ||
		(FSScope{Root: "/www/wwwroot/a.example.com", Owner: "root"}).Validate() == nil {
		t.Error("bad scope accepted")
	}
}

func TestFilesServerScope(t *testing.T) {
	dir, server, site := sandbox(t)
	for _, p := range []string{"/", "/etc", "/www", "/www/wwwroot", "/opt/kitepanel"} {
		if _, err := call(t, fsDelete, fsReq{Scope: server, Paths: []string{p}}); err == nil || !strings.Contains(err.Error(), "protected") {
			t.Errorf("delete %s: %v", p, err)
		}
	}
	c := "hello\n"
	if _, err := call(t, fsWrite, fsReq{Scope: server, Path: "/srv-note.txt", Content: &c, CreateNew: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := call(t, fsWrite, fsReq{Scope: server, Path: "/srv-note.txt", Content: &c, CreateNew: true}); err == nil {
		t.Error("create_new overwrote a file")
	}
	out, err := call(t, fsList, fsReq{Scope: server, Path: "/"})
	if err != nil || !strings.Contains(strings.Join(names(out), ","), "srv-note.txt") {
		t.Fatalf("list: %v %v", out, err)
	}
	// chunked upload
	data := bytes.Repeat([]byte("x"), 3000)
	for i, off := 0, 0; off < len(data); i, off = i+1, off+1024 {
		end := min(off+1024, len(data))
		if _, err := call(t, fsUpload, fsReq{Scope: server, Path: "/up.bin", Offset: int64(off), Data: base64.StdEncoding.EncodeToString(data[off:end]), Done: end == len(data)}); err != nil {
			t.Fatal(err)
		}
	}
	if b, _ := os.ReadFile(dir + "/up.bin"); len(b) != 3000 {
		t.Fatalf("upload size %d", len(b))
	}
	if _, err := os.Stat(dir + "/.up.bin.kp-upload"); err == nil {
		t.Error("temp upload left behind")
	}
	// "/../x" is cleaned to "/x": it must land inside the root, never next to it.
	if _, err := call(t, fsUpload, fsReq{Scope: server, Path: "/../x", Data: "", Done: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir + "/x"); err != nil {
		t.Error("cleaned upload path not inside root")
	}
	if _, err := os.Stat(filepath.Dir(dir) + "/x"); err == nil {
		t.Error("upload escaped the root")
	}
	if _, err := call(t, fsCopy, fsReq{Scope: server, Path: "/www", To: "/www/wwwroot/copy"}); err == nil {
		t.Error("copy into itself allowed")
	}
	// The root holds every destination: copying it used to recurse until the disk filled up.
	for _, from := range []string{"", "/", "/.."} {
		if _, err := call(t, fsCopy, fsReq{Scope: site, Path: from, To: "/app/copy"}); err == nil {
			t.Errorf("copy of the root %q into itself allowed", from)
		}
	}
	if _, err := os.Stat(dir + "/www/wwwroot/a.example.com/app/copy"); err == nil {
		t.Error("root copy created a folder")
	}
}

func names(out any) []string {
	var n []string
	if m, ok := out.(map[string]any); ok {
		for _, e := range m["entries"].([]FileInfo) {
			n = append(n, e.Name)
		}
	}
	return n
}

func TestArchiveSlip(t *testing.T) {
	dir, _, site := sandbox(t)
	base := dir + "/www/wwwroot/a.example.com"
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	for _, n := range []string{"../../../evil.txt", "/abs.txt", "ok/inner.txt"} {
		w, _ := zw.Create(n)
		w.Write([]byte("data"))
	}
	zw.Close()
	os.WriteFile(base+"/app/a.zip", zb.Bytes(), 0o644)
	var tb bytes.Buffer
	gz := gzip.NewWriter(&tb)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "../../tar-evil", Mode: 0o644, Size: 4, Typeflag: tar.TypeReg})
	tw.Write([]byte("evil"))
	tw.WriteHeader(&tar.Header{Name: "lnk", Linkname: "/etc-secret", Typeflag: tar.TypeSymlink})
	tw.WriteHeader(&tar.Header{Name: "fine.txt", Mode: 0o4755, Size: 2, Typeflag: tar.TypeReg})
	tw.Write([]byte("ok"))
	tw.Close()
	gz.Close()
	os.WriteFile(base+"/app/a.tar.gz", tb.Bytes(), 0o644)
	e := &Executor{Log: func(string) {}}
	if err := e.FilesExtract(context.Background(), FilesArchive{Scope: site, Dir: "/app", Name: "a.zip"}); err != nil {
		t.Fatal(err)
	}
	if err := e.FilesExtract(context.Background(), FilesArchive{Scope: site, Dir: "/app", Name: "a.tar.gz"}); err != nil {
		t.Fatal(err)
	}
	filepath.Walk(dir, func(p string, fi os.FileInfo, _ error) error {
		if strings.Contains(p, "evil") && !strings.HasPrefix(p, base+"/app/") {
			t.Errorf("archive entry escaped to %s", p)
		}
		return nil
	})
	if _, err := os.Lstat(base + "/app/lnk"); err == nil {
		t.Error("symlink from archive was created")
	}
	if fi, err := os.Stat(base + "/app/fine.txt"); err != nil || fi.Mode()&os.ModeSetuid != 0 {
		t.Errorf("setuid kept or file missing: %v", err)
	}
	if err := e.FilesCompress(context.Background(), FilesArchive{Scope: site, Dir: "/app", Paths: []string{"ok", "fine.txt"}, Name: "out.zip", Format: "zip"}); err != nil {
		t.Fatal(err)
	}
	if err := e.FilesCompress(context.Background(), FilesArchive{Scope: site, Dir: "/app", Paths: []string{"../../.."}, Name: "x.zip", Format: "zip"}); err == nil {
		t.Error("compress outside scope allowed")
	}
	_ = spec.WebRoot
}

// A hard link swapped in after the name check must still be refused by the handle check.
func TestFilesHandleChecks(t *testing.T) {
	dir, _, site := sandbox(t)
	base := dir + "/www/wwwroot/a.example.com/app"
	if err := os.Link(dir+"/etc-secret", base+"/swap"); err != nil {
		t.Skip("hard links not supported here")
	}
	root, _ := openScope(site)
	defer root.Close()
	if _, _, err := openChecked(root, site, "app/swap"); err == nil {
		t.Error("openChecked accepted a hard link")
	}
	if _, err := openWritable(root, site, "app/swap", 0o644, true); err == nil {
		t.Error("openWritable accepted a hard link")
	}
	if b, _ := os.ReadFile(dir + "/etc-secret"); string(b) != "TOP SECRET" {
		t.Fatal("secret truncated")
	}
	if _, err := call(t, fsChmod, fsReq{Scope: site, Path: "/app/swap", Mode: "0666"}); err == nil {
		t.Error("chmod through a hard link allowed")
	}
	if fi, _ := os.Stat(dir + "/etc-secret"); fi.Mode().Perm() != 0o600 {
		t.Fatal("secret mode changed")
	}
	if _, err := call(t, fsUpload, fsReq{Scope: site, Path: "/app/up", Data: "eA==", Done: false}); err != nil {
		t.Fatal(err)
	}
	os.Remove(base + "/.up.kp-upload")
	os.Link(dir+"/etc-secret", base+"/.up.kp-upload")
	if _, err := call(t, fsUpload, fsReq{Scope: site, Path: "/app/up", Data: "eA==", Offset: 0}); err == nil {
		t.Error("upload into a planted hard link allowed")
	}
	if b, _ := os.ReadFile(dir + "/etc-secret"); string(b) != "TOP SECRET" {
		t.Fatal("secret overwritten by upload")
	}
}

func TestFilesMove(t *testing.T) {
	dir, _, site := sandbox(t)
	base := dir + "/www/wwwroot/a.example.com"
	os.MkdirAll(base+"/src/sub", 0o755)
	os.MkdirAll(base+"/dest", 0o755)
	os.WriteFile(base+"/src/x.txt", []byte("x"), 0o644)
	if _, err := call(t, fsRename, fsReq{Scope: site, Path: "/src/x.txt", To: "/dest/x.txt"}); err != nil {
		t.Fatalf("move file: %v", err)
	}
	if _, err := os.Stat(base + "/dest/x.txt"); err != nil {
		t.Errorf("file not moved: %v", err)
	}
	if _, err := call(t, fsRename, fsReq{Scope: site, Path: "/src", To: "/src/sub/src"}); err == nil {
		t.Error("moving a folder into itself was allowed")
	}
	if _, err := call(t, fsRename, fsReq{Scope: site, Path: "/app", To: "/dest/app"}); err == nil {
		t.Error("moving a protected folder was allowed")
	}
	if _, err := call(t, fsRename, fsReq{Scope: site, Path: "/src", To: "/dest/src"}); err != nil {
		t.Errorf("move folder: %v", err)
	}
	call(t, fsRename, fsReq{Scope: site, Path: "/dest/src", To: "/../../outside"})
	if _, err := os.Stat(dir + "/www/outside"); err == nil {
		t.Error("move escaped the website folder")
	}
}
