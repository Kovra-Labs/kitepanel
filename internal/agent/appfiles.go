package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

var configBackupRoot = "/var/lib/kite-agent/config-backups"

// appFile resolves a request to a file the catalog allows editing; nothing else is reachable.
func appFile(appID, version, path string) (*catalog.App, catalog.File, error) {
	app := catalog.Default.App(appID)
	if app == nil {
		return nil, catalog.File{}, errors.New("unknown app")
	}
	if err := app.Validate(version, nil); err != nil {
		return nil, catalog.File{}, err
	}
	f, ok := app.FileFor(version, filepath.Clean(path))
	if !ok {
		return nil, catalog.File{}, errors.New("this file cannot be edited")
	}
	return app, f, nil
}

// appFileRead returns the file's text (RPC).
func appFileRead(dryRun bool) rpcHandler {
	return func(_ context.Context, req protocol.Request) (any, error) {
		var q spec.AppFile
		if err := params(req, &q); err != nil {
			return nil, err
		}
		_, f, err := appFile(q.App, q.Version, q.Path)
		if err != nil {
			return nil, userErr(err.Error())
		}
		if dryRun { // never read the development machine's own files
			return map[string]any{"path": f.Path, "exists": true, "content": "# " + f.Path + " (dry-run sample)\n"}, nil
		}
		fi, err := os.Lstat(f.Path)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return map[string]any{"path": f.Path, "exists": false, "content": ""}, nil
		case err != nil:
			return nil, err
		case !fi.Mode().IsRegular():
			return nil, userErr("not a regular file")
		case fi.Size() > spec.MaxAppFile:
			return nil, userErr("file is too large to edit here")
		}
		b, err := os.ReadFile(f.Path)
		if err != nil {
			return nil, err
		}
		return map[string]any{"path": f.Path, "exists": true, "content": string(b), "mtime": fi.ModTime().Unix()}, nil
	}
}

var errNotRegular = errors.New("not a regular file")

// readRegular reads a file and its details from one handle; links and special files are refused.
func readRegular(p string) ([]byte, os.FileInfo, error) {
	f, err := os.OpenFile(p, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, nil, errNotRegular
	}
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, nil, errNotRegular
	}
	b, err := io.ReadAll(f)
	return b, fi, err
}

// replaceFile swaps in new content in one step, never through a link somebody prepared.
func replaceFile(p string, b []byte, mode os.FileMode, uid, gid int) error {
	tmp := p + ".kp-tmp"
	_ = os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if err == nil {
		err = f.Chown(uid, gid)
	}
	if err == nil {
		err = f.Chmod(mode)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, p)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// AppFileWrite backs up, replaces (keeping mode and owner), tests and applies a config file.
// A failed test or apply restores the previous content.
func (e *Executor) AppFileWrite(ctx context.Context, q spec.AppFile) error {
	if err := q.Validate(); err != nil {
		return err
	}
	app, f, err := appFile(q.App, q.Version, q.Path)
	if err != nil {
		return err
	}
	if f.Format == "json" && !json.Valid([]byte(q.Content)) {
		return errors.New("the file is not valid JSON")
	}
	mode, uid, gid := os.FileMode(0o644), 0, 0
	// The folder may belong to the app's own user (/etc/redis), who could swap names for links.
	prev, fi, prevErr := readRegular(f.Path)
	if errors.Is(prevErr, errNotRegular) {
		return prevErr
	}
	if fi != nil {
		mode = fi.Mode().Perm()
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			uid, gid = int(st.Uid), int(st.Gid)
		}
	} else if !f.Create && !e.DryRun {
		return fmt.Errorf("%s does not exist: is %s installed?", f.Path, app.Name)
	}
	if prevErr == nil {
		e.backupConfig(app.ID, f.Path, prev)
	}
	write := func(b []byte) error {
		e.Log(fmt.Sprintf("write %s (%d bytes, %o)", f.Path, len(b), mode))
		if e.DryRun {
			return nil
		}
		return replaceFile(f.Path, b, mode, uid, gid)
	}
	restore := func() {
		if e.DryRun {
			return
		}
		if prevErr == nil {
			_ = write(prev)
		} else {
			_ = os.Remove(f.Path)
		}
	}
	if err := write([]byte(q.Content)); err != nil {
		return err
	}
	if len(f.Test) > 0 {
		if err := e.cmd(ctx, f.Test[0], f.Test[1:]...); err != nil {
			restore()
			return fmt.Errorf("configuration test failed (%s), previous file restored", strings.Join(f.Test, " "))
		}
	}
	if f.Apply == "" || app.Service == "" {
		return nil
	}
	svc, err := serviceName(app.ID, q.Version)
	if err != nil {
		return err
	}
	op := "reload-or-restart"
	if f.Apply == "restart" {
		op = "restart"
	}
	if err := e.cmd(ctx, "systemctl", op, svc); err != nil {
		restore()
		_ = e.cmd(ctx, "systemctl", op, svc)
		return fmt.Errorf("systemctl %s %s failed, previous file restored", op, svc)
	}
	return nil
}

// backupConfig keeps the last 10 versions of a file outside any include directory.
func (e *Executor) backupConfig(appID, path string, data []byte) {
	if e.DryRun {
		e.Log("backup " + path)
		return
	}
	dir := filepath.Join(configBackupRoot, appID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	name := strings.ReplaceAll(strings.TrimPrefix(path, "/"), "/", "_")
	_ = os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s.%d", name, time.Now().UnixNano())), data, 0o600)
	old, _ := filepath.Glob(filepath.Join(dir, name+".*"))
	slices.Sort(old)
	for len(old) > 10 {
		os.Remove(old[0])
		old = old[1:]
	}
	e.Log("backup saved in " + dir)
}
