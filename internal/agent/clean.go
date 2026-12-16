package agent

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// Clean measures (scan) or frees (clean) disk space. Every location is fixed here; file
// walks hold directory descriptors and never follow symlinks, so a user who can write to
// /tmp or a service log folder cannot redirect a delete elsewhere.
func (e *Executor) Clean(ctx context.Context, j spec.CleanJob) (json.RawMessage, error) {
	if err := j.Validate(); err != nil {
		return nil, err
	}
	out := make([]spec.CleanItem, 0, len(j.Items))
	for _, id := range j.Items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		before := e.cleanScan(ctx, id, j)
		if j.Scan || before.Skip || before.Error != "" {
			out = append(out, before)
			continue
		}
		e.Log("== " + id)
		it := spec.CleanItem{ID: id}
		if err := e.cleanRun(ctx, id, j); err != nil {
			it.Error = err.Error()
			e.Log("ERROR: " + err.Error())
		}
		after := e.cleanScan(ctx, id, j)
		it.Bytes, it.Count = max(0, before.Bytes-after.Bytes), max(0, before.Count-after.Count)
		e.Log("freed " + humanBytes(it.Bytes))
		out = append(out, it)
	}
	b, _ := json.Marshal(out)
	return b, nil
}

const (
	tmpMaxAge     = 10 * 24 * time.Hour
	journalMaxAge = 7 * 24 * time.Hour
)

var (
	// "syslog.1", "auth.log.2.gz", "dpkg.log.old"; not MySQL binary logs (".000001").
	rotatedLog = regexp.MustCompile(`\.(\d{1,3}|old)(\.(gz|xz|bz2|zst))?$|\.(gz|xz|bz2|zst)$`)
	siteLog    = regexp.MustCompile(`^[a-z]+\.log$`)
)

func (e *Executor) cleanScan(ctx context.Context, id string, j spec.CleanJob) spec.CleanItem {
	it := spec.CleanItem{ID: id}
	add := func(_ string, size int64) { it.Bytes += size; it.Count++ }
	now := time.Now()
	switch id {
	case "packages":
		if !haveCmd("apt-get") {
			it.Skip = true
			return it
		}
		safeWalk("/var/cache/apt/archives", 1, func(name string, st *unix.Stat_t) bool { return strings.HasSuffix(name, ".deb") }, add)
		pkgs := autoremovable(ctx)
		if len(pkgs) > 0 {
			it.Bytes += installedSize(ctx, pkgs)
			it.Count += len(pkgs)
			it.Detail = strings.Join(pkgs[:min(len(pkgs), 12)], ", ")
			if len(pkgs) > 12 {
				it.Detail += ", …"
			}
		}
	case "journal":
		// Archived journal files (name contains "@") older than a week; the active ones stay.
		safeWalk("/var/log/journal", 2, func(name string, st *unix.Stat_t) bool {
			archived := strings.Contains(name, "@") && (strings.HasSuffix(name, ".journal") || strings.HasSuffix(name, ".journal~"))
			return archived && st.Mtim.Sec < now.Add(-journalMaxAge).Unix()
		}, add)
	case "logs":
		// Rotated logs only. KitePanel's own folder is skipped: website statistics read its rotated days.
		safeWalk("/var/log", 6, func(name string, st *unix.Stat_t) bool { return rotatedLog.MatchString(name) }, add, "journal", "kitepanel")
	case "tmp":
		for _, dir := range []string{"/tmp", "/var/tmp"} {
			safeWalk(dir, 8, func(name string, st *unix.Stat_t) bool { return olderThan(st, now, tmpMaxAge) }, add, "systemd-private-*", ".*-unix", "snap-private-tmp")
		}
	case "crash":
		safeWalk("/var/crash", 1, func(string, *unix.Stat_t) bool { return true }, add)
		safeWalk("/var/lib/systemd/coredump", 1, func(string, *unix.Stat_t) bool { return true }, add)
	case "docker":
		if !dockerAvailable() || !haveCmd("docker") {
			it.Skip = true
			return it
		}
		n, err := dockerReclaimable(ctx)
		if err != nil {
			it.Error = "could not read Docker disk usage"
		}
		it.Bytes = n
	case "backups":
		for _, f := range oldBackups(e.backupBase(), j.KeepBackups) {
			if fi, err := os.Lstat(f); err == nil {
				add(f, fi.Size())
			}
		}
	case "sitelogs":
		limit := int64(j.LogMB) << 20
		safeWalk(spec.SiteLogRoot, 2, func(name string, st *unix.Stat_t) bool { return siteLog.MatchString(name) && st.Size > limit }, add)
	}
	return it
}

