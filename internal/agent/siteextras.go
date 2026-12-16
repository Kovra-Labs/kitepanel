package agent

import (
	"fmt"
	"os"
	"os/user"
	"regexp"
	"strconv"
	"strings"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// htpasswdDir holds password protection files: root-owned, readable by nginx's group only.
const htpasswdDir = "/etc/nginx/kitepanel-auth"

func htpasswdPath(domain string) string { return htpasswdDir + "/" + domain }

func protectOn(s spec.Site) bool {
	return s.Extras != nil && s.Extras.Protect != nil && s.Extras.Protect.Enabled && len(s.Extras.Protect.Users) > 0
}

func maintenanceOn(s spec.Site) bool {
	return s.Extras != nil && s.Extras.Maintenance != nil && s.Extras.Maintenance.Enabled
}

// exemptURIs keep certificate renewals and error pages working behind a password or maintenance.
// volatile: the value is computed again after error_page's internal redirect.
func exemptURIs(b *strings.Builder, off string) {
	fmt.Fprintf(b, "    volatile;\n    ~^/\\.well-known/acme-challenge/ %s;\n    ~^%s %s;\n", off, regexp.QuoteMeta(spec.ErrorPageURI), off)
}

// extrasMaps writes the http-level geo/map blocks the server blocks below refer to.
func extrasMaps(b *strings.Builder, s spec.Site) {
	v := spec.NginxVar(s.ID)
	if maintenanceOn(s) {
		fmt.Fprintf(b, "geo $kp_mg_%s {\n    default 1;\n", v)
		for _, ip := range s.Extras.Maintenance.AllowIPs {
			fmt.Fprintf(b, "    %s 0;\n", ip)
		}
		b.WriteString("}\n")
		fmt.Fprintf(b, "map $uri $kp_m_%s {\n", v)
		exemptURIs(b, "0")
		fmt.Fprintf(b, "    default $kp_mg_%s;\n}\n", v)
	}
	if protectOn(s) {
		fmt.Fprintf(b, "map $uri $kp_auth_%s {\n", v)
		exemptURIs(b, "off")
		fmt.Fprintf(b, "    \"~^%s\" \"Restricted\";\n    default off;\n}\n", pathRegex(s.Extras.Protect.Path))
	}
}

// pathRegex matches a path and everything below it, also with a PHP file in between:
// PHP apps answer /index.php/admin with the same page as /admin.
func pathRegex(p string) string {
	var b strings.Builder
	for _, seg := range strings.Split(p, "/") {
		if seg != "" {
			b.WriteString(`(?:/[^/]+\.php)?/` + regexp.QuoteMeta(seg))
		}
	}
	if b.Len() == 0 {
		return "/"
	}
	return b.String() + "(?:/|$)"
}

// extrasServer adds the server-level password and maintenance rules.
func extrasServer(b *strings.Builder, s spec.Site, p SitePaths, pages bool) {
	v := spec.NginxVar(s.ID)
	if protectOn(s) {
		fmt.Fprintf(b, "    auth_basic $kp_auth_%s;\n    auth_basic_user_file %s;\n", v, htpasswdPath(s.Domain))
	}
	if maintenanceOn(s) && s.Enabled {
		fmt.Fprintf(b, "    if ($kp_m_%s) {\n        return 503;\n    }\n", v)
		if !pages {
			b.WriteString("    add_header Retry-After 600 always;\n")
		}
	}
}

// redirects become locations placed before the site's own, so they win over its regex locations.
func redirects(b *strings.Builder, s spec.Site) {
	if s.Extras == nil {
		return
	}
	for _, r := range s.Extras.Redirects {
		keepArgs := ""
		if !strings.ContainsAny(r.To, "?#") {
			keepArgs = "$is_args$args"
		}
		if !r.Prefix {
			fmt.Fprintf(b, "    location = \"%s\" {\n        return %d \"%s%s\";\n    }\n", r.From, r.Code, r.To, keepArgs)
			continue
		}
		from := strings.TrimSuffix(r.From, "/")
		to := strings.TrimSuffix(r.To, "/")
		// $1 is decoded: a line break would add response headers, and "/\" at the start
		// is read by browsers as "//", another host.
		const rest = `[^\x0d\x0a\x5c]*`
		if to == "" {
			// To the top of the website: the Location may not be empty.
			fmt.Fprintf(b, "    location ~ \"^%s(?:/(%s))?$\" {\n        return %d \"/$1%s\";\n    }\n", regexp.QuoteMeta(from), rest, r.Code, keepArgs)
			continue
		}
		fmt.Fprintf(b, "    location ~ \"^%s(/%s)?$\" {\n        return %d \"%s$1%s\";\n    }\n", regexp.QuoteMeta(from), rest, r.Code, to, keepArgs)
	}
}

func phpSettings(s spec.Site) spec.PHPSettings {
	if s.Extras == nil || s.Extras.PHP == nil {
		return spec.PHPSettings{}
	}
	return *s.Extras.PHP
}

// fastcgiTimeout lets nginx wait as long as PHP may run.
func fastcgiTimeout(s spec.Site) int {
	if t := phpSettings(s).MaxExecution; t > 270 {
		return t + 30
	}
	return 300
}

func phpMaxChildren(s spec.Site) int {
	if n := phpSettings(s).MaxChildren; n > 0 {
		return n
	}
	return 10
}

// phpOverrides are pool lines for the website's PHP settings. php_value lets the app raise
// a limit itself (WordPress does); php_admin_* values cannot be changed by the app.
func phpOverrides(s spec.Site) string {
	ps := phpSettings(s)
	var b strings.Builder
	if ps.MemoryMB > 0 {
		fmt.Fprintf(&b, "php_value[memory_limit] = %dM\n", ps.MemoryMB)
	}
	if ps.MaxExecution > 0 {
		fmt.Fprintf(&b, "php_value[max_execution_time] = %d\n", ps.MaxExecution)
	}
	if ps.MaxInputVars > 0 {
		fmt.Fprintf(&b, "php_admin_value[max_input_vars] = %d\n", ps.MaxInputVars)
	}
	if ps.DisplayErrors {
		b.WriteString("php_flag[display_errors] = on\n")
	}
	if ps.DisableExec {
		b.WriteString("php_admin_value[disable_functions] = " + spec.DisabledExecFunctions + "\n")
	}
	if ps.OpcacheDisable {
		b.WriteString("php_admin_flag[opcache.enable] = off\n")
	}
	return b.String()
}

// RenderHtpasswd is the password file nginx reads: name:bcrypt-hash per line.
func RenderHtpasswd(s spec.Site) string {
	var b strings.Builder
	for _, u := range s.Extras.Protect.Users {
		b.WriteString(u.Name + ":" + u.Hash + "\n")
	}
	return b.String()
}

// applyHtpasswd writes or removes the website's password file before nginx needs it.
func (e *Executor) applyHtpasswd(s spec.Site) error {
	path := htpasswdPath(s.Domain)
	if !protectOn(s) {
		if fileExists(path) {
			return e.removeFile(path)
		}
		return nil
	}
	e.Log("write " + path + " (password hashes, 0640)")
	if e.DryRun {
		return nil
	}
	if err := os.MkdirAll(htpasswdDir, 0o755); err != nil {
		return err
	}
	gid := 0
	if g, err := user.LookupGroup(nginxUser()); err == nil {
		gid, _ = strconv.Atoi(g.Gid)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(RenderHtpasswd(s)), 0o640); err != nil {
		return err
	}
	if err := os.Chown(tmp, 0, gid); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}
