package agent

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// A full backup is an uncompressed tar of already-compressed parts, read back in one pass:
//
//	manifest.json          what is inside, plus database users (password hashes only)
//	config.tar.gz          configs KitePanel manages (restored)
//	system-config.tar.gz   distro configs such as nginx.conf and php.ini (kept for reference only)
//	panel/panel_*.tar.gz   the panel's data (restored with `kitepanel restore`)
//	databases/<engine>-<name>.sql.gz|.dump
//	sites/<domain>.tar.gz  website folders, extracted as each website's own user

const fullFormat = 1

// fullConfigGlobs are the files KitePanel writes; only these are ever restored.
var fullConfigGlobs = []string{
	"/etc/nginx/conf.d/kp-*.conf", "/etc/nginx/conf.d/kitepanel-*.conf", "/etc/nginx/conf.d/00-kitepanel-*.conf", "/etc/nginx/kitepanel",
	"/etc/php/*/fpm/pool.d/kp-*.conf",
	"/etc/letsencrypt",
	cronFile, cronScriptDir, "/etc/logrotate.d/kitepanel",
	"/etc/systemd/system/kp-app-*.service", "/etc/systemd/system/kp-web-*.service", "/etc/systemd/system/kp-pgadmin.service",
	webConfRoot, webKeyFile,
	"/etc/kitepanel/apps", "/etc/kitepanel/tools",
	"/etc/ssh/sshd_config.d/00-kitepanel.conf", "/etc/ssh/sshd_config.d/zz-kitepanel-sftp.conf",
	"/etc/fail2ban/jail.d/kitepanel.local",
	"/etc/pure-ftpd/conf", "/etc/pure-ftpd/pureftpd.passwd", "/etc/pure-ftpd/pureftpd.pdb", "/etc/ssl/private/pure-ftpd.pem",
	"/etc/ufw/user.rules", "/etc/ufw/user6.rules",
}

// fullSystemGlobs are distro configs saved for reference; restoring them across versions is unsafe.
var fullSystemGlobs = []string{
	"/etc/nginx/nginx.conf", "/etc/php/*/fpm/php.ini", "/etc/php/*/cli/php.ini", "/etc/php/*/fpm/php-fpm.conf",
	"/etc/mysql", "/etc/postgresql", "/etc/redis/redis.conf", "/etc/apache2", "/etc/caddy", "/etc/memcached.conf",
	"/etc/fail2ban/jail.local", "/etc/fail2ban/fail2ban.local", "/etc/supervisor", "/etc/docker/daemon.json",
}

type fullManifest struct {
	Format    int                   `json:"format"`
	Created   int64                 `json:"created"`
	Hostname  string                `json:"hostname"`
	Sites     []spec.FullSite       `json:"sites"`
	Databases []spec.FullDB         `json:"databases"`
	DBUsers   []dbUser              `json:"db_users"`
	Panel     string                `json:"panel,omitempty"`
	Logins    map[string][]ftpLogin `json:"logins,omitempty"` // SFTP/FTP logins by domain
	Apps      []fullApp             `json:"apps,omitempty"`   // App Store software installed at backup time
	Configs   []string              `json:"configs"`
	Warnings  []string              `json:"warnings,omitempty"`
}

// dbUser keeps a database login so it can be recreated with the same password.
type dbUser struct {
	Engine string `json:"engine"`
	User   string `json:"user"`
	Plugin string `json:"plugin,omitempty"` // mysql auth plugin
	Hash   string `json:"hash"`             // mysql: hex of authentication_string; postgres: rolpassword
}

func fullDir(base string) string { return filepath.Join(base, "full", spec.FullBackupName) }