func (e *Executor) cleanRun(ctx context.Context, id string, j spec.CleanJob) error {
	if e.DryRun {
		e.Log("[dry-run] would clean " + id)
		return nil
	}
	now := time.Now()
	del := func(dir string, depth int, match func(string, *unix.Stat_t) bool, skip ...string) {
		safeDelete(dir, depth, match, e.Log, skip...)
	}
	switch id {
	case "packages":
		if err := e.cmd(ctx, "apt-get", "clean"); err != nil {
			return err
		}
		// No --purge: settings of apps removed with "keep settings and data" stay.
		return e.cmd(ctx, "apt-get", "-y", "autoremove")
	case "journal":
		return e.cmd(ctx, "journalctl", "--vacuum-time=7d")
	case "logs":
		del("/var/log", 6, func(name string, st *unix.Stat_t) bool { return rotatedLog.MatchString(name) }, "journal", "kitepanel")
	case "tmp":
		for _, dir := range []string{"/tmp", "/var/tmp"} {
			del(dir, 8, func(name string, st *unix.Stat_t) bool { return olderThan(st, now, tmpMaxAge) }, "systemd-private-*", ".*-unix", "snap-private-tmp")
		}
	case "crash":
		del("/var/crash", 1, func(string, *unix.Stat_t) bool { return true })
		del("/var/lib/systemd/coredump", 1, func(string, *unix.Stat_t) bool { return true })
	case "docker":
		// Stopped containers, unused images, networks and build cache. Volumes (data) stay.
		return e.cmd(ctx, "docker", "system", "prune", "-af")
	case "backups":
		for _, f := range oldBackups(e.backupBase(), j.KeepBackups) {
			e.Log("remove " + f)
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				e.Log("ERROR: " + err.Error())
			}
		}
	case "sitelogs":
		limit := int64(j.LogMB) << 20
		truncateSiteLogs(limit, e.Log)
	}
	return nil
}

func olderThan(st *unix.Stat_t, now time.Time, age time.Duration) bool {
	cut := now.Add(-age).Unix()
	return st.Mtim.Sec < cut && st.Atim.Sec < cut && st.Ctim.Sec < cut
}

// safeWalk calls found for every regular file under root (at most depth levels) that match
// accepts. Directories are opened relative to their parent with O_NOFOLLOW, so a symlink
// anywhere in the tree is never entered. skip lists directory names (glob) not to enter.
func safeWalk(root string, depth int, match func(string, *unix.Stat_t) bool, found func(string, int64), skip ...string) {
	walkFD(root, depth, match, skip, func(_ int, path, _ string, st *unix.Stat_t) { found(path, st.Size) })
}

// safeDelete removes the matching files with unlinkat on the directory descriptor it checked.
func safeDelete(root string, depth int, match func(string, *unix.Stat_t) bool, log func(string), skip ...string) {
	n := 0
	walkFD(root, depth, match, skip, func(dirfd int, path, name string, _ *unix.Stat_t) {
		if err := unix.Unlinkat(dirfd, name, 0); err == nil {
			n++
		} else if !errors.Is(err, unix.ENOENT) {
			log("ERROR: remove " + path + ": " + err.Error())
		}
	})
	if n > 0 {
		log("removed " + strconv.Itoa(n) + " file(s) in " + root)
	}
}

func walkFD(root string, depth int, match func(string, *unix.Stat_t) bool, skip []string, visit func(dirfd int, path, name string, st *unix.Stat_t)) {
	fd, err := unix.Open(root, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return
	}
	walkDir(fd, root, depth, match, skip, visit)
}

