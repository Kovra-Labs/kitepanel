package spec

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
)

// SiteExtras are optional per-website settings rendered into nginx and the PHP-FPM pool.
// Every value reaches a config file, so each one is checked against a strict pattern.
type SiteExtras struct {
	Redirects   []Redirect   `json:"redirects,omitempty"`
	Protect     *Protect     `json:"protect,omitempty"`
	Maintenance *Maintenance `json:"maintenance,omitempty"`
	PHP         *PHPSettings `json:"php,omitempty"`
}

// Redirect sends requests for From (a path) to To (a path or http(s) URL).
type Redirect struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Code   int    `json:"code"`   // 301 | 302 | 307 | 308
	Prefix bool   `json:"prefix"` // also everything below From, keeping the rest of the path
}

// Protect asks for a username and password (HTTP basic auth) below Path.
type Protect struct {
	Enabled bool          `json:"enabled"`
	Path    string        `json:"path"` // "/" = the whole website
	Users   []ProtectUser `json:"users"`
}

// ProtectUser holds a bcrypt hash, never the password.
type ProtectUser struct {
	Name string `json:"name"`
	Hash string `json:"hash"`
}

// Maintenance answers 503 (the website's error page) to everyone except AllowIPs.
type Maintenance struct {
	Enabled  bool     `json:"enabled"`
	AllowIPs []string `json:"allow_ips"`
}

// PHPSettings override php.ini values in the website's own PHP-FPM pool.
type PHPSettings struct {
	MemoryMB       int  `json:"memory_mb"`       // memory_limit
	MaxExecution   int  `json:"max_execution"`   // max_execution_time, seconds
	MaxInputVars   int  `json:"max_input_vars"`  // max_input_vars
	DisplayErrors  bool `json:"display_errors"`  // show errors in pages (development only)
	DisableExec    bool `json:"disable_exec"`    // disable exec, shell_exec, system, passthru, proc_open, popen
	MaxChildren    int  `json:"max_children"`    // pm.max_children
	OpcacheDisable bool `json:"opcache_disable"` // turn OPcache off (debugging)
}

const (
	MaxRedirects    = 100
	MaxProtectUsers = 20
	MaxAllowIPs     = 50
)

