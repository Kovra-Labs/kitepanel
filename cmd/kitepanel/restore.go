package main

import (
	"archive/tar"
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/kitepanel/kitepanel/internal/config"
	"github.com/kitepanel/kitepanel/internal/store"
)

// restorePanel replaces the panel database and key with a panel backup. The panel must be
// stopped; the current files are kept as *.before-restore-<time>.
func restorePanel(args []string) error {
	if len(args) < 1 || args[0] == "" || args[0][0] == '-' {
		return errors.New("usage: kitepanel restore <panel_YYYYmmdd-HHMMSS.tar.gz | server_YYYYmmdd-HHMMSS.tar> [-data DIR]")
	}
	file := args[0]
	cfg, err := config.Load(args[1:])
	if err != nil {
		return err
	}
	if l, err := net.Listen("tcp", cfg.Addr); err != nil {
		return errors.New("the panel is running: stop it first (systemctl stop kitepanel)")
	} else {
		l.Close()
	}
	stage, err := os.MkdirTemp(cfg.DataDir, ".restore-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err := extractPanelBackup(file, stage); err != nil {
		return err
	}
	// Opening checks the snapshot and migrates an older backup to this version.
	st, err := store.Open(stage)
	if err != nil {
		return fmt.Errorf("the backup database is not usable: %w", err)
	}
	st.Close()

	suffix := ".before-restore-" + time.Now().Format("20060102-150405")
	var owner *syscall.Stat_t
	if fi, err := os.Stat(cfg.DataDir); err == nil {
		owner, _ = fi.Sys().(*syscall.Stat_t)
	}
	for _, n := range []string{"kitepanel.db", "secret.key"} {
		dst := filepath.Join(cfg.DataDir, n)
		if _, err := os.Stat(dst); err == nil {
			if err := os.Rename(dst, dst+suffix); err != nil {
				return err
			}
		}
		if n == "kitepanel.db" {
			for _, x := range []string{"-wal", "-shm"} {
				_ = os.Rename(dst+x, dst+x+suffix)
			}
		}
		if err := os.Rename(filepath.Join(stage, n), dst); err != nil {
			return err
		}
		if owner != nil && os.Geteuid() == 0 {
			_ = os.Chown(dst, int(owner.Uid), int(owner.Gid))
		}
	}
	fmt.Println("Restored. Previous files were kept with the suffix " + suffix + ".")
	fmt.Println("Start the panel again: systemctl start kitepanel")
	return nil
}

func extractPanelBackup(file, dir string) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	if strings.HasSuffix(file, ".tar") {
		// A full server backup carries the panel backup at panel/panel_*.tar.gz.
		outer := tar.NewReader(f)
		for {
			h, err := outer.Next()
			if err != nil {
				return errors.New("no panel data in this full backup")
			}
			n := strings.TrimPrefix(h.Name, "./")
			if h.Typeflag == tar.TypeReg && strings.HasPrefix(n, "panel/panel_") && strings.HasSuffix(n, ".tar.gz") && !strings.Contains(n[6:], "/") {
				return extractPanelArchive(outer, dir)
			}
		}
	}
	return extractPanelArchive(f, dir)
}

func extractPanelArchive(f io.Reader, dir string) error {
	gz, err := gzip.NewReader(f)
	if err != nil {
		return errors.New("not a panel backup (gzip)")
	}
	tr := tar.NewReader(gz)
	limits := map[string]int64{"kitepanel.db": 8 << 30, "secret.key": 4096}
	seen := map[string]bool{}
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errors.New("not a panel backup (tar)")
		}
		max, ok := limits[h.Name]
		if !ok || h.Typeflag != tar.TypeReg || h.Size > max || seen[h.Name] {
			return fmt.Errorf("unexpected entry %q in the backup", h.Name)
		}
		seen[h.Name] = true
		out, err := os.OpenFile(filepath.Join(dir, h.Name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			return err
		}
		_, err = io.Copy(out, io.LimitReader(tr, max))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return err
		}
	}
	if !seen["kitepanel.db"] || !seen["secret.key"] {
		return errors.New("the backup is incomplete")
	}
	return nil
}
