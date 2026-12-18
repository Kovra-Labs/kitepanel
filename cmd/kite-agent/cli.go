package main

import (
	"bytes"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/kitepanel/kitepanel"
)

const cliMarker = "# kitepanel-cli:"

// installCLI keeps the "kitepanel" server command (and its short name "kp") up to date in
// dir, so it also arrives with updates made from the panel. Files that are not ours are left alone.
func installCLI(dir string, script []byte) error {
	path := filepath.Join(dir, "kitepanel")
	fi, err := os.Lstat(path)
	switch {
	case err == nil:
		if !fi.Mode().IsRegular() {
			return nil
		}
		cur, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(cur, []byte(cliMarker)) {
			return nil
		}
		if !bytes.Equal(cur, script) || fi.Mode().Perm() != 0o755 {
			if err := writeExecutable(path, script); err != nil {
				return err
			}
		}
	case errors.Is(err, fs.ErrNotExist):
		if err := writeExecutable(path, script); err != nil {
			return err
		}
	default:
		return err
	}
	short := filepath.Join(dir, "kp")
	if _, err := os.Lstat(short); errors.Is(err, fs.ErrNotExist) {
		return os.Symlink("kitepanel", short)
	}
	return nil
}

func writeExecutable(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".kitepanel-cli-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// installServerCLI is best effort: the agent must run even when /usr/local/bin is read-only.
func installServerCLI() {
	if err := installCLI("/usr/local/bin", kitepanel.CLIScript()); err != nil {
		slog.Warn("could not install the kitepanel server command", "err", err)
	}
}