// FullBackup writes BackupRoot/full/server/server_<ts>.tar and returns {"file","size","warnings"}.
func (e *Executor) FullBackup(ctx context.Context, j spec.FullBackupJob) (json.RawMessage, error) {
	if err := j.Validate(false); err != nil {
		return nil, err
	}
	base := e.backupBase()
	dir := fullDir(base)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	_ = os.Chmod(base, 0o700)
	ts := time.Now().Format("20060102-150405")
	stage, err := os.MkdirTemp(base, ".full-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(stage)
	host, _ := os.Hostname()
	m := fullManifest{Format: fullFormat, Created: time.Now().Unix(), Hostname: host, Sites: []spec.FullSite{}, Databases: []spec.FullDB{}, DBUsers: []dbUser{}, Configs: []string{}}
	warn := func(msg string) {
		m.Warnings = append(m.Warnings, msg)
		e.Log("warning: " + msg)
	}
	names := []string{"manifest.json"}

	// Configs first: they are small.
	if e.DryRun {
		e.Log("would archive configs: " + strings.Join(fullConfigGlobs, " "))
	} else {
		if paths := existingPaths(fullConfigGlobs); len(paths) > 0 {
			if err := e.tarPaths(ctx, filepath.Join(stage, "config.tar.gz"), paths); err != nil {
				warn("configs: " + err.Error())
			} else {
				m.Configs = paths
				names = append(names, "config.tar.gz")
			}
		}
		if paths := existingPaths(fullSystemGlobs); len(paths) > 0 {
			if err := e.tarPaths(ctx, filepath.Join(stage, "system-config.tar.gz"), paths); err != nil {
				warn("system configs: " + err.Error())
			} else {
				names = append(names, "system-config.tar.gz")
			}
		}
	}

	if j.PanelFile != "" {
		_ = os.MkdirAll(filepath.Join(stage, "panel"), 0o700)
		dst := filepath.Join(stage, "panel", filepath.Base(j.PanelFile))
		if err := copyRegular(j.PanelFile, dst); err != nil {
			warn("panel data: " + err.Error())
		} else {
			m.Panel = "panel/" + filepath.Base(j.PanelFile)
			names = append(names, "panel")
		}
	}

	if len(j.Databases) > 0 {
		_ = os.MkdirAll(filepath.Join(stage, "databases"), 0o700)
	}
	for _, d := range j.Databases {
		b := spec.BackupJob{Kind: "database", Engine: d.Engine, DBName: d.Name, DBUser: d.User}
		dst := filepath.Join(stage, "databases", b.Name()+backupExt(b))
		if e.DryRun {
			e.Log("would dump " + b.Name())
			_ = os.WriteFile(dst, []byte("dry-run dump\n"), 0o600)
		} else if err := e.backupDatabase(ctx, b, dst); err != nil {
			warn("database " + d.Name + ": " + err.Error())
			continue
		}
		if u, err := e.captureDBUser(ctx, d); err != nil {
			warn("database user " + d.User + ": " + err.Error())
		} else if u != nil {
			m.DBUsers = append(m.DBUsers, *u)
		}
		m.Databases = append(m.Databases, d)
	}
	if len(m.Databases) > 0 {
		names = append(names, "databases")
	}

	if len(j.Sites) > 0 {
		_ = os.MkdirAll(filepath.Join(stage, "sites"), 0o700)
	}
	hasData := false
	for _, s := range j.Sites {
		dst := filepath.Join(stage, "sites", s.Domain+".tar.gz")
		if e.DryRun {
			e.Log("would archive " + spec.SiteBase(s.Domain))
			_ = os.WriteFile(dst, []byte("dry-run site\n"), 0o600)
		} else if err := e.tarSite(ctx, spec.SiteBase(s.Domain), dst); err != nil {
			warn("website " + s.Domain + ": " + err.Error())
			continue
		}
		m.Sites = append(m.Sites, s)
		// A flat website's home folder (SSH keys, git and tool settings) lives outside it.
		if data := spec.SiteDataDir(s.Domain, s.Flat); data != spec.SiteBase(s.Domain) && fileExists(data) && !e.DryRun {
			_ = os.MkdirAll(filepath.Join(stage, "sitedata"), 0o700)
			if err := e.tarDir(ctx, data, filepath.Join(stage, "sitedata", s.Domain+".tar.gz"), "./tmp", "./logs"); err != nil {
				warn("website " + s.Domain + " home folder: " + err.Error())
			} else {
				hasData = true
			}
		}
		if l := captureLogins(s.Domain); len(l) > 0 {
			if m.Logins == nil {
				m.Logins = map[string][]ftpLogin{}
			}
			m.Logins[s.Domain] = l
		}
	}
	if len(m.Sites) > 0 {
		names = append(names, "sites")
	}
	if hasData {
		names = append(names, "sitedata")
	}
	m.Apps = backupApps(ctx)

	mb, _ := json.MarshalIndent(m, "", "  ")
	if err := os.WriteFile(filepath.Join(stage, "manifest.json"), mb, 0o600); err != nil {
		return nil, err
	}
	name := spec.FullBackupName + "_" + ts + ".tar"
	final := filepath.Join(dir, name)
	part := final + ".part"
	// The manifest goes first so a restore can plan before reading the big parts.
	args := append([]string{"--create", "--file", part, "-C", stage}, names...)
	e.Log("$ tar " + strings.Join(args, " "))
	if out, err := exec.CommandContext(ctx, "tar", args...).CombinedOutput(); err != nil {
		e.logOutput(string(out))
		_ = os.Remove(part)
		return nil, errors.New("could not write the backup archive")
	}
	if err := os.Chmod(part, 0o600); err != nil {
		return nil, err
	}
	if err := os.Rename(part, final); err != nil {
		return nil, err
	}
	var size int64
	if fi, err := os.Stat(final); err == nil {
		size = fi.Size()
	}
	e.Log(fmt.Sprintf("full backup %s (%d bytes, %d websites, %d databases)", final, size, len(m.Sites), len(m.Databases)))
	if j.Keep > 0 {
		e.pruneBackups(dir, spec.FullBackupName, j.Keep)
	}
	if err := e.uploadOffsite(ctx, j.Remote, "full", spec.FullBackupName, final); err != nil {
		return nil, offsiteErr(err)
	}
	out, _ := json.Marshal(map[string]any{"file": name, "size": size, "warnings": m.Warnings, "offsite": j.Remote != nil})
	return out, nil
}

func existingPaths(globs []string) []string {
	var out []string
	for _, g := range globs {
		m, _ := filepath.Glob(g)
		for _, p := range m {
			if _, err := os.Lstat(p); err == nil && !slices.Contains(out, p) {
				out = append(out, p)
			}
		}
	}
	return out
}

// tarPaths archives absolute paths relative to / (so they extract back in place).
func (e *Executor) tarPaths(ctx context.Context, dst string, paths []string) error {
	rel := make([]string, len(paths))
	for i, p := range paths {
		rel[i] = strings.TrimPrefix(p, "/")
	}
	args := append([]string{"--create", "--gzip", "--file", dst, "--warning=no-file-changed", "-C", "/"}, rel...)
	c := exec.CommandContext(ctx, "tar", args...)
	out, err := c.CombinedOutput()
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &ee) && ee.ExitCode() == 1) {
		e.logOutput(string(out))
		return errors.New("tar failed")
	}
	return os.Chmod(dst, 0o600)
}

