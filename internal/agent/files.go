package agent

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"unicode/utf8"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// File manager. Every operation goes through os.Root, so ".." and symlinks can never
// leave the scope root. A website scope also refuses hard-linked files and hands new
// files to the website's Linux user.

type FSScope = spec.FSScope
type FilesArchive = spec.FilesArchive

// fsSandbox maps "/" to a test directory for the dry-run dev agent.
var fsSandbox = os.Getenv("KITE_AGENT_FS_SANDBOX")

func openScope(s FSScope) (*os.Root, error) {
	if err := s.Validate(); err != nil {
		return nil, userErr(err.Error())
	}
	dir := s.Root
	if fsSandbox != "" {
		dir = strings.TrimSuffix(fsSandbox, "/") + s.Root
		_ = os.MkdirAll(dir, 0o755)
	}
	r, err := os.OpenRoot(dir)
	if err != nil {
		return nil, userErr("folder not found")
	}
	return r, nil
}

// rel turns a scope path ("/app/x.js") into an os.Root-relative one ("app/x.js").
func rel(p string) (string, error) {
	if strings.ContainsRune(p, 0) || len(p) > 4096 {
		return "", userErr("invalid path")
	}
	c := path.Clean("/" + p)
	if c == "/" {
		return ".", nil
	}
	return c[1:], nil
}

func validName(n string) bool {
	return n != "" && n != "." && n != ".." && len(n) <= 255 && !strings.ContainsAny(n, "/\x00")
}

// Top-level system paths an admin cannot delete or rename from the panel.
var protectedPaths = []string{".", "bin", "boot", "dev", "etc", "home", "lib", "lib32", "lib64", "media", "mnt", "opt", "proc",
	"root", "run", "sbin", "srv", "sys", "tmp", "usr", "var", "www", "www/wwwroot", "var/www", "var/lib", "var/log", "opt/kitepanel", "var/lib/kitepanel", "var/lib/kite-agent", "etc/kitepanel"}

func protected(s FSScope, p string) bool {
	if s.Site() {
		return p == "." || p == "app" || p == "public" || p == "logs" || p == "tmp" || p == spec.FlatDataDir
	}
	return slices.Contains(protectedPaths, p)
}

type FileInfo struct {
	Name   string `json:"name"`
	Type   string `json:"type"` // dir | file | link | other
	Size   int64  `json:"size"`
	Mode   string `json:"mode"` // e.g. 0644
	Mtime  int64  `json:"mtime"`
	Owner  string `json:"owner"`
	Group  string `json:"group"`
	Target string `json:"target,omitempty"`
}

var nameCache = struct {
	sync.Mutex
	u, g map[uint32]string
}{u: map[uint32]string{}, g: map[uint32]string{}}

func ownerNames(st *syscall.Stat_t) (string, string) {
	nameCache.Lock()
	defer nameCache.Unlock()
	un, ok := nameCache.u[st.Uid]
	if !ok {
		un = strconv.Itoa(int(st.Uid))
		if u, err := user.LookupId(un); err == nil {
			un = u.Username
		}
		nameCache.u[st.Uid] = un
	}
	gn, ok := nameCache.g[st.Gid]
	if !ok {
		gn = strconv.Itoa(int(st.Gid))
		if g, err := user.LookupGroupId(gn); err == nil {
			gn = g.Name
		}
		nameCache.g[st.Gid] = gn
	}
	return un, gn
}

func fileInfo(name string, fi fs.FileInfo) FileInfo {
	f := FileInfo{Name: name, Size: fi.Size(), Mode: fmt.Sprintf("%04o", unixMode(fi.Mode())), Mtime: fi.ModTime().Unix()}
	switch {
	case fi.Mode()&fs.ModeSymlink != 0:
		f.Type = "link"
	case fi.IsDir():
		f.Type = "dir"
	case fi.Mode().IsRegular():
		f.Type = "file"
	default:
		f.Type = "other"
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		f.Owner, f.Group = ownerNames(st)
	}
	return f
}

func unixMode(m fs.FileMode) uint32 {
	v := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		v |= 04000
	}
	if m&fs.ModeSetgid != 0 {
		v |= 02000
	}
	if m&fs.ModeSticky != 0 {
		v |= 01000
	}
	return v
}

