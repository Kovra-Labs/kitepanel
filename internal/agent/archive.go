package agent

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// Zip archives are made and unpacked by `kite-agent archive-zip|archive-unzip`, run as the
// website's own user: it can only read and write what that user may, like tar does.

// zipSkip are the folders a website backup leaves out (as the tar backups do).
func zipSkip(rel string) bool {
	return rel == "tmp" || rel == spec.FlatDataDir+"/tmp" || strings.HasPrefix(rel, ".kp-restore-")
}

// ZipDir writes dir as a zip archive to w; files it cannot read are reported to warn.
func ZipDir(dir string, w io.Writer, warn func(string)) error {
	zw := zip.NewWriter(w)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(dir, p)
		if err != nil {
			warn(rel + ": " + err.Error())
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		if zipSkip(rel) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		info, err := d.Info()
		if err != nil {
			warn(rel + ": " + err.Error())
			return nil
		}
		h, err := zip.FileInfoHeader(info)
		if err != nil {
			return err
		}
		h.Name = rel
		switch {
		case d.IsDir():
			h.Name += "/"
			_, err = zw.CreateHeader(h)
			return err
		case info.Mode()&fs.ModeSymlink != 0:
			target, err := os.Readlink(p)
			if err != nil {
				warn(rel + ": " + err.Error())
				return nil
			}
			h.Method = zip.Store
			fw, err := zw.CreateHeader(h)
			if err != nil {
				return err
			}
			_, err = io.WriteString(fw, target)
			return err
		case !info.Mode().IsRegular():
			return nil // sockets, fifos: not website content
		}
		f, err := os.Open(p)
		if err != nil {
			warn(rel + ": " + err.Error())
			return nil
		}
		defer f.Close()
		h.Method = zip.Deflate
		fw, err := zw.CreateHeader(h)
		if err != nil {
			return err
		}
		_, err = io.Copy(fw, f)
		return err
	})
	if err != nil {
		return err
	}
	return zw.Close()
}

// Unzip extracts a zip archive into dest. Every write goes through os.Root, so names with
// "..", absolute paths or links pointing outside cannot place files outside dest.
func Unzip(r io.ReaderAt, size int64, dest string) error {
	zr, err := zip.NewReader(r, size)
	if err != nil {
		return errors.New("not a valid zip archive")
	}
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range zr.File {
		name, ok := zipName(f.Name)
		if !ok {
			return fmt.Errorf("unsafe path in the archive: %q", f.Name)
		}
		if name == "" {
			continue
		}
		mode := f.Mode()
		if dir := path.Dir(name); dir != "." {
			if err := root.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		switch {
		case mode.IsDir() || strings.HasSuffix(f.Name, "/"):
			if err := root.MkdirAll(name, 0o755); err != nil {
				return err
			}
		case mode&fs.ModeSymlink != 0:
			rc, err := f.Open()
			if err != nil {
				return err
			}
			target, err := io.ReadAll(io.LimitReader(rc, 4096))
			rc.Close()
			if err != nil {
				return err
			}
			_ = root.Remove(name)
			if err := root.Symlink(string(target), name); err != nil {
				return err
			}
		default:
			if err := unzipFile(root, f, name, mode.Perm()&0o777); err != nil {
				return err
			}
		}
	}
	return nil
}

func unzipFile(root *os.Root, f *zip.File, name string, perm fs.FileMode) error {
	if perm == 0 {
		perm = 0o644
	}
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	_ = root.Remove(name) // never write through an existing link
	out, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, perm)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, rc); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// zipName cleans an entry name; ok is false for names that try to leave the folder.
func zipName(n string) (string, bool) {
	n = strings.ReplaceAll(n, "\\", "/")
	if strings.HasPrefix(n, "/") || strings.Contains(n, "\x00") {
		return "", false
	}
	c := path.Clean(n)
	if c == "." {
		return "", true
	}
	if c == ".." || strings.HasPrefix(c, "../") {
		return "", false
	}
	return c, true
}
