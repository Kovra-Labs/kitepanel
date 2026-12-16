package agent

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"strconv"
	"strings"
)

// --- archives (run as jobs: they can take a while) ---

const (
	maxArchiveBytes   = 20 << 30
	maxArchiveEntries = 200000
)

func (e *Executor) FilesCompress(ctx context.Context, a FilesArchive) error {
	root, err := openScope(a.Scope)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := rel(a.Dir)
	if err != nil {
		return err
	}
	if !validName(a.Name) || (a.Format != "zip" && a.Format != "tar.gz") || len(a.Paths) == 0 {
		return errors.New("invalid archive request")
	}
	dest := path.Join(dir, a.Name)
	if _, err := root.Lstat(dest); err == nil {
		return errors.New(a.Name + " already exists")
	}
	out, err := root.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fsErr(err)
	}
	var zw *zip.Writer
	var gz *gzip.Writer
	var tw *tar.Writer
	if a.Format == "zip" {
		zw = zip.NewWriter(out)
	} else {
		gz = gzip.NewWriter(out)
		tw = tar.NewWriter(gz)
	}
	var total int64
	count := 0
	for _, item := range a.Paths {
		if !validName(item) {
			out.Close()
			_ = root.Remove(dest)
			return errors.New("invalid item " + item)
		}
		err = walk(root, path.Join(dir, item), func(x string, d fs.DirEntry) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			fi, err := d.Info()
			if err != nil {
				return err
			}
			name := x
			if dir != "." { // trimming "." would eat the dot of .env
				name = strings.TrimPrefix(x, dir+"/")
			}
			if !fi.IsDir() && !fi.Mode().IsRegular() {
				return nil
			}
			if err := checkFile(a.Scope, fi); err != nil {
				return err
			}
			if count++; count > maxArchiveEntries {
				return errors.New("too many files")
			}
			if total += fi.Size(); total > maxArchiveBytes {
				return errors.New("archive would exceed 20 GB")
			}
			if fi.IsDir() {
				name += "/"
			}
			var w io.Writer
			if zw != nil {
				h, _ := zip.FileInfoHeader(fi)
				h.Name, h.Method = name, zip.Deflate
				if fi.IsDir() {
					h.Method = zip.Store
				}
				if w, err = zw.CreateHeader(h); err != nil {
					return err
				}
			} else {
				h, _ := tar.FileInfoHeader(fi, "")
				h.Name, h.Uname, h.Gname = name, "", ""
				if err := tw.WriteHeader(h); err != nil {
					return err
				}
				w = tw
			}
			if fi.IsDir() {
				return nil
			}
			f, now, err := openChecked(root, a.Scope, x)
			if err != nil {
				return err
			}
			defer f.Close()
			if !now.Mode().IsRegular() {
				return errors.New(name + " changed while it was being read: try again")
			}
			// A log may grow meanwhile: a tar entry holds exactly the size in its header.
			_, err = io.Copy(w, io.LimitReader(f, fi.Size()))
			return err
		})
		if err != nil {
			break
		}
	}
	if zw != nil {
		err = errors.Join(err, zw.Close())
	} else {
		err = errors.Join(err, tw.Close(), gz.Close())
	}
	err = errors.Join(err, out.Close())
	if err != nil {
		_ = root.Remove(dest)
		return fsErr(err)
	}
	adopt(root, a.Scope, dest)
	e.Log(fmt.Sprintf("created %s: %d items, %s", a.Name, count, humanBytes(total)))
	return nil
}

func (e *Executor) FilesExtract(ctx context.Context, a FilesArchive) error {
	root, err := openScope(a.Scope)
	if err != nil {
		return err
	}
	defer root.Close()
	dir, err := rel(a.Dir)
	if err != nil || !validName(a.Name) {
		return errors.New("invalid archive")
	}
	src := path.Join(dir, a.Name)
	f, fi, err := openChecked(root, a.Scope, src)
	if err != nil {
		return fsErr(err)
	}
	defer f.Close()
	if !fi.Mode().IsRegular() {
		return errors.New("not a regular file")
	}
	var total int64
	count := 0
	write := func(name string, mode fs.FileMode, isDir bool, r io.Reader) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if count++; count > maxArchiveEntries {
			return errors.New("archive has too many entries")
		}
		clean := path.Clean("/" + name)[1:]
		if clean == "" || strings.HasPrefix(name, "/") {
			return nil
		}
		dst := path.Join(dir, clean)
		if isDir {
			if err := mkdirAllRoot(root, dst, a.Scope); err != nil {
				return err
			}
			return nil
		}
		if err := mkdirAllRoot(root, path.Dir(dst), a.Scope); err != nil {
			return err
		}
		if _, err := root.Lstat(dst); err == nil {
			_ = root.Remove(dst) // overwrite files, never follow an existing link
		}
		f, err := root.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode.Perm()&0o755|0o600)
		if err != nil {
			return err
		}
		n, err := io.Copy(f, io.LimitReader(r, maxArchiveBytes-total+1))
		total += n
		cerr := f.Close()
		if total > maxArchiveBytes {
			return errors.New("archive expands beyond 20 GB")
		}
		if err != nil {
			return err
		}
		adopt(root, a.Scope, dst)
		return cerr
	}
	lower := strings.ToLower(a.Name)
	switch {
	case strings.HasSuffix(lower, ".zip"):
		zr, err := zip.NewReader(f, fi.Size())
		if err != nil {
			return errors.New("not a valid zip file")
		}
		for _, z := range zr.File {
			if z.Mode()&fs.ModeSymlink != 0 {
				continue // links in archives are skipped on purpose
			}
			rc, err := z.Open()
			if err != nil {
				return err
			}
			err = write(z.Name, z.Mode(), z.FileInfo().IsDir(), rc)
			rc.Close()
			if err != nil {
				return fsErr(err)
			}
		}
	case strings.HasSuffix(lower, ".tar.gz") || strings.HasSuffix(lower, ".tgz") || strings.HasSuffix(lower, ".tar"):
		var rd io.Reader = f
		if !strings.HasSuffix(lower, ".tar") {
			gz, err := gzip.NewReader(f)
			if err != nil {
				return errors.New("not a valid gzip file")
			}
			defer gz.Close()
			rd = gz
		}
		tr := tar.NewReader(rd)
		for {
			h, err := tr.Next()
			if errors.Is(err, io.EOF) {
				break
			}
			if err != nil {
				return errors.New("corrupt archive")
			}
			switch h.Typeflag {
			case tar.TypeDir:
				err = write(h.Name, 0o755, true, nil)
			case tar.TypeReg:
				err = write(h.Name, fs.FileMode(h.Mode), false, tr)
			default:
				continue // links, devices and fifos are skipped
			}
			if err != nil {
				return fsErr(err)
			}
		}
	default:
		return errors.New("supported archives: .zip, .tar, .tar.gz, .tgz")
	}
	e.Log(fmt.Sprintf("extracted %d entries, %s", count, humanBytes(total)))
	return nil
}

func mkdirAllRoot(root *os.Root, p string, s FSScope) error {
	if p == "." || p == "" {
		return nil
	}
	if fi, err := root.Stat(p); err == nil {
		if !fi.IsDir() {
			return userErr(p + " is not a folder")
		}
		return nil
	}
	if err := mkdirAllRoot(root, path.Dir(p), s); err != nil {
		return err
	}
	if err := root.Mkdir(p, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	adopt(root, s, p)
	return nil
}

func humanBytes(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f, i := float64(n), 0
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	return strconv.FormatFloat(f, 'f', 1, 64) + " " + units[i]
}
