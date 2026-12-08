package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// Backups are root-only files in /www/backup/<kind>/<name>/<name>_<YYYYmmdd-HHMMSS>.<ext>.
// Website archives are created as root (read-only) but always extracted and swapped in as
// the website's own user, so a crafted archive or a symlink race cannot touch other files.

// backupBase is /www/backup, or inside the files sandbox in development.
func (e *Executor) backupBase() string {
	if e.DryRun && fsSandbox != "" {
		return filepath.Join(fsSandbox, spec.BackupRoot)
	}
	return spec.BackupRoot
}

func backupBaseRPC(dry bool) string {
	if dry && fsSandbox != "" {
		return filepath.Join(fsSandbox, spec.BackupRoot)
	}
	return spec.BackupRoot
}

func backupExt(b spec.BackupJob) string {
	switch {
	case b.Kind == "site":
		return ".tar.gz"
	case b.Engine == "mysql":
		return ".sql.gz"
	}
	return ".dump"
}

// Backup writes one backup and prunes old ones. It returns {"file","size"}.
func (e *Executor) Backup(ctx context.Context, b spec.BackupJob) (json.RawMessage, error) {
	if err := b.Validate(false); err != nil {
		return nil, err
	}
	dir := filepath.Join(e.backupBase(), b.Kind, b.Name())
	if err := os.MkdirAll(dir, 0o700); err != nil && !e.DryRun {
		return nil, err
	}
	_ = os.Chmod(e.backupBase(), 0o700)
	name := b.Name() + "_" + time.Now().Format("20060102-150405") + backupExt(b)
	final := filepath.Join(dir, name)
	part := final + ".part"
	var err error
	switch {
	case e.DryRun:
		e.Log("would write " + final)
		if fsSandbox != "" {
			err = os.WriteFile(final, []byte("dry-run backup of "+b.Name()+"\n"), 0o600)
		}
	case b.Kind == "site":
		err = e.backupSite(ctx, b, part)
	default:
		err = e.backupDatabase(ctx, b, part)
	}
	if err == nil && !e.DryRun {
		err = os.Rename(part, final)
	}
	if err != nil {
		_ = os.Remove(part)
		return nil, err
	}
	var size int64
	if fi, err := os.Stat(final); err == nil {
		size = fi.Size()
	}
	e.Log(fmt.Sprintf("backup %s (%d bytes)", final, size))
	if b.Keep > 0 {
		e.pruneBackups(dir, b.Name(), b.Keep)
	}
	out, _ := json.Marshal(map[string]any{"file": name, "size": size})
	return out, nil
}

func (e *Executor) backupSite(ctx context.Context, b spec.BackupJob, part string) error {
	return e.tarSite(ctx, spec.SiteBase(b.Domain), part)
}

func (e *Executor) tarSite(ctx context.Context, base, part string) error {
	if !fileExists(base) {
		return errors.New("the website folder does not exist")
	}
	e.Log("$ tar -czf " + part + " --exclude=./tmp -C " + base + " .")
	c := exec.CommandContext(ctx, "tar", "--create", "--gzip", "--file", part, "--exclude=./tmp", "--warning=no-file-changed", "-C", base, ".")
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	e.logOutput(out.String())
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return os.Chmod(part, 0o600) // files changed while reading: the archive is still usable
	}
	if err != nil {
		return errors.New("could not create the archive")
	}
	return os.Chmod(part, 0o600)
}