func walkDir(fd int, path string, depth int, match func(string, *unix.Stat_t) bool, skip []string, visit func(int, string, string, *unix.Stat_t)) {
	f := os.NewFile(uintptr(fd), path) // owns fd
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return
	}
	sort.Strings(names)
	for _, name := range names {
		var st unix.Stat_t
		if unix.Fstatat(fd, name, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
			continue
		}
		full := path + "/" + name
		switch st.Mode & unix.S_IFMT {
		case unix.S_IFREG:
			if match(name, &st) {
				visit(fd, full, name, &st)
			}
		case unix.S_IFDIR:
			if depth <= 1 || slices.ContainsFunc(skip, func(p string) bool { ok, _ := filepath.Match(p, name); return ok }) {
				continue
			}
			sub, err := unix.Openat(fd, name, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				continue
			}
			walkDir(sub, full, depth-1, match, skip, visit)
		}
	}
}

// truncateSiteLogs empties live website logs above limit. nginx appends (O_APPEND), so it
// keeps writing from the start of the emptied file without a reload.
func truncateSiteLogs(limit int64, log func(string)) {
	walkFD(spec.SiteLogRoot, 2, func(name string, st *unix.Stat_t) bool { return siteLog.MatchString(name) && st.Size > limit }, nil,
		func(dirfd int, path, name string, _ *unix.Stat_t) {
			fd, err := unix.Openat(dirfd, name, unix.O_WRONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
			if err != nil {
				log("ERROR: " + path + ": " + err.Error())
				return
			}
			defer unix.Close(fd)
			var st unix.Stat_t
			if unix.Fstat(fd, &st) != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
				return
			}
			if err := unix.Ftruncate(fd, 0); err != nil {
				log("ERROR: " + path + ": " + err.Error())
				return
			}
			log("emptied " + path + " (" + humanBytes(st.Size) + ")")
		})
}

// oldBackups lists backup files beyond the newest keep of each website, database and full backup.
func oldBackups(base string, keep int) []string {
	var out []string
	for _, kind := range []string{"site", "database", "full"} {
		names, _ := os.ReadDir(filepath.Join(base, kind))
		for _, n := range names {
			if !n.Type().IsDir() {
				continue
			}
			dir := filepath.Join(base, kind, n.Name())
			list := slices.DeleteFunc(listBackupDir(dir, n.Name()), spec.UploadedBackup) // uploads are kept
			sort.Sort(sort.Reverse(sort.StringSlice(list)))                              // timestamped names: newest first
			for _, f := range list[min(keep, len(list)):] {
				out = append(out, filepath.Join(dir, f))
			}
		}
	}
	return out
}

// autoremovable lists the packages apt-get autoremove would remove.
func autoremovable(ctx context.Context) []string {
	out, err := output(ctx, "apt-get", "-s", "autoremove")
	if err != nil {
		return nil
	}
	var pkgs []string
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		if f := strings.Fields(sc.Text()); len(f) > 1 && f[0] == "Remv" {
			pkgs = append(pkgs, f[1])
		}
	}
	return pkgs
}

func installedSize(ctx context.Context, pkgs []string) int64 {
	out, _ := output(ctx, "dpkg-query", append([]string{"-W", "-f=${Installed-Size}\n"}, pkgs...)...)
	var kb int64
	for _, l := range strings.Fields(out) {
		n, _ := strconv.ParseInt(l, 10, 64)
		kb += n
	}
	return kb << 10
}

// dockerReclaimable sums the "reclaimable" column of docker system df, volumes excluded.
func dockerReclaimable(ctx context.Context) (int64, error) {
	out, err := output(ctx, "docker", "system", "df", "--format", "{{json .}}")
	if err != nil {
		return 0, err
	}
	var total int64
	for _, l := range strings.Split(strings.TrimSpace(out), "\n") {
		var row struct{ Type, Reclaimable string }
		if json.Unmarshal([]byte(l), &row) != nil || strings.Contains(row.Type, "Volume") {
			continue
		}
		if f := strings.Fields(row.Reclaimable); len(f) > 0 {
			total += parseDockerSize(f[0])
		}
	}
	return total, nil
}

var dockerSize = regexp.MustCompile(`^([0-9.]+)\s*([kKMGTP]?B)$`)

// parseDockerSize reads Docker's decimal sizes ("1.2GB", "512kB", "0B").
func parseDockerSize(s string) int64 {
	m := dockerSize.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	f, _ := strconv.ParseFloat(m[1], 64)
	mult := map[string]float64{"B": 1, "kB": 1e3, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12, "PB": 1e15}[m[2]]
	return int64(f * mult)
}
