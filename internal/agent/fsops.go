package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

func fsList(_ context.Context, root *os.Root, q fsReq) (any, error) {
	p, err := rel(q.Path)
	if err != nil {
		return nil, err
	}
	d, err := root.Open(p)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	ents, err := d.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	out := make([]FileInfo, 0, len(ents))
	for _, e := range ents {
		if len(out) >= 5000 {
			break
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		f := fileInfo(e.Name(), fi)
		if f.Type == "link" {
			f.Target, _ = root.Readlink(path.Join(p, e.Name()))
			if t, err := root.Stat(path.Join(p, e.Name())); err == nil && t.IsDir() {
				f.Type = "dir"
				f.Target = "→ " + f.Target
			}
		}
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Type == "dir") != (out[j].Type == "dir") {
			return out[i].Type == "dir"
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return map[string]any{"path": "/" + strings.TrimPrefix(p, "."), "entries": out, "truncated": len(ents) > len(out)}, nil
}

const maxEditBytes = 5 << 20

func fsRead(_ context.Context, root *os.Root, q fsReq) (any, error) {
	p, err := rel(q.Path)
	if err != nil {
		return nil, err
	}
	f, fi, err := openChecked(root, q.Scope, p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if !fi.Mode().IsRegular() {
		return nil, userErr("not a regular file")
	}
	if fi.Size() > maxEditBytes {
		return map[string]any{"too_large": true, "size": fi.Size()}, nil
	}
	b, err := io.ReadAll(io.LimitReader(f, maxEditBytes+1))
	if err != nil {
		return nil, err
	}
	if bytes.IndexByte(b[:min(len(b), 8192)], 0) >= 0 || !utf8.Valid(b) {
		return map[string]any{"binary": true, "size": fi.Size()}, nil
	}
	return map[string]any{"content": string(b), "size": fi.Size(), "mtime": fi.ModTime().Unix()}, nil
}

// fsChunk returns up to 1 MiB of a file for downloads.
func fsChunk(_ context.Context, root *os.Root, q fsReq) (any, error) {
	p, err := rel(q.Path)
	if err != nil {
		return nil, err
	}
	f, fi, err := openChecked(root, q.Scope, p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if !fi.Mode().IsRegular() {
		return nil, userErr("not a regular file")
	}
	buf := make([]byte, 1<<20)
	n, err := f.ReadAt(buf, q.Offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return map[string]any{"data": base64.StdEncoding.EncodeToString(buf[:n]), "size": fi.Size(), "eof": q.Offset+int64(n) >= fi.Size()}, nil
}

func fsWrite(_ context.Context, root *os.Root, q fsReq) (any, error) {
	p, err := rel(q.Path)
	if err != nil || p == "." || q.Content == nil {
		return nil, userErr("invalid path")
	}
	if len(*q.Content) > maxEditBytes {
		return nil, userErr("file is too large for the editor")
	}
	mode := os.FileMode(0o644)
	fresh := true
	if fi, err := root.Lstat(p); err == nil {
		if q.CreateNew {
			return nil, userErr("already exists")
		}
		if !fi.Mode().IsRegular() {
			return nil, userErr("not a regular file")
		}
		if err := checkFile(q.Scope, fi); err != nil {
			return nil, err
		}
		mode, fresh = fi.Mode().Perm(), false
	}
	if !validName(path.Base(p)) {
		return nil, userErr("invalid file name")
	}
	f, err := openWritable(root, q.Scope, p, mode, true)
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteString(*q.Content); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if fresh {
		adopt(root, q.Scope, p)
	}
	return map[string]any{"ok": true}, nil
}

// fsUpload appends a chunk to "<name>.kp-upload" and renames it into place when done.
func fsUpload(_ context.Context, root *os.Root, q fsReq) (any, error) {
	p, err := rel(q.Path)
	if err != nil || p == "." || !validName(path.Base(p)) {
		return nil, userErr("invalid file name")
	}
	tmp := path.Join(path.Dir(p), "."+path.Base(p)+".kp-upload")
	data, err := base64.StdEncoding.DecodeString(q.Data)
	if err != nil {
		return nil, userErr("invalid chunk")
	}
	f, err := openWritable(root, q.Scope, tmp, 0o644, q.Offset == 0)
	if err != nil {
		return nil, err
	}
	if fi, err := f.Stat(); err == nil && fi.Size() != q.Offset {
		f.Close()
		return nil, userErr("upload out of order")
	}
	if _, err := f.WriteAt(data, q.Offset); err != nil {
		f.Close()
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	if !q.Done {
		return map[string]any{"ok": true}, nil
	}
	if fi, err := root.Lstat(p); err == nil && (fi.IsDir() || checkFile(q.Scope, fi) != nil) {
		_ = root.Remove(tmp)
		return nil, userErr("cannot replace that path")
	}
	if err := root.Rename(tmp, p); err != nil {
		return nil, err
	}
	adopt(root, q.Scope, p)
	return map[string]any{"ok": true}, nil
}

func fsMkdir(_ context.Context, root *os.Root, q fsReq) (any, error) {
	p, err := rel(q.Path)
	if err != nil || p == "." || !validName(path.Base(p)) {
		return nil, userErr("invalid folder name")
	}
	if err := root.Mkdir(p, 0o755); err != nil {
		return nil, err
	}
	adopt(root, q.Scope, p)
	return map[string]any{"ok": true}, nil
}

func fsRename(_ context.Context, root *os.Root, q fsReq) (any, error) {
	from, err := rel(q.Path)
	if err != nil {
		return nil, err
	}
	to, err := rel(q.To)
	if err != nil || to == "." || !validName(path.Base(to)) {
		return nil, userErr("invalid name")
	}
	if protected(q.Scope, from) {
		return nil, userErr("this folder is protected")
	}
	if from == "." || strings.HasPrefix(to, from+"/") {
		return nil, userErr("a folder cannot be moved into itself")
	}
	if _, err := root.Lstat(to); err == nil {
		return nil, userErr("already exists")
	}
	return map[string]any{"ok": true}, root.Rename(from, to)
}

func fsDelete(_ context.Context, root *os.Root, q fsReq) (any, error) {
	if len(q.Paths) == 0 || len(q.Paths) > 1000 {
		return nil, userErr("choose 1-1000 items")
	}
	for _, raw := range q.Paths {
		p, err := rel(raw)
		if err != nil {
			return nil, err
		}
		if protected(q.Scope, p) {
			return nil, userErr("/" + p + " is protected")
		}
		if err := root.RemoveAll(p); err != nil {
			return nil, err
		}
	}
	return map[string]any{"ok": true}, nil
}

var modeRe = regexp.MustCompile(`^[0-7]{3,4}$`)

func fsChmod(_ context.Context, root *os.Root, q fsReq) (any, error) {
	p, err := rel(q.Path)
	if err != nil {
		return nil, err
	}
	if !modeRe.MatchString(q.Mode) {
		return nil, userErr("mode must be octal, e.g. 0644")
	}
	m, _ := strconv.ParseUint(q.Mode, 8, 32)
	if q.Scope.Site() && m&0o7000 != 0 {
		return nil, userErr("setuid, setgid and sticky bits are not allowed here")
	}
	mode := fs.FileMode(m & 0o777)
	if m&0o4000 != 0 {
		mode |= fs.ModeSetuid
	}
	if m&0o2000 != 0 {
		mode |= fs.ModeSetgid
	}
	if m&0o1000 != 0 {
		mode |= fs.ModeSticky
	}
	apply := func(x string) error {
		if !q.Scope.Site() {
			return root.Chmod(x, mode)
		}
		// Website scope: change the mode through the checked handle (fchmod).
		f, _, err := openChecked(root, q.Scope, x)
		if err != nil {
			return err
		}
		defer f.Close()
		return f.Chmod(mode)
	}
	if !q.Recursive {
		return map[string]any{"ok": true}, apply(p)
	}
	return map[string]any{"ok": true}, walk(root, p, func(x string, d fs.DirEntry) error {
		if d.Type()&fs.ModeSymlink != 0 {
			return nil
		}
		return apply(x)
	})
}

var userNamePat = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}\$?$`)

// fsChown is only available in the server scope (admins).
func fsChown(_ context.Context, root *os.Root, q fsReq) (any, error) {
	if q.Scope.Site() {
		return nil, userErr("changing owners is not allowed here")
	}
	p, err := rel(q.Path)
	if err != nil {
		return nil, err
	}
	if !userNamePat.MatchString(q.Owner) || (q.Group != "" && !userNamePat.MatchString(q.Group)) {
		return nil, userErr("invalid user or group")
	}
	u, err := user.Lookup(q.Owner)
	if err != nil {
		return nil, userErr("unknown user " + q.Owner)
	}
	uid, _ := strconv.Atoi(u.Uid)
	gid, _ := strconv.Atoi(u.Gid)
	if q.Group != "" {
		g, err := user.LookupGroup(q.Group)
		if err != nil {
			return nil, userErr("unknown group " + q.Group)
		}
		gid, _ = strconv.Atoi(g.Gid)
	}
	apply := func(x string) error { return root.Lchown(x, uid, gid) }
	if !q.Recursive {
		return map[string]any{"ok": true}, apply(p)
	}
	return map[string]any{"ok": true}, walk(root, p, func(x string, _ fs.DirEntry) error { return apply(x) })
}

// walk visits p and everything below it without following symlinks.
func walk(root *os.Root, p string, fn func(string, fs.DirEntry) error) error {
	return fs.WalkDir(root.FS(), p, func(x string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return fn(x, d)
	})
}

func fsCopy(_ context.Context, root *os.Root, q fsReq) (any, error) {
	from, err := rel(q.Path)
	if err != nil {
		return nil, err
	}
	to, err := rel(q.To)
	if err != nil || to == "." || !validName(path.Base(to)) {
		return nil, userErr("invalid name")
	}
	if _, err := root.Lstat(to); err == nil {
		return nil, userErr("already exists")
	}
	// "." is the root: every destination is inside it, and the walk would copy its own copy forever.
	if from == "." || to == from || strings.HasPrefix(to+"/", from+"/") {
		return nil, userErr("cannot copy a folder into itself")
	}
	var total int64
	err = walk(root, from, func(x string, d fs.DirEntry) error {
		dst := path.Join(to, strings.TrimPrefix(strings.TrimPrefix(x, from), "/"))
		fi, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			if err := root.Mkdir(dst, fi.Mode().Perm()); err != nil {
				return err
			}
		case fi.Mode().IsRegular():
			if err := checkFile(q.Scope, fi); err != nil {
				return err
			}
			if total += fi.Size(); total > 10<<30 {
				return userErr("copy is larger than 10 GB")
			}
			if err := copyFile(root, q.Scope, x, dst, fi.Mode().Perm()); err != nil {
				return err
			}
		default:
			return nil // symlinks and devices are skipped
		}
		adopt(root, q.Scope, dst)
		return nil
	})
	return map[string]any{"ok": true}, err
}

func copyFile(root *os.Root, s FSScope, from, to string, mode fs.FileMode) error {
	src, fi, err := openChecked(root, s, from)
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		src.Close()
		return nil
	}
	defer src.Close()
	dst, err := root.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(dst, src); err != nil {
		dst.Close()
		return err
	}
	return dst.Close()
}
