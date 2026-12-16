package agent

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"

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
	if s.Flat {
		return p == "." || p == spec.FlatDataDir
	}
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
	uid, gid := 0, 0
	if s.Site() {
		var err error
		if uid, gid, err = lookupIDs(s.Owner); err != nil {
			return
		}
	} else {
		pfi, err := root.Stat(path.Dir(p))
		if err != nil {
			return
		}
		st, ok := pfi.Sys().(*syscall.Stat_t)
		if !ok {
			return
		}
		uid, gid = int(st.Uid), int(st.Gid)
	}
	// Through the handle: the name may have been swapped for a link since it was created.
	lfi, err := root.Lstat(p)
	if err != nil || !lfi.IsDir() && !lfi.Mode().IsRegular() {
		return
	}
	f, fi, err := openChecked(root, s, p)
	if err != nil {
		return
	}
	defer f.Close()
	if os.SameFile(lfi, fi) {
		_ = f.Chown(uid, gid)
	}
}
