package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// "_" is a wildcard in the database name of a GRANT: shop_pro_ would also open shop_prod.
func TestMySQLGrantIsExact(t *testing.T) {
	want := "GRANT ALL PRIVILEGES ON `shop\\_pro\\_`.* TO 'u'@'localhost';"
	if got := mysqlGrant("shop_pro_", "u"); got != want {
		t.Fatalf("got %s", got)
	}
	for _, st := range dbStatements(spec.ActionDBCreate, spec.Database{Engine: "mysql", Name: "shop_pro_", User: "u", Password: "x"}) {
		if strings.HasPrefix(st, "GRANT") && st != want {
			t.Fatalf("create uses %s", st)
		}
		if strings.HasPrefix(st, "CREATE DATABASE") && !strings.Contains(st, "`shop_pro_`") {
			t.Fatalf("the database name itself must not be escaped: %s", st)
		}
	}
	bad := spec.DBGrants{Databases: []spec.DBGrant{{Name: "a`b", User: "u1"}}}
	if bad.Validate() == nil {
		t.Fatal("invalid name accepted")
	}
}

func TestSkipSandboxLine(t *testing.T) {
	for in, want := range map[string]string{
		"/*M!999999\\- enable the sandbox mode */ \nselect 1;\n": "select 1;\n",
		"-- MySQL dump\nselect 1;\n":                             "-- MySQL dump\nselect 1;\n",
		"":                                                       "",
	} {
		if got, _ := io.ReadAll(skipSandboxLine(strings.NewReader(in))); string(got) != want {
			t.Errorf("%q: got %q", in, got)
		}
	}
	if !slices.Contains(mysqlImport(t.Context(), "db", strings.NewReader("")).Args, "--binary-mode") {
		t.Error("dumps may run client commands")
	}
}

// Links a website user prepares must never lead root outside the website folder.
func TestWritesInSiteFolderIgnoreLinks(t *testing.T) {
	me, err := user.Current()
	if err != nil {
		t.Skip(err)
	}
	dir := t.TempDir()
	base, outside := filepath.Join(dir, "site"), filepath.Join(dir, "outside")
	os.MkdirAll(base, 0o755)
	os.MkdirAll(outside, 0o700)
	secret := filepath.Join(outside, "secret")
	os.WriteFile(secret, []byte("keep"), 0o600)
	os.Symlink(secret, base+"/index.html.tmp")
	os.Symlink(secret, base+"/index.html")
	os.Symlink(outside, base+"/app")

	e := &Executor{Log: func(string) {}}
	if err := e.writeOwned(base, "index.html", []byte("page"), 0o644, me.Username); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(base + "/index.html"); !fi.Mode().IsRegular() || fi.Mode().Perm() != 0o644 {
		t.Fatalf("index.html is %v", fi.Mode())
	}
	if err := e.writeOwned(base, "app/main.go", []byte("x"), 0o644, me.Username); err == nil {
		t.Error("wrote through a link that leaves the website")
	}
	if err := e.mkdirOwned(base+"/app", 0o755, me.Username); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(outside); fi.Mode().Perm() != 0o700 {
		t.Errorf("changed the mode of a link's target: %v", fi.Mode())
	}
	if b, _ := os.ReadFile(secret); string(b) != "keep" {
		t.Errorf("secret overwritten: %q", b)
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 1 {
		t.Errorf("files left outside: %v", ents)
	}
	if err := e.mkdirOwned(base+"/new", 0o750, me.Username); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(base + "/new"); !fi.IsDir() || fi.Mode().Perm() != 0o750 {
		t.Errorf("new folder: %v", fi.Mode())
	}
}

func TestCompressKeepsDotfileNames(t *testing.T) {
	dir, _, site := sandbox(t)
	base := dir + "/www/wwwroot/a.example.com"
	os.WriteFile(base+"/.env", []byte("A=1"), 0o644)
	os.MkdirAll(base+"/.git", 0o755)
	os.WriteFile(base+"/.git/HEAD", []byte("ref"), 0o644)
	e := &Executor{Log: func(string) {}}
	if err := e.FilesCompress(t.Context(), FilesArchive{Scope: site, Dir: "/", Name: "x.zip", Format: "zip", Paths: []string{".env", ".git"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(base + "/x.zip")
	zr, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if strings.Join(names, " ") != ".env .git/ .git/HEAD" {
		t.Fatalf("names: %v", names)
	}
}

// A FIFO named like an archive must not hold the agent's only job slot.
func TestExtractRefusesFIFO(t *testing.T) {
	dir, _, site := sandbox(t)
	if err := syscall.Mkfifo(dir+"/www/wwwroot/a.example.com/app/x.zip", 0o644); err != nil {
		t.Skip(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- (&Executor{Log: func(string) {}}).FilesExtract(context.Background(), FilesArchive{Scope: site, Dir: "/app", Name: "x.zip"})
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepted a FIFO")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("extract blocks on a FIFO")
	}
}

// A program that does not read its input must not stop the agent's connection loop.
func TestTerminalInputNeverBlocks(t *testing.T) {
	terms := NewTerminals()
	done := make(chan struct{})
	s := "test-session-noread-0123"
	if err := terms.Open(protocol.TermOpen{Session: s, Cols: 80, Rows: 24}, func([]byte) {}, func() { close(done) }); err != nil {
		t.Fatal(err)
	}
	terms.Input(s, []byte("stty -echo raw; exec sleep 60\n"))
	time.Sleep(500 * time.Millisecond)
	fed := make(chan struct{})
	go func() {
		for range 2 * termQueue {
			terms.Input(s, bytes.Repeat([]byte("x"), 8192))
		}
		close(fed)
	}()
	select {
	case <-fed:
	case <-time.After(5 * time.Second):
		t.Error("input blocks")
	}
	terms.CloseAll()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("shell did not exit")
	}
}