// fsReq is the input of every fs.* request.
type fsReq struct {
	Scope     FSScope  `json:"scope"`
	Path      string   `json:"path"`
	To        string   `json:"to,omitempty"`
	Paths     []string `json:"paths,omitempty"`
	Content   *string  `json:"content,omitempty"` // text (fs.write)
	Data      string   `json:"data,omitempty"`    // base64 chunk (fs.upload)
	Offset    int64    `json:"offset,omitempty"`
	Done      bool     `json:"done,omitempty"`
	Mode      string   `json:"mode,omitempty"`
	Owner     string   `json:"owner,omitempty"`
	Group     string   `json:"group,omitempty"`
	Recursive bool     `json:"recursive,omitempty"`
	CreateNew bool     `json:"create_new,omitempty"`
	Hidden    bool     `json:"hidden,omitempty"`
}

func (r *RPC) fsCall(fn func(ctx context.Context, root *os.Root, q fsReq) (any, error)) rpcHandler {
	return func(ctx context.Context, req protocol.Request) (any, error) {
		var q fsReq
		if err := params(req, &q); err != nil {
			return nil, err
		}
		root, err := openScope(q.Scope)
		if err != nil {
			return nil, err
		}
		defer root.Close()
		out, err := fn(ctx, root, q)
		return out, fsErr(err)
	}
}

// fsErr turns filesystem errors into messages safe for users.
func fsErr(err error) error {
	var ue errUser
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ue):
		return err
	case errors.Is(err, fs.ErrNotExist):
		return userErr("not found")
	case errors.Is(err, fs.ErrExist):
		return userErr("already exists")
	case errors.Is(err, fs.ErrPermission):
		return userErr("permission denied")
	case strings.Contains(err.Error(), "path escapes from parent"):
		return userErr("that path leaves the allowed folder")
	case errors.Is(err, syscall.ENOTEMPTY):
		return userErr("folder is not empty")
	case errors.Is(err, syscall.ENOTDIR):
		return userErr("not a folder")
	case errors.Is(err, syscall.EISDIR):
		return userErr("is a folder")
	case errors.Is(err, syscall.ENOSPC):
		return userErr("disk is full")
	}
	return err
}

// checkFile refuses hard links in website scopes: a link to a root-owned file could
// otherwise be read or written through the panel with root privileges.
func checkFile(s FSScope, fi fs.FileInfo) error {
	if !s.Site() {
		return nil
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && fi.Mode().IsRegular() && st.Nlink > 1 {
		return userErr("hard-linked files cannot be opened here")
	}
	return nil
}

// openChecked opens p and runs checkFile on the open handle, so the file cannot be
// swapped (e.g. for a hard link) between the check and the read.
func openChecked(root *os.Root, s FSScope, p string) (*os.File, fs.FileInfo, error) {
	f, err := root.OpenFile(p, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	fi, err := f.Stat()
	if err == nil {
		err = checkFile(s, fi)
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, fi, nil
}

// openWritable opens (or creates) p for writing without truncating, checks the handle,
// and only then empties it.
func openWritable(root *os.Root, s FSScope, p string, mode fs.FileMode, truncate bool) (*os.File, error) {
	f, err := root.OpenFile(p, os.O_WRONLY|os.O_CREATE|syscall.O_NONBLOCK, mode)
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = userErr("not a regular file")
	}
	if err == nil {
		err = checkFile(s, fi)
	}
	if err == nil && truncate {
		err = f.Truncate(0)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// adopt gives a new path the owner of its parent folder (the site user in site scopes).
func adopt(root *os.Root, s FSScope, p string) {
	if os.Geteuid() != 0 {
		return
	}
	if s.Site() {
		if u, err := user.Lookup(s.Owner); err == nil {
			uid, _ := strconv.Atoi(u.Uid)
			gid, _ := strconv.Atoi(u.Gid)
			_ = root.Lchown(p, uid, gid)
		}
		return
	}
	if pfi, err := root.Stat(path.Dir(p)); err == nil {
		if st, ok := pfi.Sys().(*syscall.Stat_t); ok {
			_ = root.Lchown(p, int(st.Uid), int(st.Gid))
		}
	}
}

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
	if to == from || strings.HasPrefix(to+"/", from+"/") {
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
			name := strings.TrimPrefix(strings.TrimPrefix(x, dir), "/")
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
			f, _, err := openChecked(root, a.Scope, x)
			if err != nil {
				return err
			}
			defer f.Close()
			_, err = io.Copy(w, f)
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
	fi, err := root.Stat(src)
	if err != nil {
		return fsErr(err)
	}
	if err := checkFile(a.Scope, fi); err != nil {
		return err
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
		f, err := root.Open(src)
		if err != nil {
			return fsErr(err)
		}
		defer f.Close()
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
		f, err := root.Open(src)
		if err != nil {
			return fsErr(err)
		}
		defer f.Close()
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