func (e *Executor) backupDatabase(ctx context.Context, b spec.BackupJob, part string) error {
	f, err := os.OpenFile(part, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	var c *exec.Cmd
	var w io.Writer = f
	var gz *gzip.Writer
	if b.Engine == "mysql" {
		dump := "mysqldump"
		if !haveCmd(dump) {
			dump = "mariadb-dump"
		}
		c = exec.CommandContext(ctx, dump, "--protocol=socket", "-uroot", "--single-transaction", "--quick", "--routines", "--triggers", "--events", "--default-character-set=utf8mb4", b.DBName)
		gz = gzip.NewWriter(f)
		w = gz
	} else {
		c = exec.CommandContext(ctx, "runuser", "-u", "postgres", "--", "pg_dump", "-Fc", "--no-password", b.DBName)
	}
	e.Log("$ " + strings.Join(c.Args, " ") + " > " + part)
	var stderr bytes.Buffer
	c.Stdout, c.Stderr = w, &stderr
	if err := c.Run(); err != nil {
		e.logOutput(stderr.String())
		return errors.New("database dump failed")
	}
	if gz != nil {
		if err := gz.Close(); err != nil {
			return err
		}
	}
	return f.Sync()
}

func (e *Executor) logOutput(s string) {
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		if l != "" {
			e.Log(l)
		}
	}
}

// pruneBackups keeps the newest keep backups of one target.
func (e *Executor) pruneBackups(dir, name string, keep int) {
	list := listBackupDir(dir, name)
	sort.Slice(list, func(i, j int) bool { return list[i] > list[j] }) // timestamped names sort by age
	for _, f := range list[min(keep, len(list)):] {
		e.Log("prune " + f)
		_ = os.Remove(filepath.Join(dir, f))
	}
}

func listBackupDir(dir, name string) []string {
	ents, _ := os.ReadDir(dir)
	out := []string{}
	for _, en := range ents {
		if en.Type().IsRegular() && spec.ValidBackupFile(en.Name()) && strings.HasPrefix(en.Name(), name+"_") {
			out = append(out, en.Name())
		}
	}
	return out
}

// Restore replaces a website's files or a database's contents with a backup.
func (e *Executor) Restore(ctx context.Context, b spec.BackupJob) error {
	if err := b.Validate(true); err != nil {
		return err
	}
	if !strings.HasPrefix(b.File, b.Name()+"_") {
		return errors.New("this backup belongs to another target")
	}
	path := filepath.Join(e.backupBase(), b.Kind, b.Name(), b.File)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return errors.New("backup file not found")
	}
	if e.DryRun {
		e.Log("would restore " + path)
		return nil
	}
	if b.Kind == "site" {
		return e.restoreSite(ctx, b, path)
	}
	return e.restoreDatabase(ctx, b, path)
}

func (e *Executor) asSite(ctx context.Context, site string, stdin io.Reader, args ...string) error {
	full := append([]string{"-u", site, "--"}, args...)
	e.Log("$ runuser " + strings.Join(full, " "))
	c := exec.CommandContext(ctx, "runuser", full...)
	c.Stdin = stdin
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	e.logOutput(out.String())
	return err
}