func copyRegular(src, dst string) error {
	fi, err := os.Lstat(src)
	if err != nil || !fi.Mode().IsRegular() {
		return errors.New("file not found")
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// --- database users ---

var (
	authPluginRe = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)
	hexRe        = regexp.MustCompile(`^[0-9A-Fa-f]{0,1000}$`)
	pgHashRe     = regexp.MustCompile(`^(SCRAM-SHA-256\$[0-9]+:[A-Za-z0-9+/=]+\$[A-Za-z0-9+/=]+:[A-Za-z0-9+/=]+|md5[0-9a-f]{32})$`)
)

func sqlOut(ctx context.Context, name string, args ...string) (string, error) {
	c := exec.CommandContext(ctx, name, args...)
	var out, errb bytes.Buffer
	c.Stdout, c.Stderr = &out, &errb
	if err := c.Run(); err != nil {
		return "", errors.New(strings.TrimSpace(errb.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// mysqlCLI is the MySQL/MariaDB client, or "" when none is installed. MariaDB 11 ships only
// "mariadb" unless its compatibility symlinks are installed.
func mysqlCLI() string {
	for _, c := range []string{"mysql", "mariadb"} {
		if haveCmd(c) {
			return c
		}
	}
	return ""
}

// mysqlDumpCLI is mysqldump or its MariaDB name.
func mysqlDumpCLI() string {
	if haveCmd("mysqldump") {
		return "mysqldump"
	}
	return "mariadb-dump"
}

// captureDBUser reads a database login's password hash (never the password).
func (e *Executor) captureDBUser(ctx context.Context, d spec.FullDB) (*dbUser, error) {
	if e.DryRun {
		return &dbUser{Engine: d.Engine, User: d.User}, nil
	}
	if d.Engine == "mysql" {
		// Identifiers are validated by spec (no quotes).
		out, err := sqlOut(ctx, mysqlCLI(), "--protocol=socket", "-uroot", "-N", "-B", "-e",
			fmt.Sprintf("SELECT plugin, HEX(authentication_string) FROM mysql.user WHERE user='%s' AND host='localhost'", d.User))
		if err != nil || out == "" {
			return nil, errors.New("not found")
		}
		f := strings.Fields(strings.SplitN(out, "\n", 2)[0])
		if len(f) != 2 || !authPluginRe.MatchString(f[0]) || !hexRe.MatchString(f[1]) {
			return nil, errors.New("unexpected format")
		}
		return &dbUser{Engine: "mysql", User: d.User, Plugin: f[0], Hash: f[1]}, nil
	}
	out, err := sqlOut(ctx, "runuser", "-u", "postgres", "--", "psql", "-At", "-c",
		fmt.Sprintf("SELECT rolpassword FROM pg_authid WHERE rolname='%s'", d.User))
	if err != nil || !pgHashRe.MatchString(out) {
		return nil, errors.New("not found")
	}
	return &dbUser{Engine: "postgresql", User: d.User, Hash: out}, nil
}

// ensureDatabase recreates a missing database and its user (same password hash) before an import.
func (e *Executor) ensureDatabase(ctx context.Context, d spec.FullDB, users []dbUser) error {
	var u *dbUser
	for i := range users {
		if users[i].Engine == d.Engine && users[i].User == d.User {
			u = &users[i]
		}
	}
	if d.Engine == "mysql" {
		var sql []string
		if u != nil && u.Hash != "" && authPluginRe.MatchString(u.Plugin) && hexRe.MatchString(u.Hash) {
			ver, _ := sqlOut(ctx, mysqlCLI(), "--version")
			if strings.Contains(ver, "MariaDB") {
				raw, _ := hex.DecodeString(u.Hash)
				if !regexp.MustCompile(`^[A-Za-z0-9*+/=.$_-]{1,300}$`).Match(raw) {
					return errors.New("unsupported password hash for " + d.User)
				}
				sql = append(sql, fmt.Sprintf("CREATE USER IF NOT EXISTS '%s'@'localhost' IDENTIFIED VIA %s USING '%s';", d.User, u.Plugin, raw))
			} else {
				sql = append(sql, fmt.Sprintf("CREATE USER IF NOT EXISTS '%s'@'localhost' IDENTIFIED WITH %s AS 0x%s;", d.User, u.Plugin, u.Hash))
			}
		}
		sql = append(sql,
			fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;", d.Name),
			mysqlGrant(d.Name, d.User), "FLUSH PRIVILEGES;")
		return e.sqlExec(ctx, mysqlCLI(), []string{"--protocol=socket", "-uroot"}, sql)
	}
	psql := []string{"-u", "postgres", "--", "psql", "-v", "ON_ERROR_STOP=1", "-q"}
	if e.DryRun {
		return nil
	}
	if out, _ := sqlOut(ctx, "runuser", "-u", "postgres", "--", "psql", "-At", "-c", fmt.Sprintf("SELECT 1 FROM pg_roles WHERE rolname='%s'", d.User)); out != "1" {
		if u == nil || !pgHashRe.MatchString(u.Hash) {
			return errors.New("the user " + d.User + " is missing and its password was not in the backup")
		}
		if err := e.sqlExec(ctx, "runuser", psql, []string{fmt.Sprintf(`CREATE ROLE "%s" LOGIN PASSWORD '%s';`, d.User, u.Hash)}); err != nil {
			return err
		}
	}
	if out, _ := sqlOut(ctx, "runuser", "-u", "postgres", "--", "psql", "-At", "-c", fmt.Sprintf("SELECT 1 FROM pg_database WHERE datname='%s'", d.Name)); out != "1" {
		return e.sqlExec(ctx, "runuser", psql, []string{
			fmt.Sprintf(`CREATE DATABASE "%s" OWNER "%s" ENCODING 'UTF8';`, d.Name, d.User),
			fmt.Sprintf(`REVOKE ALL ON DATABASE "%s" FROM PUBLIC;`, d.Name)})
	}
	return nil
}

// --- restore ---

// FullRestore restores the chosen parts of a full backup and returns {"restored","warnings"}.
func (e *Executor) FullRestore(ctx context.Context, j spec.FullBackupJob) (json.RawMessage, error) {
	if err := j.Validate(true); err != nil {
		return nil, err
	}
	p := filepath.Join(fullDir(e.backupBase()), j.File)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, errors.New("backup file not found")
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	want := func(part string) bool { return slices.Contains(j.Parts, part) }
	var restored, warnings []string
	var sites []spec.FullSite // restored, with the panel rows
	sftpRestored := false
	var dbs []spec.FullDB
	warn := func(msg string) {
		warnings = append(warnings, msg)
		e.Log("warning: " + msg)
	}

	tr := tar.NewReader(f)
	var m *fullManifest
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, errors.New("the backup archive is damaged")
		}
		name := path.Clean(strings.TrimPrefix(h.Name, "./"))
		if h.Typeflag != tar.TypeReg {
			continue
		}
		if name == "manifest.json" {
			m = &fullManifest{}
			if err := json.NewDecoder(io.LimitReader(tr, 32<<20)).Decode(m); err != nil || m.Format != fullFormat {
				return nil, errors.New("this is not a KitePanel full backup")
			}
			// Software first, so configs, databases and websites find what they need.
			e.installMissingApps(ctx, m.Apps, warn)
			if want("sites") || want("configs") {
				// PHP pools and app units need the website users.
				for _, s := range m.Sites {
					if !spec.ValidSysUser(s.User) || !spec.ValidDomain(s.Domain) {
						return nil, errors.New("invalid website in manifest")
					}
					if err := e.ensureSiteUser(ctx, s.User, spec.SiteDataDir(s.Domain, s.Flat), nginxUser()); err != nil {
						warn("user " + s.User + ": " + err.Error())
					}
				}
			}
			continue
		}
		if m == nil {
			return nil, errors.New("this is not a KitePanel full backup (no manifest first)")
		}
		switch {
		case name == "config.tar.gz" && want("configs"):
			if err := e.restoreConfigs(ctx, tr); err != nil {
				warn("configs: " + err.Error())
			} else {
				restored = append(restored, "configs")
			}
		case strings.HasPrefix(name, "databases/") && want("databases"):
			d, ok := manifestDB(m, strings.TrimPrefix(name, "databases/"))
			if !ok {
				warn("skipped unknown file " + name)
				continue
			}
			if err := e.ensureDatabase(ctx, d, m.DBUsers); err != nil {
				warn("database " + d.Name + ": " + err.Error())
				continue
			}
			if e.DryRun {
				e.Log("would import " + d.Name)
			} else if err := e.restoreDatabaseFrom(ctx, spec.BackupJob{Kind: "database", Engine: d.Engine, DBName: d.Name, DBUser: d.User}, tr, name); err != nil {
				warn("database " + d.Name + ": " + err.Error())
				continue
			}
			restored = append(restored, "database "+d.Name)
			dbs = append(dbs, d)
		case strings.HasPrefix(name, "sitedata/") && want("sites"):
			domain := strings.TrimSuffix(strings.TrimPrefix(name, "sitedata/"), ".tar.gz")
			s, ok := manifestSite(m, domain)
			if !ok || !slices.ContainsFunc(sites, func(x spec.FullSite) bool { return x.Domain == domain }) {
				continue // only for websites restored above
			}
			if err := e.restoreSiteData(ctx, s, tr); err != nil {
				warn("website " + domain + " home folder: " + err.Error())
			}
		case strings.HasPrefix(name, "sites/") && want("sites"):
			domain := strings.TrimSuffix(strings.TrimPrefix(name, "sites/"), ".tar.gz")
			s, ok := manifestSite(m, domain)
			if !ok {
				warn("skipped unknown file " + name)
				continue
			}
			if err := e.restoreFullSite(ctx, s, tr); err != nil {
				warn("website " + domain + ": " + err.Error())
				continue
			}
			restored = append(restored, "website "+domain)
			sites = append(sites, s)
			if sftp, err := e.restoreLogins(ctx, s, m.Logins[domain]); err != nil {
				warn("website " + domain + " logins: " + err.Error())
			} else if sftp {
				sftpRestored = true
			}
		}
	}
	if m == nil {
		return nil, errors.New("this is not a KitePanel full backup")
	}
	if sftpRestored {
		if err := e.syncSFTPFromSystem(ctx); err != nil {
			warn("SFTP config: " + err.Error())
		}
	}
	if want("configs") || want("sites") {
		e.reloadAfterRestore(ctx, &warnings)
	}
	if m.Panel != "" {
		e.Log("panel data is inside the archive (" + m.Panel + "): restore it with `kitepanel restore " + p + "`")
	}
	out, _ := json.Marshal(map[string]any{"restored": restored, "warnings": warnings, "sites": sites, "databases": dbs})
	return out, nil
}

func manifestDB(m *fullManifest, file string) (spec.FullDB, bool) {
	for _, d := range m.Databases {
		b := spec.BackupJob{Kind: "database", Engine: d.Engine, DBName: d.Name}
		if file == b.Name()+backupExt(b) {
			db := spec.Database{Engine: d.Engine, Name: d.Name, User: d.User}
			return d, db.Validate(false) == nil
		}
	}
	return spec.FullDB{}, false
}

func manifestSite(m *fullManifest, domain string) (spec.FullSite, bool) {
	for _, s := range m.Sites {
		if s.Domain == domain {
			return s, spec.ValidDomain(s.Domain) && spec.ValidSysUser(s.User)
		}
	}
	return spec.FullSite{}, false
}

func (e *Executor) restoreFullSite(ctx context.Context, s spec.FullSite, r io.Reader) error {
	if e.DryRun {
		e.Log("would restore " + spec.SiteBase(s.Domain))
		return nil
	}
	if err := e.ensureSiteDirs(spec.Site{Domain: s.Domain, User: s.User, Type: "proxy", Flat: s.Flat}, SitePathsFor(spec.Site{Domain: s.Domain, Flat: s.Flat})); err != nil {
		return err
	}
	return e.restoreSiteFiles(ctx, s.User, spec.SiteBase(s.Domain), r)
}

// restoreDatabaseFrom imports a dump read from r.
func (e *Executor) restoreDatabaseFrom(ctx context.Context, b spec.BackupJob, r io.Reader, label string) error {
	var c *exec.Cmd
	if b.Engine == "mysql" {
		gz, err := gzip.NewReader(r)
		if err != nil {
			return errors.New("the dump is not a valid gzip file")
		}
		c = mysqlImport(ctx, b.DBName, gz)
	} else {
		c = exec.CommandContext(ctx, "runuser", "-u", "postgres", "--", "pg_restore", "--clean", "--if-exists", "--no-owner",
			"--no-privileges", "--role="+b.DBUser, "--single-transaction", "-d", b.DBName)
		c.Stdin = r
	}
	e.Log("$ " + strings.Join(c.Args, " ") + " < " + label)
	var out bytes.Buffer
	c.Stdout, c.Stderr = &out, &out
	err := c.Run()
	e.logOutput(out.String())
	if err != nil {
		return errors.New("import failed; see the log above")
	}
	return nil
}

// configAllowed reports whether a member of config.tar.gz may be written: only paths
// KitePanel manages, and symlinks only inside /etc/letsencrypt (live/ -> archive/).
func configAllowed(h *tar.Header) bool {
	name := path.Clean(strings.TrimPrefix(h.Name, "./"))
	if strings.HasPrefix(name, "/") || name == ".." || strings.HasPrefix(name, "../") {
		return false
	}
	ok := false
	for _, g := range fullConfigGlobs {
		g = strings.TrimPrefix(g, "/")
		if m, _ := path.Match(g, name); m || strings.HasPrefix(name, g+"/") {
			ok = true
			break
		}
		// a directory matched by a glob, e.g. etc/nginx/kitepanel/waf/x.conf
		if parts := strings.Split(name, "/"); len(parts) > 1 {
			for i := 1; i < len(parts); i++ {
				if m, _ := path.Match(g, strings.Join(parts[:i], "/")); m {
					ok = true
				}
			}
		}
	}
	if !ok {
		return false
	}
	switch h.Typeflag {
	case tar.TypeReg, tar.TypeDir:
		return true
	case tar.TypeSymlink:
		if !strings.HasPrefix(name, "etc/letsencrypt/") || path.IsAbs(h.Linkname) {
			return false
		}
		return strings.HasPrefix(path.Join(path.Dir(name), h.Linkname), "etc/letsencrypt/")
	}
	return false
}

// restoreConfigs checks every member of config.tar.gz, then extracts it over /.
func (e *Executor) restoreConfigs(ctx context.Context, r io.Reader) error {
	tmp, err := os.CreateTemp(e.backupBase(), ".config-")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if _, err := io.Copy(tmp, io.LimitReader(r, 2<<30)); err != nil {
		return err
	}
	if _, err := tmp.Seek(0, 0); err != nil {
		return err
	}
	gz, err := gzip.NewReader(tmp)
	if err != nil {
		return errors.New("damaged config archive")
	}
	tr := tar.NewReader(gz)
	n := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errors.New("damaged config archive")
		}
		if !configAllowed(h) {
			return fmt.Errorf("refusing %q: not a file KitePanel manages", h.Name)
		}
		n++
	}
	if e.DryRun {
		e.Log(fmt.Sprintf("would restore %d config entries", n))
		return nil
	}
	args := []string{"--extract", "--gzip", "--file", tmp.Name(), "-C", "/"}
	if fileExists(webKeyFile) { // websites that are already here use it
		args = append(args, "--exclude="+strings.TrimPrefix(webKeyFile, "/"))
	}
	err = e.cmd(ctx, "tar", args...)
	fixConfigModes(appConfDir, "/etc/systemd/system", cronFile) // backups of older versions
	return err
}

// reloadAfterRestore tests and reloads what the restored configs affect.
func (e *Executor) reloadAfterRestore(ctx context.Context, warnings *[]string) {
	try := func(test, apply []string) {
		if !haveCmd(test[0]) && !e.DryRun {
			return
		}
		if err := e.cmd(ctx, test[0], test[1:]...); err != nil {
			*warnings = append(*warnings, strings.Join(test, " ")+" failed: fix the config, then run Repair")
			return
		}
		_ = e.cmd(ctx, apply[0], apply[1:]...)
	}
	_ = e.cmd(ctx, "systemctl", "daemon-reload")
	try([]string{"nginx", "-t"}, []string{"systemctl", "reload-or-restart", "nginx"})
	pools, _ := filepath.Glob("/etc/php/*/fpm/pool.d/kp-*.conf")
	seen := map[string]bool{}
	for _, p := range pools {
		v := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(p))))
		if !seen[v] {
			seen[v] = true
			try([]string{"php-fpm" + v, "-t"}, []string{"systemctl", "reload-or-restart", "php" + v + "-fpm"})
		}
	}
	if fileExists(sshDropIn) || fileExists(sftpDropIn) {
		try([]string{"sshd", "-t"}, []string{"systemctl", "reload", "ssh"})
	}
	if fileExists(jailConfig) && haveCmd("fail2ban-client") {
		_ = e.cmd(ctx, "fail2ban-client", "reload")
	}
	units, _ := filepath.Glob("/etc/systemd/system/kp-app-*.service")
	webs, _ := filepath.Glob(webUnitPath("*"))
	for _, u := range append(units, webs...) {
		_ = e.cmd(ctx, "systemctl", "enable", "--now", filepath.Base(u))
	}
}
