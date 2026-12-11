// Package spec defines the payloads for website, database and cron actions together with
// their validation. Controller and agent both validate with these same rules, so the agent
// (which runs as root) never trusts the controller blindly.
package spec

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kitepanel/kitepanel/internal/catalog"
)

// Agent actions beyond the App Store ("app.*").
const (
	ActionSiteApply  = "site.apply"
	ActionSiteSSL    = "site.ssl"
	ActionSiteDelete = "site.delete"
	ActionSiteApp    = "site.app"   // start | stop | restart an app website
	ActionSiteBuild  = "site.build" // run an app website's build command
	ActionDBCreate   = "db.create"
	ActionDBDelete   = "db.delete"
	ActionDBPassword = "db.password"
	ActionCronSync   = "cron.sync"
	ActionCronRun    = "cron.run"
	ActionAppConfig  = "app.config"
	ActionService    = "service.control"
	ActionAppFile    = "app.file"
	ActionDBTools    = "dbtools.sync"
	ActionFTP        = "ftp.account"
	ActionFTPServer  = "ftp.server"
	ActionBackup     = "backup.run"
	ActionRestore    = "backup.restore"
	ActionCompress   = "files.compress"
	ActionExtract    = "files.extract"
	ActionDocker     = "docker.job"
)

// Filesystem layout on the managed host.
const (
	WebRoot     = "/www/wwwroot"
	SiteLogRoot = "/var/log/kitepanel/sites"
	CronLogRoot = "/var/log/kitepanel/cron"
	ACMERoot    = "/var/lib/kite-agent/acme" // outside the panel data dir (0750): nginx must read it
)

var (
	labelRe   = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	tldRe     = regexp.MustCompile(`^[a-z]{2,63}$|^xn--[a-z0-9-]{2,59}$`)
	identRe   = regexp.MustCompile(`^[a-z][a-z0-9_]{1,31}$`)
	passRe    = regexp.MustCompile(`^[A-Za-z0-9!@#%^*_+=.,:~-]{12,64}$`)
	proxyRe   = regexp.MustCompile(`^http://(127\.0\.0\.1|localhost|\[::1\]):([0-9]{2,5})(/[A-Za-z0-9._~/-]*)?$`)
	cronFldRe = regexp.MustCompile(`^[0-9*,/-]+$`)
)

// NormalizeDomain lower-cases and trims a domain, dropping a trailing dot.
func NormalizeDomain(d string) string {
	return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(d)), ".")
}

// ValidDomain accepts fully qualified hostnames (at least one dot, LDH labels, IDN as punycode).
func ValidDomain(d string) bool {
	if len(d) < 3 || len(d) > 253 {
		return false
	}
	labels := strings.Split(d, ".")
	if len(labels) < 2 {
		return false
	}
	for _, l := range labels {
		if !labelRe.MatchString(l) {
			return false
		}
	}
	return tldRe.MatchString(labels[len(labels)-1])
}

// Website

type Site struct {
	ID         string   `json:"id"`
	User       string   `json:"user"` // Linux user (kp…)
	Domain     string   `json:"domain"`
	Aliases    []string `json:"aliases"`
	Type       string   `json:"type"`   // php | static | proxy | node | python | go
	Preset     string   `json:"preset"` // default | laravel | wordpress
	PHPVersion string   `json:"php_version"`
	ProxyURL   string   `json:"proxy_url"`
	// App websites (node, python, go): a systemd service running as the site user behind Nginx.
	RuntimeVersion string            `json:"runtime_version,omitempty"`
	AppPort        int               `json:"app_port,omitempty"`
	AppCommand     string            `json:"app_command,omitempty"`
	AppBuild       string            `json:"app_build,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	SSL            bool              `json:"ssl"`
	ForceHTTPS     bool              `json:"force_https"`
	Enabled        bool              `json:"enabled"`
	UploadMB       int               `json:"upload_mb"`
	Email          string            `json:"email,omitempty"`    // Let's Encrypt account (site.ssl)
	Wildcard       bool              `json:"wildcard,omitempty"` // also serve and certify *.domain
	DNS            *DNSAuth          `json:"dns,omitempty"`      // DNS-01 challenge (site.ssl only)
	// Pages for errors nginx itself produces: panel (neutral default), custom or off.
	ErrorPages string            `json:"error_pages,omitempty"`
	ErrorHTML  map[string]string `json:"error_html,omitempty"` // custom: status code -> HTML
	// DocRoot is the folder served, relative to the website folder (default "public").
	DocRoot string `json:"doc_root,omitempty"`
	// NginxConf replaces the generated nginx config when set (edited by an admin).
	NginxConf string `json:"nginx_conf,omitempty"`
	// Flat websites keep their files in the website folder itself (no public/, app/, logs/,
	// tmp/); the panel's data lives in the hidden .kp folder.
	Flat bool `json:"flat,omitempty"`
	// DockerAccess puts the website user in the docker group, so its terminal can run docker.
	// Docker access is root access to the server: off by default, set by Docker admins.
	DockerAccess bool `json:"docker_access,omitempty"`
	// StarterPage writes a sample page or app into a new website (creation only).
	StarterPage bool `json:"starter_page,omitempty"`
}

// SiteDataDir holds a website's logs/ and tmp/ (PHP sessions, uploads) and app caches:
// outside the website folder for flat websites, so that folder stays as the user left it.
func SiteDataDir(domain string, flat bool) string {
	if flat {
		return SiteDataRoot + "/" + domain
	}
	return SiteBase(domain)
}

// SiteDataRoot holds the data folders of flat websites (0711 root: no listing).
const SiteDataRoot = "/www/sitedata"

// FlatDataDir is where 0.11.0-0.11.1 kept a flat website's data, inside its folder.
const FlatDataDir = ".kp"

// DNSAuth lets certbot prove domain ownership through the DNS provider's API.
type DNSAuth struct {
	Provider string `json:"provider"`
	Token    string `json:"token"`
}

// DNSProviders maps a provider to its certbot plugin (Debian/Ubuntu package python3-certbot-dns-<id>).
var DNSProviders = map[string]string{"cloudflare": "Cloudflare", "digitalocean": "DigitalOcean"}

var dnsTokenRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{20,200}$`)

