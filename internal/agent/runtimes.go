package agent

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/updater"
)

// runtimeRoot holds KitePanel's runtimes and the PHP command folders (a variable for tests).
var runtimeRoot = "/opt/kitepanel/runtimes"

// phpBinRoot is where Debian/Ubuntu put php8.x, phpize8.x, … (a variable for tests).
var phpBinRoot = "/usr/bin"

// systemPath comes after the chosen runtimes.
const systemPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin:/opt/kitepanel/bin"

// runtimeBinFor returns the bin folder of a runtime version (it may not exist).
func runtimeBinFor(kind, version string) string {
	switch kind {
	case "nodejs":
		return runtimeRoot + "/node/" + version + "/bin"
	case "go":
		return runtimeRoot + "/go/" + version + "/bin"
	case "python":
		m, _ := filepath.Glob(runtimeRoot + "/python/cpython-" + version + ".*/bin")
		if len(m) > 0 { // newest patch release: 3.12.10 comes after 3.12.9
			patch := func(p string) string { return strings.TrimPrefix(filepath.Base(filepath.Dir(p)), "cpython-") }
			return slices.MaxFunc(m, func(a, b string) int { return updater.Compare(patch(a), patch(b)) })
		}
		return runtimeRoot + "/python/cpython-" + version + "/bin"
	case "php":
		return runtimeRoot + "/php/" + version + "/bin"
	}
	return ""
}

// phpCommands are linked without their version suffix, so `php` (and composer, which
// runs `env php`) uses the chosen version.
var phpCommands = []string{"php", "phpize", "php-config", "phar", "phar.phar"}

// ensurePHPBin keeps a folder of plain-named links to one installed PHP version's commands.
func ensurePHPBin(version string) (string, bool) {
	if _, err := os.Stat(phpBinRoot + "/php" + version); err != nil {
		return "", false
	}
	dir := runtimeBinFor("php", version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", false
	}
	for _, c := range phpCommands {
		target, link := phpBinRoot+"/"+c+version, dir+"/"+c
		if _, err := os.Stat(target); err != nil {
			_ = os.Remove(link)
			continue
		}
		if cur, err := os.Readlink(link); err == nil && cur == target {
			continue
		}
		tmp := link + ".tmp"
		_ = os.Remove(tmp)
		if os.Symlink(target, tmp) != nil || os.Rename(tmp, link) != nil {
			_ = os.Remove(tmp)
		}
	}
	return dir, true
}

// newestRuntime is the newest installed version of a runtime the App Store puts in its own
// folder (Node.js, Python, Go), or "".
func newestRuntime(kind string) string {
	app := catalog.Default.App(kind)
	if kind == "php" || app == nil {
		return "" // PHP's newest version is already the system's php
	}
	for _, v := range app.Versions { // newest first
		if dirExists(runtimeBinFor(kind, v)) {
			return v
		}
	}
	return ""
}

// runtimePath builds a PATH with the chosen runtimes first; a runtime with no version
// chosen uses its newest installed one. Versions that are not installed (or invalid) are
// left out, so the system's own command is used instead.
func runtimePath(rt map[string]string) string {
	var dirs []string
	for _, kind := range spec.RuntimeKinds {
		v := rt[kind]
		if v == "" {
			v = newestRuntime(kind)
		}
		if v == "" || spec.Runtimes(map[string]string{kind: v}).Validate() != nil {
			continue
		}
		if kind == "php" {
			if d, ok := ensurePHPBin(v); ok && safeDirRe.MatchString(d) {
				dirs = append(dirs, d)
			}
			continue
		}
		if d := runtimeBinFor(kind, v); dirExists(d) {
			dirs = append(dirs, d)
		}
	}
	return strings.Join(append(dirs, systemPath), ":")
}

// safeDirRe keeps PATH safe to put unquoted in a cron line.
var safeDirRe = regexp.MustCompile(`^/[A-Za-z0-9._/-]+$`)

func dirExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir() && safeDirRe.MatchString(p)
}

// profilePath restores the PATH a panel terminal was opened with: Debian's /etc/profile
// resets PATH in login shells, and profile.d scripts run after that.
var profilePath = "/etc/profile.d/kitepanel-path.sh"

const profileScript = `# Managed by KitePanel: a panel terminal keeps the runtime versions it was opened with.
if [ -n "${KITEPANEL_PATH:-}" ]; then PATH="$KITEPANEL_PATH"; export PATH; fi
`

func ensureProfilePath() {
	if b, err := os.ReadFile(profilePath); err == nil && string(b) == profileScript {
		return
	}
	tmp := profilePath + ".tmp"
	if os.WriteFile(tmp, []byte(profileScript), 0o644) == nil {
		_ = os.Rename(tmp, profilePath)
	}
}