func (e *Executor) restoreSite(ctx context.Context, b spec.BackupJob, path string) error {
	site := b.SiteUser
	base := spec.SiteBase(b.Domain)
	if !fileExists(base) {
		return errors.New("the website folder does not exist: save the website first")
	}
	// Safety copy of the current files first.
	pre := b
	pre.Keep = 0
	if _, err := e.Backup(ctx, pre); err != nil {
		return fmt.Errorf("could not back up the current files first: %w", err)
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return e.restoreSiteFiles(ctx, site, base, f)
}

// restoreSiteFiles extracts a gzip tar of a website folder as the website's user and swaps it in.
func (e *Executor) restoreSiteFiles(ctx context.Context, site, base string, f io.Reader) error {
	stage := ".kp-restore-" + time.Now().Format("20060102150405")
	stageDir := base + "/" + stage
	if err := e.asSite(ctx, site, nil, "mkdir", "-m", "0700", "--", stageDir); err != nil {
		return errors.New("could not prepare the restore folder")
	}
	cleanup := func() { _ = e.asSite(context.WithoutCancel(ctx), site, nil, "rm", "-rf", "--", stageDir) }
	if err := e.asSite(ctx, site, f, "tar", "--extract", "--gzip", "--file", "-", "--no-same-owner", "-C", stageDir); err != nil {
		cleanup()
		return errors.New("could not extract the backup: the current files were not changed")
	}
	// Swap: remove current entries (except tmp/ and the stage), then move the restored ones in.
	ents, err := os.ReadDir(base)
	if err != nil {
		cleanup()
		return err
	}
	for _, en := range ents {
		if n := en.Name(); n != stage && n != "tmp" {
			if err := e.asSite(ctx, site, nil, "rm", "-rf", "--", base+"/"+n); err != nil {
				cleanup()
				return errors.New("could not remove " + n + "; a copy of the previous files is in the backups")
			}
		}
	}
	restored, _ := os.ReadDir(stageDir)
	for _, en := range restored {
		if n := en.Name(); n != "tmp" {
			if err := e.asSite(ctx, site, nil, "mv", "-T", "--", stageDir+"/"+n, base+"/"+n); err != nil {
				cleanup()
				return errors.New("could not move " + n + " into place; a copy of the previous files is in the backups")
			}
		}
	}
	cleanup()
	return nil
}

func (e *Executor) restoreDatabase(ctx context.Context, b spec.BackupJob, path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	var c *exec.Cmd
	if b.Engine == "mysql" {
		gz, err := gzip.NewReader(f)
		if err != nil {
			return errors.New("the backup is not a valid gzip file")
		}
		cli := "mysql"
		if !haveCmd(cli) {
			cli = "mariadb"
		}
		c = exec.CommandContext(ctx, cli, "--protocol=socket", "-uroot", "--default-character-set=utf8mb4", b.DBName)
		c.Stdin = gz
	} else {
		c = exec.CommandContext(ctx, "runuser", "-u", "postgres", "--", "pg_restore", "--clean", "--if-exists", "--no-owner",
			"--no-privileges", "--role="+b.DBUser, "--single-transaction", "-d", b.DBName)
		c.Stdin = f
	}
	e.Log("$ " + strings.Join(c.Args, " ") + " < " + path)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err = c.Run()
	e.logOutput(out.String())
	if err != nil {
		return errors.New("restore failed; see the log above")
	}
	return nil
}

// --- RPC: list and delete ---

type BackupFile struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
	File string `json:"file"`
	Path string `json:"path"` // as seen by the file manager
	Size int64  `json:"size"`
	Time int64  `json:"time"`
}

func backupList(dry bool) []BackupFile {
	root := backupBaseRPC(dry)
	out := []BackupFile{}
	for _, kind := range []string{"site", "database", "full"} {
		names, _ := os.ReadDir(filepath.Join(root, kind))
		for _, n := range names {
			if !n.IsDir() {
				continue
			}
			dir := filepath.Join(root, kind, n.Name())
			for _, f := range listBackupDir(dir, n.Name()) {
				fi, err := os.Lstat(filepath.Join(dir, f))
				if err != nil {
					continue
				}
				out = append(out, BackupFile{Kind: kind, Name: n.Name(), File: f, Size: fi.Size(), Time: fi.ModTime().Unix(),
					Path: spec.BackupRoot + "/" + kind + "/" + n.Name() + "/" + f})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Time > out[j].Time })
	return out
}

func (r *RPC) backupList(_ context.Context, _ protocol.Request) (any, error) {
	return backupList(r.DryRun), nil
}

func (r *RPC) backupDelete(_ context.Context, req protocol.Request) (any, error) {
	var q struct {
		Kind string `json:"kind"`
		Name string `json:"name"`
		File string `json:"file"`
	}
	if err := params(req, &q); err != nil {
		return nil, err
	}
	if (q.Kind != "site" && q.Kind != "database" && q.Kind != "full") || !spec.ValidBackupFile(q.File) || !strings.HasPrefix(q.File, q.Name+"_") ||
		strings.ContainsAny(q.Name, "/\\") || q.Name == "" || q.Name == "." || q.Name == ".." {
		return nil, userErr("invalid backup")
	}
	p := filepath.Join(backupBaseRPC(r.DryRun), q.Kind, q.Name, q.File)
	if fi, err := os.Lstat(p); err != nil || !fi.Mode().IsRegular() {
		return nil, userErr("backup not found")
	}
	if err := os.Remove(p); err != nil {
		return nil, userErr("could not delete the backup")
	}
	return map[string]bool{"ok": true}, nil
}