func (d DNSAuth) Validate() error {
	if DNSProviders[d.Provider] == "" {
		return errors.New("unsupported DNS provider")
	}
	if !dnsTokenRe.MatchString(d.Token) {
		return errors.New("the API token looks invalid")
	}
	return nil
}

var PHPVersions = []string{"8.6", "8.5", "8.4", "8.3", "8.2", "8.1", "8.0"}

func (s *Site) Normalize() {
	s.Domain = NormalizeDomain(s.Domain)
	seen := map[string]bool{s.Domain: true}
	out := []string{}
	for _, a := range s.Aliases {
		a = NormalizeDomain(a)
		if a != "" && !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	s.Aliases = out
	if s.Preset == "" {
		s.Preset = "default"
	}
	if s.Type != "php" {
		s.PHPVersion = ""
	}
	if s.IsApp() {
		s.ProxyURL = "http://127.0.0.1:" + strconv.Itoa(s.AppPort)
		s.AppCommand = strings.TrimSpace(s.AppCommand)
		s.AppBuild = strings.TrimSpace(s.AppBuild)
	} else if s.IsCompose() {
		// The containers publish AppPort on 127.0.0.1; their settings live in the compose file.
		s.ProxyURL = "http://127.0.0.1:" + strconv.Itoa(s.AppPort)
		s.RuntimeVersion, s.AppCommand, s.AppBuild, s.Env = "", "", "", nil
	} else {
		s.RuntimeVersion, s.AppPort, s.AppCommand, s.AppBuild, s.Env = "", 0, "", "", nil
		if s.Type != "proxy" {
			s.ProxyURL = ""
		}
	}
	if !s.SSL {
		s.ForceHTTPS = false
	}
	if s.ErrorPages == "" {
		s.ErrorPages = ErrorPagesPanel
	}
	s.DocRoot = strings.Trim(strings.TrimSpace(s.DocRoot), "/")
	if s.DocRoot == "" {
		s.DocRoot = DefaultDocRoot
	}
	if s.ErrorPages != ErrorPagesCustom {
		s.ErrorHTML = nil
	}
	for k, v := range s.ErrorHTML {
		if strings.TrimSpace(v) == "" {
			delete(s.ErrorHTML, k) // empty: the default page is used
		}
	}
}

func (s *Site) Validate() error {
	if !ValidID(s.ID) {
		return errors.New("invalid site id")
	}
	if err := validErrorPages(s.ErrorPages, s.ErrorHTML); err != nil {
		return err
	}
	if err := ValidDocRoot(s.DocRoot); err != nil {
		return err
	}
	if s.DocRoot == "." && !s.Flat {
		// Older websites keep logs/ and tmp/ (PHP sessions) in the website folder.
		return errors.New("this website keeps logs and tmp in its folder: choose a folder such as public")
	}
	if s.Flat && (s.DocRoot == FlatDataDir || strings.HasPrefix(s.DocRoot, FlatDataDir+"/")) {
		return errors.New("document root cannot be the logs or tmp folder")
	}
	if len(s.NginxConf) > MaxNginxConf || !utf8.ValidString(s.NginxConf) || strings.ContainsRune(s.NginxConf, 0) {
		return errors.New("the nginx config must be UTF-8 text of at most 64 KB")
	}
	if !ValidSysUser(s.User) {
		return errors.New("invalid website user")
	}
	if !ValidDomain(s.Domain) {
		return errors.New("invalid domain")
	}
	if len(s.Aliases) > 20 {
		return errors.New("at most 20 aliases")
	}
	for _, a := range s.Aliases {
		if !ValidDomain(a) {
			return fmt.Errorf("invalid alias %q", a)
		}
	}
	if s.DNS != nil {
		if err := s.DNS.Validate(); err != nil {
			return err
		}
	}
	switch s.Type {
	case "php":
		if !slices.Contains(PHPVersions, s.PHPVersion) {
			return errors.New("choose an installed PHP version")
		}
	case "static":
	case "proxy":
		m := proxyRe.FindStringSubmatch(s.ProxyURL)
		if m == nil {
			return errors.New("proxy target must be http://127.0.0.1:PORT (local app)")
		}
		if p, _ := strconv.Atoi(m[2]); p < 1 || p > 65535 {
			return errors.New("invalid proxy port")
		}
	case "node", "python", "go":
		if err := s.validateApp(); err != nil {
			return err
		}
	case "compose":
		if s.AppPort < 1024 || s.AppPort > 65535 {
			return errors.New("app port must be 1024-65535")
		}
	default:
		return errors.New("type must be php, static, proxy, node, python, go or compose")
	}
	if !slices.Contains([]string{"default", "laravel", "wordpress"}, s.Preset) {
		return errors.New("invalid preset")
	}
	if s.UploadMB < 1 || s.UploadMB > 4096 {
		return errors.New("upload limit must be 1-4096 MB")
	}
	if s.Email != "" {
		if a, err := mail.ParseAddress(s.Email); err != nil || a.Address != s.Email {
			return errors.New("invalid email")
		}
	}
	return nil
}

// RuntimeApp maps a website type to the App Store runtime it needs.
var RuntimeApp = map[string]string{"node": "nodejs", "python": "python", "go": "go"}

// RuntimeKinds are the App Store runtimes a shell can be pinned to, in PATH order.
var RuntimeKinds = []string{"php", "nodejs", "python", "go"}

// Runtimes maps a runtime (RuntimeKinds) to the version terminals and cron jobs use.
type Runtimes map[string]string

func (r Runtimes) Validate() error {
	for k, v := range r {
		if !slices.Contains(RuntimeKinds, k) || !slices.Contains(catalog.Default.App(k).Versions, v) {
			return errors.New("invalid runtime version")
		}
	}
	return nil
}

// Runtimes returns defaults with the website's own runtime version in place of the default.
func (s *Site) Runtimes(defaults Runtimes) Runtimes {
	out := Runtimes{}
	for k, v := range defaults {
		out[k] = v
	}
	switch {
	case s.Type == "php" && s.PHPVersion != "":
		out["php"] = s.PHPVersion
	case s.IsApp() && s.RuntimeVersion != "":
		out[RuntimeApp[s.Type]] = s.RuntimeVersion
	}
	return out
}

// IsApp reports whether the site runs its own process (Node.js, Python, Go).
func (s *Site) IsApp() bool { return RuntimeApp[s.Type] != "" }

// IsCompose reports whether the site runs the Docker Compose project in its folder.
func (s *Site) IsCompose() bool { return s.Type == "compose" }

// ComposeProject is the Compose project name of a website ("." is not allowed, "_" never
// occurs in a domain, so names cannot collide).
func ComposeProject(domain string) string {
	return "kp_" + strings.ReplaceAll(NormalizeDomain(domain), ".", "_")
}

var envKeyRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// ReservedEnv are set by KitePanel for every app.
var ReservedEnv = map[string]bool{"PORT": true, "HOST": true, "HOME": true, "PATH": true, "USER": true}

// loaderEnv names variables that make the dynamic loader or libc load other code.
func loaderEnv(k string) bool {
	return strings.HasPrefix(k, "LD_") || k == "GCONV_PATH" || k == "GLIBC_TUNABLES"
}

func (s *Site) validateApp() error {
	if !slices.Contains(catalog.Default.App(RuntimeApp[s.Type]).Versions, s.RuntimeVersion) {
		return errors.New("choose an installed runtime version")
	}
	if s.AppPort < 1024 || s.AppPort > 65535 {
		return errors.New("app port must be 1024-65535")
	}
	if !ValidCommand(s.AppCommand) {
		return errors.New("start command is required: one line, max 1000 characters")
	}
	if s.AppBuild != "" && !ValidCommand(s.AppBuild) {
		return errors.New("build command must be one line, max 1000 characters")
	}
	if len(s.Env) > 50 {
		return errors.New("at most 50 environment variables")
	}
	for k, v := range s.Env {
		if !envKeyRe.MatchString(k) {
			return fmt.Errorf("invalid environment variable name %q", k)
		}
		if ReservedEnv[k] {
			return fmt.Errorf("%s is set by KitePanel", k)
		}
		if loaderEnv(k) {
			return fmt.Errorf("%s is not allowed: it changes how programs are loaded", k)
		}
		if len(v) > 4096 || strings.ContainsAny(v, "\n\r\x00") {
			return fmt.Errorf("%s: value must be one line, max 4096 characters", k)
		}
	}
	return nil
}

// AppAction is the payload of site.app.
type AppAction struct {
	Site Site   `json:"site"`
	Op   string `json:"op"` // start | stop | restart (compose: start builds and recreates)
}

func (a *AppAction) Validate() error {
	if !slices.Contains([]string{"start", "stop", "restart"}, a.Op) {
		return errors.New("invalid operation")
	}
	a.Site.Normalize()
	if err := a.Site.Validate(); err != nil {
		return err
	}
	if !a.Site.IsApp() && !a.Site.IsCompose() {
		return errors.New("this website does not run an app")
	}
	return nil
}

// Names returns the primary domain followed by aliases.
func (s *Site) Names() []string {
	n := append([]string{s.Domain}, s.Aliases...)
	if s.Wildcard {
		n = append(n, "*."+s.Domain)
	}
	return n
}

var (
	idRe      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	sysUserRe = regexp.MustCompile(`^kp[0-9a-f]{1,12}$`)
)

// ValidID checks a record id (UUID).
func ValidID(s string) bool { return idRe.MatchString(s) }

// ValidSysUser checks a website's Linux user name (kp + digits/hex).
func ValidSysUser(s string) bool    { return sysUserRe.MatchString(s) }
func SiteBase(domain string) string { return WebRoot + "/" + domain }

// SiteDelete is the payload of site.delete.
type SiteDelete struct {
	Site        Site `json:"site"`
	DeleteFiles bool `json:"delete_files"`
}

// Database

type Database struct {
	Engine   string `json:"engine"` // mysql (MariaDB/MySQL) | postgresql
	Name     string `json:"name"`
	User     string `json:"user"`
	Password string `json:"password,omitempty"`
}

func ValidIdent(s string) bool { return identRe.MatchString(s) }

func ValidDBPassword(p string) bool { return passRe.MatchString(p) }

// Validate checks the database spec; the password is required unless needPassword is false.
func (d *Database) Validate(needPassword bool) error {
	if d.Engine != "mysql" && d.Engine != "postgresql" {
		return errors.New("engine must be mysql or postgresql")
	}
	if !ValidIdent(d.Name) || !ValidIdent(d.User) {
		return errors.New("names must be 2-32 lowercase letters, digits or _ and start with a letter")
	}
	if reserved[d.Name] || reserved[d.User] {
		return errors.New("that name is reserved")
	}
	if needPassword && !ValidDBPassword(d.Password) {
		return errors.New("password must be 12-64 characters: letters, digits and !@#%^*_+=.,:~-")
	}
	return nil
}

var reserved = map[string]bool{"mysql": true, "information_schema": true, "performance_schema": true, "sys": true,
	"root": true, "postgres": true, "template0": true, "template1": true, "admin": true, "debian-sys-maint": true}

// Cron

type Cron struct {
	ID         string `json:"id"`
	SiteID     string `json:"site_id"` // "" = system job (root)
	SiteDomain string `json:"site_domain,omitempty"`
	SiteUser   string `json:"site_user,omitempty"`
	SiteFlat   bool   `json:"site_flat,omitempty"`
	Schedule   string `json:"schedule"`
	Command    string `json:"command"`
	Enabled    bool   `json:"enabled"`
	// Runtime versions the job's PATH points to (the website's own, else the server defaults).
	Runtimes Runtimes `json:"runtimes,omitempty"`
}

var cronMacros = []string{"@reboot", "@yearly", "@annually", "@monthly", "@weekly", "@daily", "@midnight", "@hourly"}

func ValidSchedule(s string) bool {
	s = strings.TrimSpace(s)
	if slices.Contains(cronMacros, s) {
		return true
	}
	f := strings.Fields(s)
	if len(f) != 5 {
		return false
	}
	for _, x := range f {
		if len(x) > 40 || !cronFldRe.MatchString(x) {
			return false
		}
	}
	return true
}

func ValidCommand(c string) bool {
	return len(strings.TrimSpace(c)) > 0 && len(c) <= 1000 && !strings.ContainsAny(c, "\n\r\x00")
}

func (c *Cron) Validate() error {
	if !ValidID(c.ID) {
		return errors.New("invalid cron id")
	}
	if !ValidSchedule(c.Schedule) {
		return errors.New("schedule must be 5 cron fields (e.g. */5 * * * *) or @daily, @hourly, …")
	}
	if !ValidCommand(c.Command) {
		return errors.New("command must be one line, max 1000 characters")
	}
	if c.SiteID != "" && (!ValidID(c.SiteID) || !ValidDomain(c.SiteDomain) || !ValidSysUser(c.SiteUser)) {
		return errors.New("invalid website for cron")
	}
	return c.Runtimes.Validate()
}

// RunAs is the Linux user a cron job runs as.
func (c *Cron) RunAs() string {
	if c.SiteID != "" {
		return c.SiteUser
	}
	return "root"
}

// LogPath is where the job's output is appended.
func (c *Cron) LogPath() string {
	if c.SiteID != "" {
		return SiteDataDir(c.SiteDomain, c.SiteFlat) + "/logs/cron-" + c.ID + ".log"
	}
	return CronLogRoot + "/" + c.ID + ".log"
}

type CronSync struct {
	Entries []Cron `json:"entries"`
}

// Service control

type Service struct {
	App     string `json:"app"`
	Version string `json:"version"`
	Op      string `json:"op"` // start | stop | restart | reload
}

func (s *Service) Validate() error {
	if !slices.Contains([]string{"start", "stop", "restart", "reload"}, s.Op) {
		return errors.New("invalid service operation")
	}
	return nil
}

// AppConfig carries user-tuned settings for an installed app.
type AppConfig struct {
	App     string            `json:"app"`
	Version string            `json:"version"`
	Values  map[string]string `json:"values"`
}

// AppFile replaces a raw configuration file listed in the app's catalog entry.
type AppFile struct {
	App     string `json:"app"`
	Version string `json:"version"`
	Path    string `json:"path"`
	Content string `json:"content"`
}

const MaxAppFile = 1 << 20

func (f AppFile) Validate() error {
	if !strings.HasPrefix(f.Path, "/") || strings.Contains(f.Path, "..") || len(f.Content) > MaxAppFile || !utf8.ValidString(f.Content) || strings.ContainsRune(f.Content, 0) {
		return errors.New("invalid file")
	}
	return nil
}

// DBTools publishes phpMyAdmin / pgAdmin on a separate HTTPS port under a secret path.
type DBTools struct {
	Port       int    `json:"port"`
	Secret     string `json:"secret"`
	PHP        string `json:"php,omitempty"` // PHP version that runs phpMyAdmin
	PhpMyAdmin bool   `json:"phpmyadmin"`
	PgAdmin    bool   `json:"pgadmin"`
	PgEmail    string `json:"pg_email,omitempty"` // first pgAdmin login (only on first setup)
	PgPassword string `json:"pg_password,omitempty"`
}

var (
	toolSecretRe = regexp.MustCompile(`^[A-Za-z0-9]{16,40}$`)
	phpVersionRe = regexp.MustCompile(`^[0-9]\.[0-9]{1,2}$`)
	emailRe      = regexp.MustCompile(`^[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,190}\.[A-Za-z]{2,24}$`)
)

func (t DBTools) Validate() error {
	switch {
	case t.Port < 1 || t.Port > 65535 || t.Port == 22 || t.Port == 80 || t.Port == 443:
		return errors.New("choose a free port other than 22, 80 and 443")
	case !toolSecretRe.MatchString(t.Secret):
		return errors.New("invalid secret path")
	case !t.PhpMyAdmin && !t.PgAdmin:
		return errors.New("nothing to publish")
	case t.PhpMyAdmin && !phpVersionRe.MatchString(t.PHP):
		return errors.New("phpMyAdmin needs a PHP version")
	case t.PgEmail != "" && !emailRe.MatchString(t.PgEmail):
		return errors.New("invalid email address")
	case t.PgEmail != "" && (len(t.PgPassword) < 8 || len(t.PgPassword) > 128 || strings.ContainsFunc(t.PgPassword, unicode.IsControl)):
		return errors.New("the pgAdmin password needs 8–128 characters")
	}
	return nil
}

// Files

// FSScope is the file manager root chosen by the panel from the user's permissions:
// "/" for admins, or a website folder (operations then act for the site user).
type FSScope struct {
	Root  string `json:"root"`
	Owner string `json:"owner,omitempty"` // kpN for website scopes
}

func (s FSScope) Validate() error {
	if s.Root == "/" && s.Owner == "" {
		return nil
	}
	d, ok := strings.CutPrefix(s.Root, WebRoot+"/")
	if !ok || !ValidDomain(d) || !ValidSysUser(s.Owner) {
		return errors.New("invalid file scope")
	}
	return nil
}

func (s FSScope) Site() bool { return s.Owner != "" }

// FilesArchive is the payload of files.compress / files.extract.
type FilesArchive struct {
	Scope  FSScope  `json:"scope"`
	Paths  []string `json:"paths,omitempty"` // compress: item names inside Dir
	Dir    string   `json:"dir"`             // folder holding the items or the archive
	Name   string   `json:"name"`            // archive to create or extract
	Format string   `json:"format,omitempty"`
}

// Docker

// ComposeRoot holds one folder per Compose project managed by the panel.
const ComposeRoot = "/opt/kitepanel/compose"

var (
	composeNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,47}$`)
	// image[:tag][@digest] with an optional registry host; no spaces or shell characters.
	imageRefRe = regexp.MustCompile(`^[a-z0-9]+(?:[._-][a-z0-9]+)*(?::[0-9]{1,5})?(?:/[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*)*(?::[A-Za-z0-9_][A-Za-z0-9_.-]{0,127})?(?:@sha256:[a-f0-9]{64})?$`)
	dockerIDRe = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)
)

func ValidComposeName(n string) bool { return composeNameRe.MatchString(n) }
func ValidImageRef(r string) bool    { return len(r) <= 255 && imageRefRe.MatchString(r) }

// ValidDockerID accepts container/image/volume/network ids and names.
func ValidDockerID(id string) bool {
	return dockerIDRe.MatchString(id) || (strings.HasPrefix(id, "sha256:") && len(id) == 71 && dockerIDRe.MatchString(id[7:]))
}

// DockerJob is the payload of docker.job: long-running Docker work.
// The Docker page only monitors and deletes: containers are run by Docker Compose websites.
type DockerJob struct {
	Op      string `json:"op"`                // compose_delete | prune
	Project string `json:"project,omitempty"` // compose_delete
	Volumes bool   `json:"volumes,omitempty"` // also remove volumes
}

func (j DockerJob) Validate() error {
	switch j.Op {
	case "compose_delete":
		if !ValidComposeName(j.Project) {
			return errors.New("invalid project name")
		}
	case "prune":
	default:
		return errors.New("unknown docker operation")
	}
	return nil
}

// Security (firewall, SSH, Fail2ban)

const ActionSecurity = "security.job"

type FirewallRule struct {
	Action  string `json:"action"`         // allow | deny | limit
	Port    string `json:"port"`           // 80 or 8000:8100
	Proto   string `json:"proto"`          // tcp | udp | any
	From    string `json:"from,omitempty"` // IP or CIDR; empty = anywhere
	Comment string `json:"comment,omitempty"`
}

var (
	portSpecRe = regexp.MustCompile(`^[0-9]{1,5}(:[0-9]{1,5})?$`)
	commentRe  = regexp.MustCompile(`^[A-Za-z0-9 ._,:()/-]{0,64}$`)
)

func validPort(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n >= 1 && n <= 65535
}

func (r FirewallRule) Validate() error {
	if r.Action != "allow" && r.Action != "deny" && r.Action != "limit" {
		return errors.New("action must be allow, deny or limit")
	}
	if !portSpecRe.MatchString(r.Port) {
		return errors.New("port must be a number or a range like 8000:8100")
	}
	lo, hi, rng := strings.Cut(r.Port, ":")
	a, _ := strconv.Atoi(lo)
	b, _ := strconv.Atoi(hi)
	if !validPort(lo) || (rng && (!validPort(hi) || b <= a)) {
		return errors.New("port out of range")
	}
	if r.Proto != "tcp" && r.Proto != "udp" && r.Proto != "any" {
		return errors.New("protocol must be tcp, udp or any")
	}
	if rng && r.Proto == "any" {
		return errors.New("port ranges need tcp or udp")
	}
	if r.From != "" && !ValidIPOrCIDR(r.From) {
		return errors.New("source must be an IP address or CIDR")
	}
	if !commentRe.MatchString(r.Comment) {
		return errors.New("comment may use letters, digits and . _ , : ( ) / - (max 64)")
	}
	return nil
}

// ValidIPOrCIDR accepts a single IP or a network in CIDR form.
func ValidIPOrCIDR(s string) bool {
	if _, _, err := net.ParseCIDR(s); err == nil {
		return true
	}
	return net.ParseIP(s) != nil
}

type SSHConfig struct {
	Port            int    `json:"port"`
	PermitRootLogin string `json:"permit_root_login"` // no | prohibit-password | yes
	PasswordAuth    bool   `json:"password_auth"`
	MaxAuthTries    int    `json:"max_auth_tries"`
}

func (c SSHConfig) Validate() error {
	if c.Port < 1 || c.Port > 65535 {
		return errors.New("SSH port must be 1-65535")
	}
	if c.PermitRootLogin != "no" && c.PermitRootLogin != "prohibit-password" && c.PermitRootLogin != "yes" {
		return errors.New("invalid root login setting")
	}
	if c.MaxAuthTries < 1 || c.MaxAuthTries > 10 {
		return errors.New("max auth tries must be 1-10")
	}
	return nil
}

type JailConfig struct {
	Enabled  bool `json:"enabled"`
	MaxRetry int  `json:"max_retry"` // failures within FindTime
	FindTime int  `json:"find_time"` // seconds
	BanTime  int  `json:"ban_time"`  // seconds; -1 = forever
}

func (j JailConfig) Validate() error {
	if j.MaxRetry < 1 || j.MaxRetry > 100 || j.FindTime < 60 || j.FindTime > 86400*7 || (j.BanTime != -1 && (j.BanTime < 60 || j.BanTime > 86400*365)) {
		return errors.New("invalid Fail2ban limits")
	}
	return nil
}

// SecurityJob is the payload of security.job.
type SecurityJob struct {
	Op string `json:"op"` // ufw_enable | ufw_disable | ufw_add | ufw_delete | ufw_default | ssh | jail
	// KeepPorts are always allowed before the firewall is enabled (SSH and panel ports).
	KeepPorts []int         `json:"keep_ports,omitempty"`
	Rule      *FirewallRule `json:"rule,omitempty"`
	Number    int           `json:"number,omitempty"` // ufw_delete: rule number...
	Expect    string        `json:"expect,omitempty"` // ...and its text, re-checked before deleting
	Incoming  string        `json:"incoming,omitempty"`
	SSH       *SSHConfig    `json:"ssh,omitempty"`
	Jail      *JailConfig   `json:"jail,omitempty"`
}

func (j SecurityJob) Validate() error {
	for _, p := range j.KeepPorts {
		if p < 1 || p > 65535 {
			return errors.New("invalid port")
		}
	}
	switch j.Op {
	case "ufw_enable", "ufw_disable":
	case "ufw_add":
		if j.Rule == nil {
			return errors.New("missing rule")
		}
		return j.Rule.Validate()
	case "ufw_delete":
		if j.Number < 1 || j.Number > 10000 || j.Expect == "" || len(j.Expect) > 300 {
			return errors.New("invalid rule")
		}
	case "ufw_default":
		if j.Incoming != "allow" && j.Incoming != "deny" && j.Incoming != "reject" {
			return errors.New("invalid default policy")
		}
	case "ssh":
		if j.SSH == nil {
			return errors.New("missing SSH settings")
		}
		return j.SSH.Validate()
	case "jail":
		if j.Jail == nil {
			return errors.New("missing jail settings")
		}
		return j.Jail.Validate()
	default:
		return errors.New("unknown security operation")
	}
	return nil
}

// SSHSummary is a short human description for the audit log.
func SSHSummary(c SSHConfig) string {
	return fmt.Sprintf("port %d, root login %s, passwords %t, max tries %d", c.Port, c.PermitRootLogin, c.PasswordAuth, c.MaxAuthTries)
}

// WAF: a light, native-nginx web application firewall.

const ActionWAF = "waf.sync"

type WAFSite struct {
	ID      string    `json:"id"`
	Domain  string    `json:"domain"`
	Enabled bool      `json:"enabled"`
	Mode    string    `json:"mode"` // block | log
	SQLi    bool      `json:"sqli"`
	XSS     bool      `json:"xss"`
	Trav    bool      `json:"traversal"`
	Scanner bool      `json:"scanner"`
	BadUA   bool      `json:"bad_ua"`
	Region  bool      `json:"region"` // apply the global country block list
	CC      WAFCC     `json:"cc"`
	Rules   []WAFRule `json:"rules"`
}

// WAFCC is per-IP request rate limiting (CC / flood protection).
type WAFCC struct {
	Enabled bool `json:"enabled"`
	Rate    int  `json:"rate"`  // requests per second
	Burst   int  `json:"burst"` // extra requests allowed in a burst
}

// WAFRule blocks requests whose URI or user agent contains Pattern (case-insensitive).
type WAFRule struct {
	Field   string `json:"field"` // uri | ua
	Pattern string `json:"pattern"`
	Note    string `json:"note,omitempty"`
}

type WAFAutoBan struct {
	Enabled   bool `json:"enabled"`
	Threshold int  `json:"threshold"` // blocked requests within one minute
	Minutes   int  `json:"minutes"`   // ban length
}

type WAFConfig struct {
	Sites     []WAFSite  `json:"sites"`
	Blacklist []string   `json:"blacklist"` // IPs / CIDRs always blocked
	Whitelist []string   `json:"whitelist"` // IPs / CIDRs never blocked or limited
	Countries []string   `json:"countries"` // ISO 3166-1 alpha-2 codes blocked on sites with Region on
	AutoBan   WAFAutoBan `json:"auto_ban"`
}

var (
	wafPatternRe = regexp.MustCompile(`^[A-Za-z0-9/._\-=?&%:+~@,!* ]{2,128}$`)
	countryRe    = regexp.MustCompile(`^[A-Z]{2}$`)
)

func (r WAFRule) Validate() error {
	if r.Field != "uri" && r.Field != "ua" {
		return errors.New("rule field must be uri or ua")
	}
	if !wafPatternRe.MatchString(r.Pattern) || strings.TrimSpace(r.Pattern) == "" {
		return errors.New("rule pattern: 2-128 characters of letters, digits, spaces and / . _ - = ? & % : + ~ @ , ! *")
	}
	if len(r.Note) > 100 {
		return errors.New("rule note is too long")
	}
	return nil
}

func (s WAFSite) Validate() error {
	if !ValidDomain(s.Domain) || !ValidID(s.ID) {
		return errors.New("invalid website")
	}
	if s.Mode != "block" && s.Mode != "log" {
		return errors.New("mode must be block or log")
	}
	if s.CC.Enabled && (s.CC.Rate < 1 || s.CC.Rate > 10000 || s.CC.Burst < 0 || s.CC.Burst > 100000) {
		return errors.New("rate limit: 1-10000 requests/second, burst 0-100000")
	}
	if len(s.Rules) > 200 {
		return errors.New("at most 200 custom rules per website")
	}
	for _, r := range s.Rules {
		if err := r.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func (c WAFConfig) Validate() error {
	seen := map[string]bool{}
	for _, s := range c.Sites {
		if err := s.Validate(); err != nil {
			return fmt.Errorf("%s: %w", s.Domain, err)
		}
		if seen[s.Domain] {
			return errors.New("duplicate website")
		}
		seen[s.Domain] = true
	}
	for _, l := range [][]string{c.Blacklist, c.Whitelist} {
		if len(l) > 10000 {
			return errors.New("IP lists hold at most 10000 entries")
		}
		for _, ip := range l {
			if !ValidIPOrCIDR(ip) {
				return fmt.Errorf("invalid IP or CIDR: %q", ip)
			}
		}
	}
	for _, cc := range c.Countries {
		if !countryRe.MatchString(cc) {
			return fmt.Errorf("invalid country code %q", cc)
		}
	}
	if a := c.AutoBan; a.Enabled && (a.Threshold < 5 || a.Threshold > 10000 || a.Minutes < 1 || a.Minutes > 43200) {
		return errors.New("auto-ban: threshold 5-10000 blocks per minute, 1-43200 minutes")
	}
	return nil
}

// WAFJob is the payload of waf.sync.
type WAFJob struct {
	Op     string    `json:"op"` // sync | geoip
	Config WAFConfig `json:"config"`
}

// FTP / SFTP accounts. An account is a login that acts as the website's Linux user, locked
// into the website folder: SFTP through OpenSSH (chroot), FTP through Pure-FTPd virtual users.

const FTPRoot = WebRoot // SFTP chroot; each account starts in /<domain>

var ftpUserRe = regexp.MustCompile(`^[a-z][a-z0-9_]{2,31}$`)

type FTPAccount struct {
	Username string `json:"username"`
	SiteUser string `json:"site_user"`
	Domain   string `json:"domain"`
	SFTP     bool   `json:"sftp"`
	FTP      bool   `json:"ftp"`
}

func (a FTPAccount) Validate() error {
	if !ftpUserRe.MatchString(a.Username) || reserved[a.Username] || strings.HasPrefix(a.Username, "kp") {
		return errors.New("username must be 3-32 lowercase letters, digits or _, start with a letter and not start with kp")
	}
	if !ValidSysUser(a.SiteUser) || !ValidDomain(a.Domain) {
		return errors.New("invalid website")
	}
	if !a.SFTP && !a.FTP {
		return errors.New("enable SFTP, FTP or both")
	}
	return nil
}

// FTPJob creates, re-passwords or deletes one account; All is every account after the change
// (used to rebuild the SSH configuration).
type FTPJob struct {
	Op       string       `json:"op"` // create | password | delete
	Account  FTPAccount   `json:"account"`
	Password string       `json:"password,omitempty"`
	All      []FTPAccount `json:"all"`
}

func (j FTPJob) Validate() error {
	if j.Op != "create" && j.Op != "password" && j.Op != "delete" {
		return errors.New("invalid operation")
	}
	if err := j.Account.Validate(); err != nil {
		return err
	}
	if j.Op != "delete" && !ValidFTPPassword(j.Password) {
		return errors.New("password must be 12-64 characters: letters, digits and !@#%^*_+=.,:~-")
	}
	for _, a := range j.All {
		if err := a.Validate(); err != nil {
			return err
		}
	}
	return nil
}

func ValidFTPPassword(p string) bool { return passRe.MatchString(p) }

// FTPServer configures Pure-FTPd (passive ports, TLS).
type FTPServer struct {
	PassiveFrom int `json:"passive_from"`
	PassiveTo   int `json:"passive_to"`
}

func (f FTPServer) Validate() error {
	if f.PassiveFrom < 1024 || f.PassiveTo > 65535 || f.PassiveTo-f.PassiveFrom < 10 || f.PassiveTo-f.PassiveFrom > 10000 {
		return errors.New("passive ports: a range of 10-10000 ports between 1024 and 65535")
	}
	return nil
}

// Backups live in BackupRoot/<kind>/<name>/ as root-only files.

const BackupRoot = "/www/backup"

// Backup files are <name>_<YYYYmmdd-HHMMSS>[-up].<ext>; "-up" marks an uploaded file,
// which retention never deletes.
var backupFileRe = regexp.MustCompile(`^[a-z0-9._-]{1,120}_[0-9]{8}-[0-9]{6}(-up)?\.(tar\.gz|zip|sql\.gz|sql|dump|tar)$`)

var uploadedRe = regexp.MustCompile(`_[0-9]{8}-[0-9]{6}-up\.[a-z.]+$`)

func ValidBackupFile(f string) bool { return backupFileRe.MatchString(f) }

// UploadedBackup reports whether a backup file was uploaded rather than made here.
func UploadedBackup(f string) bool { return uploadedRe.MatchString(f) }

// BackupFormats are the archive formats a website backup can be made in.
var BackupFormats = []string{"tar.gz", "zip"}

// RestoreExts lists the file types each backup can be restored from.
func RestoreExts(kind, engine string) []string {
	switch {
	case kind == "site":
		return []string{".tar.gz", ".zip"}
	case engine == "mysql":
		return []string{".sql.gz", ".sql"}
	case engine == "postgresql":
		return []string{".dump", ".sql", ".sql.gz"}
	}
	return nil
}

type BackupJob struct {
	Kind string `json:"kind"` // site | database
	// site
	SiteUser string `json:"site_user,omitempty"`
	Domain   string `json:"domain,omitempty"`
	// database
	Engine string `json:"engine,omitempty"`
	DBName string `json:"db_name,omitempty"`
	DBUser string `json:"db_user,omitempty"`
	Keep   int    `json:"keep,omitempty"` // prune to the newest N backups; 0 keeps all
	File   string `json:"file,omitempty"` // restore only
	// Format of a website backup: tar.gz (default) or zip.
	Format string `json:"format,omitempty"`
	// Into is where a website archive is restored: "" (the whole website folder, as backed
	// up here) or "docroot" (only the document root, for files from another host).
	Into    string `json:"into,omitempty"`
	DocRoot string `json:"doc_root,omitempty"` // relative to the website folder, with Into
}

// Name is the folder under BackupRoot/<kind>/.
func (b BackupJob) Name() string {
	if b.Kind == "site" {
		return b.Domain
	}
	return b.Engine + "-" + b.DBName
}

func (b BackupJob) Validate(restore bool) error {
	switch b.Kind {
	case "site":
		if !ValidSysUser(b.SiteUser) || !ValidDomain(b.Domain) {
			return errors.New("invalid website")
		}
	case "database":
		d := Database{Engine: b.Engine, Name: b.DBName, User: b.DBUser}
		if err := d.Validate(false); err != nil {
			return err
		}
	default:
		return errors.New("invalid backup kind")
	}
	if b.Keep < 0 || b.Keep > 100 {
		return errors.New("keep between 0 and 100 backups")
	}
	if b.Format != "" && (b.Kind != "site" || !slices.Contains(BackupFormats, b.Format)) {
		return errors.New("invalid backup format")
	}
	if b.Into != "" {
		if b.Kind != "site" || b.Into != "docroot" {
			return errors.New("invalid restore target")
		}
		if err := ValidDocRoot(b.DocRoot); err != nil {
			return err
		}
	}
	if restore {
		if !ValidBackupFile(b.File) {
			return errors.New("invalid backup file")
		}
		if !slices.ContainsFunc(RestoreExts(b.Kind, b.Engine), func(x string) bool { return strings.HasSuffix(b.File, x) }) {
			return errors.New("this file type cannot be restored here")
		}
	}
	return nil
}

// Repair: checks the host and fixes what is safe to fix automatically.

const ActionRepair = "system.repair"

// RepairJob carries the websites the panel knows, so their configs can be re-checked.
type RepairJob struct {
	Sites []Site `json:"sites"`
}

func (j *RepairJob) Validate() error {
	if len(j.Sites) > 5000 {
		return errors.New("too many websites")
	}
	for i := range j.Sites {
		j.Sites[i].Normalize()
		if err := j.Sites[i].Validate(); err != nil {
			return fmt.Errorf("%s: %w", j.Sites[i].Domain, err)
		}
	}
	return nil
}

// Repair statuses.
const (
	RepairOK    = "ok"
	RepairFixed = "fixed"
	RepairWarn  = "warn"
	RepairFail  = "fail"
	RepairSkip  = "skip"
)

// RepairItem is one line of the repair report.
type RepairItem struct {
	Area   string   `json:"area"` // panel | system | services | websites
	Name   string   `json:"name"`
	Status string   `json:"status"`
	Detail string   `json:"detail,omitempty"`
	Log    []string `json:"log,omitempty"` // tail of the service log, when relevant
}

// Clean up: frees disk space. A scan only measures; a clean removes the chosen items.

const ActionClean = "system.clean"

// Clean-up items. Every path they touch is fixed in the agent, never sent by the panel.
var CleanItems = []string{"packages", "journal", "logs", "tmp", "crash", "docker", "backups", "sitelogs"}

type CleanJob struct {
	Scan        bool     `json:"scan"`
	Items       []string `json:"items"`
	KeepBackups int      `json:"keep_backups"` // newest backups kept per website/database
	LogMB       int      `json:"log_mb"`       // website logs larger than this are emptied
}

func (j *CleanJob) Validate() error {
	if j.Scan {
		j.Items = slices.Clone(CleanItems)
	}
	if len(j.Items) == 0 {
		return errors.New("choose what to clean")
	}
	seen := map[string]bool{}
	for _, it := range j.Items {
		if !slices.Contains(CleanItems, it) || seen[it] {
			return errors.New("invalid clean-up item")
		}
		seen[it] = true
	}
	if j.KeepBackups < 1 || j.KeepBackups > 100 {
		return errors.New("keep between 1 and 100 backups")
	}
	if j.LogMB < 1 || j.LogMB > 100000 {
		return errors.New("log size limit must be between 1 and 100000 MB")
	}
	return nil
}

// CleanItem is one line of a clean-up scan or result.
type CleanItem struct {
	ID     string `json:"id"`
	Bytes  int64  `json:"bytes"`           // reclaimable (scan) or freed (clean)
	Count  int    `json:"count,omitempty"` // files, packages or backups
	Detail string `json:"detail,omitempty"`
	Error  string `json:"error,omitempty"`
	Skip   bool   `json:"skip,omitempty"` // not available on this server
}

// Full server backup: every website, database (with its user), the panel data and the
// server configs KitePanel manages, in one archive under BackupRoot/full/server/.

const (
	ActionFullBackup  = "backup.full"
	ActionFullRestore = "backup.full_restore"
	FullBackupName    = "server"
)

// FullParts can be restored independently.
var FullParts = []string{"sites", "databases", "configs"}

type FullSite struct {
	Domain string          `json:"domain"`
	User   string          `json:"user"`
	Flat   bool            `json:"flat,omitempty"`
	Record json.RawMessage `json:"record,omitempty"` // the panel's row, re-added after a restore
}

type FullDB struct {
	Engine string          `json:"engine"`
	Name   string          `json:"name"`
	User   string          `json:"user"`
	Record json.RawMessage `json:"record,omitempty"`
}

const maxRecord = 1 << 20

type FullBackupJob struct {
	Sites     []FullSite `json:"sites"`
	Databases []FullDB   `json:"databases"`
	PanelFile string     `json:"panel_file,omitempty"` // panel backup made just before (absolute path)
	Keep      int        `json:"keep,omitempty"`
	// restore
	File  string   `json:"file,omitempty"`
	Parts []string `json:"parts,omitempty"`
}

var panelFileRe = regexp.MustCompile(`^/[A-Za-z0-9._/-]+/panel_[0-9]{8}-[0-9]{6}\.tar\.gz$`)

func (j *FullBackupJob) Validate(restore bool) error {
	if len(j.Sites) > 5000 || len(j.Databases) > 5000 {
		return errors.New("too many items")
	}
	for _, s := range j.Sites {
		if !ValidDomain(s.Domain) || !ValidSysUser(s.User) || len(s.Record) > maxRecord {
			return errors.New("invalid website " + s.Domain)
		}
	}
	for _, d := range j.Databases {
		if len(d.Record) > maxRecord {
			return errors.New("invalid database " + d.Name)
		}
		db := Database{Engine: d.Engine, Name: d.Name, User: d.User}
		if err := db.Validate(false); err != nil {
			return err
		}
	}
	if j.PanelFile != "" && (!panelFileRe.MatchString(j.PanelFile) || strings.Contains(j.PanelFile, "..")) {
		return errors.New("invalid panel backup path")
	}
	if j.Keep < 0 || j.Keep > 100 {
		return errors.New("keep between 0 and 100")
	}
	if !restore {
		return nil
	}
	if !ValidBackupFile(j.File) || !strings.HasPrefix(j.File, FullBackupName+"_") || !strings.HasSuffix(j.File, ".tar") {
		return errors.New("invalid backup file")
	}
	if len(j.Parts) == 0 {
		return errors.New("choose what to restore")
	}
	for _, p := range j.Parts {
		if !slices.Contains(FullParts, p) {
			return errors.New("unknown part " + p)
		}
	}
	return nil
}

// ActionAgentUpdate replaces the agent binary with a signed release; the agent then restarts.
const ActionAgentUpdate = "agent.update"

var (
	repoRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}/[A-Za-z0-9._-]{1,100}$`)
	semverRe = regexp.MustCompile(`^\d{1,4}\.\d{1,4}\.\d{1,4}$`)
)

type AgentUpdate struct {
	Repo    string `json:"repo"`    // GitHub owner/repo
	Version string `json:"version"` // MAJOR.MINOR.PATCH, without "v"
}

func (u *AgentUpdate) Validate() error {
	if !repoRe.MatchString(u.Repo) || strings.Contains(u.Repo, "..") {
		return errors.New("invalid repository")
	}
	if !semverRe.MatchString(u.Version) {
		return errors.New("invalid version")
	}
	return nil
}
