package agent

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/user"
	"path"
	"strconv"
	"syscall"

	"github.com/kitepanel/kitepanel/internal/secure"
)

// Writes by root into folders a website user controls. That user can swap any name for a
// symlink at any moment, so everything here works on open handles, never on a checked path.

// lookupIDs returns the uid and gid of a local user.
func lookupIDs(owner string) (uid, gid int, err error) {
	u, err := user.Lookup(owner)
	if err != nil {
		return 0, 0, err
	}
	if uid, err = strconv.Atoi(u.Uid); err != nil {
		return 0, 0, err
	}
	gid, err = strconv.Atoi(u.Gid)
	return uid, gid, err
}

// writeOwned puts a file (rel, below base) owned by owner into a website folder. Links that
// leave base are refused, and the file is created under a name nobody can prepare.
func (e *Executor) writeOwned(base, rel string, data []byte, mode os.FileMode, owner string) error {
	e.Log(fmt.Sprintf("write %s/%s (%d bytes)", base, rel, len(data)))
	if e.DryRun {
		return nil
	}
	uid, gid, err := lookupIDs(owner)
	if err != nil {
		return err
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		return err
	}
	defer root.Close()
	tmp := path.Join(path.Dir(rel), ".kp-"+secure.Token(9))
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(mode)
	}
	if err == nil {
		err = f.Chown(uid, gid)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, rel)
	}
	if err != nil {
		_ = root.Remove(tmp)
	}
	return err
}

// mkdirOwned creates a folder and sets its mode and owner; a symlink in its place is kept as it is.
func (e *Executor) mkdirOwned(p string, mode os.FileMode, owner string) error {
	if e.DryRun {
		e.Log(fmt.Sprintf("mkdir %s (%o, %s)", p, mode, owner))
		return nil
	}
	uid, gid, err := lookupIDs(owner)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(p, mode); err != nil {
		return err
	}
	d, err := os.OpenFile(p, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if fi, lerr := os.Lstat(p); lerr == nil && fi.Mode()&fs.ModeSymlink != 0 && (errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.ELOOP)) {
			e.Log("kept symlink " + p)
			return nil
		}
		return err
	}
	defer d.Close()
	if err := d.Chmod(mode); err != nil {
		return err
	}
	return d.Chown(uid, gid)
}