var (
	// Paths: no spaces, quotes, braces, semicolons, $ or backslashes (they would break nginx syntax).
	redirectPathRe = regexp.MustCompile(`^/[A-Za-z0-9._~%/+@!,:=-]{0,250}$`)
	redirectToRe   = regexp.MustCompile(`^(https?://[A-Za-z0-9.-]{1,253}(:[0-9]{1,5})?)?/[A-Za-z0-9._~%/+@!,:=?&#-]{0,500}$`)
	protectNameRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,32}$`)
	bcryptRe       = regexp.MustCompile(`^\$2[aby]\$(0[4-9]|1[0-4])\$[./A-Za-z0-9]{53}$`)
)

// DisabledExecFunctions are turned off by PHPSettings.DisableExec.
const DisabledExecFunctions = "exec,shell_exec,system,passthru,proc_open,popen,pcntl_exec"

func (e *SiteExtras) Validate() error {
	if e == nil {
		return nil
	}
	if len(e.Redirects) > MaxRedirects {
		return fmt.Errorf("at most %d redirects", MaxRedirects)
	}
	seen := map[string]bool{}
	for _, r := range e.Redirects {
		if !redirectPathRe.MatchString(r.From) || strings.Contains(r.From, "//") || strings.Contains(r.From, "/../") {
			return fmt.Errorf("invalid redirect source %q: use a path like /old-page", r.From)
		}
		if strings.HasPrefix(r.From, "/.well-known/") || strings.HasPrefix(r.From, ErrorPageURI) {
			return fmt.Errorf("%s cannot be redirected", r.From)
		}
		if !redirectToRe.MatchString(r.To) {
			return fmt.Errorf("invalid redirect target %q: use /path or https://example.com/path", r.To)
		}
		if r.Prefix && strings.ContainsAny(r.To, "?#") {
			return errors.New("a redirect that keeps the rest of the path cannot have ? or # in its target")
		}
		if r.Code != 301 && r.Code != 302 && r.Code != 307 && r.Code != 308 {
			return errors.New("redirect code must be 301, 302, 307 or 308")
		}
		key := fmt.Sprint(r.From, r.Prefix)
		if seen[key] {
			return fmt.Errorf("%s is redirected twice", r.From)
		}
		seen[key] = true
	}
	if p := e.Protect; p != nil {
		if !redirectPathRe.MatchString(p.Path) || strings.Contains(p.Path, "/../") {
			return errors.New("invalid protected path")
		}
		if len(p.Users) > MaxProtectUsers {
			return fmt.Errorf("at most %d users", MaxProtectUsers)
		}
		if p.Enabled && len(p.Users) == 0 {
			return errors.New("add at least one user to turn on password protection")
		}
		names := map[string]bool{}
		for _, u := range p.Users {
			if !protectNameRe.MatchString(u.Name) || names[u.Name] {
				return fmt.Errorf("invalid or repeated user name %q", u.Name)
			}
			names[u.Name] = true
			if !bcryptRe.MatchString(u.Hash) {
				return errors.New("invalid password hash")
			}
		}
	}
	if m := e.Maintenance; m != nil {
		if len(m.AllowIPs) > MaxAllowIPs {
			return fmt.Errorf("at most %d addresses", MaxAllowIPs)
		}
		for _, ip := range m.AllowIPs {
			if _, _, err := net.ParseCIDR(ip); err != nil && net.ParseIP(ip) == nil {
				return fmt.Errorf("invalid address %q", ip)
			}
		}
	}
	if p := e.PHP; p != nil {
		switch {
		case p.MemoryMB != 0 && (p.MemoryMB < 32 || p.MemoryMB > 8192):
			return errors.New("PHP memory limit must be 32-8192 MB")
		case p.MaxExecution != 0 && (p.MaxExecution < 5 || p.MaxExecution > 3600):
			return errors.New("PHP max execution time must be 5-3600 seconds")
		case p.MaxInputVars != 0 && (p.MaxInputVars < 100 || p.MaxInputVars > 100000):
			return errors.New("PHP max input vars must be 100-100000")
		case p.MaxChildren != 0 && (p.MaxChildren < 1 || p.MaxChildren > 200):
			return errors.New("PHP workers must be 1-200")
		}
	}
	return nil
}

// Empty reports whether nothing is set (stored as "").
func (e *SiteExtras) Empty() bool {
	return e == nil || (len(e.Redirects) == 0 && e.Protect == nil && e.Maintenance == nil && e.PHP == nil)
}

// NginxVar turns a site id into an nginx variable suffix.
func NginxVar(id string) string { return strings.ReplaceAll(id, "-", "_") }

// AppOptions installs or removes optional packages (PHP extensions) of an installed app.
const ActionAppOptions = "app.options"

type AppOptions struct {
	App     string   `json:"app"`
	Version string   `json:"version"`
	Install []string `json:"install"`
	Remove  []string `json:"remove"`
}

var optionIDRe = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// Validate checks the shape; the agent and panel also check ids against the catalog.
func (o *AppOptions) Validate() error {
	if !optionIDRe.MatchString(o.App) || o.Version == "" || len(o.Version) > 16 {
		return errors.New("invalid app")
	}
	if len(o.Install)+len(o.Remove) == 0 {
		return errors.New("nothing to change")
	}
	if len(o.Install)+len(o.Remove) > 64 {
		return errors.New("too many changes")
	}
	seen := map[string]bool{}
	for _, id := range append(append([]string{}, o.Install...), o.Remove...) {
		if !optionIDRe.MatchString(id) || seen[id] {
			return fmt.Errorf("invalid option %q", id)
		}
		seen[id] = true
	}
	return nil
}
