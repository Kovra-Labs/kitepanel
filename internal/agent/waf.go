package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/kitepanel/kitepanel/internal/spec"
)

// WAF built from stock nginx: maps match attack patterns, geo blocks match IP lists and
// countries, limit_req throttles floods. Each protected website includes one small file
// that decides, logs (waf.log, JSON) and blocks. No nginx modules are needed.

const (
	wafHTTPConf = nginxConfDir + "/00-kitepanel-waf.conf"
	wafState    = "/var/lib/kite-agent/waf.json"
	geoCSV      = "/var/lib/kite-agent/geoip/dbip-country-lite.csv"
)

// Variables for tests.
var (
	wafDir      = "/etc/nginx/kitepanel/waf"
	wafBanState = "/var/lib/kite-agent/waf-bans.json"
)

func wafSiteConf(domain string) string { return wafDir + "/sites/" + domain + ".conf" }

// wafLogRoot is where the watcher reads waf.log files (a variable for tests).
var wafLogRoot = spec.SiteLogRoot

// Attack patterns. $request_uri is not URL-decoded, so encoded forms are matched too.
// Kept conservative to avoid false positives; each class can be turned off per website.
const (
	wsp = `(?:%20|\+|%09|%0a|%0d|\s|/\*.*?\*/)+`
	wq  = `(?:'|%27)`
)

var wafPatterns = []struct{ Var, Source, Re string }{
	{"kp_waf_sqli", "$request_uri", `(?:union` + wsp + `(?:all` + wsp + `)?select` + wsp + `|select` + wsp + `.+` + wsp + `from` + wsp + `information_schema|sleep(?:\(|%28)` + `\s*\d|benchmark(?:\(|%28)|waitfor` + wsp + `delay|` + wq + wsp + `or` + wsp + wq + `?\d+` + wq + `?(?:=|%3d)` + wq + `?\d)`},
	{"kp_waf_xss", "$request_uri", `(?:(?:<|%3c)(?:%20|\s)*(?:script|svg|iframe)|javascript(?::|%3a)|on(?:error|load|mouseover|focus)(?:%20|\s)*(?:=|%3d))`},
	{"kp_waf_trav", "$request_uri", `(?:(?:\.\.|%2e%2e|%252e%252e)(?:/|%2f|%5c)|/etc/(?:passwd|shadow)|/proc/self/)`},
	{"kp_waf_scan", "$request_uri", `(?:/\.(?:env|git/|svn/|hg/|aws/|DS_Store)|/wp-config\.php\.|/vendor/phpunit/|/actuator/env|/server-status)`},
	{"kp_waf_ua", "$http_user_agent", `(?:sqlmap|nikto|nmap|masscan|zgrab|acunetix|nessus|wpscan|dirbuster|gobuster|feroxbuster|nuclei|jaeles|havij|commix|whatweb)`},
}

var wafReasons = map[string]string{"kp_waf_sqli": "sqli", "kp_waf_xss": "xss", "kp_waf_trav": "traversal", "kp_waf_scan": "scanner", "kp_waf_ua": "bad-ua"}

func RenderWAFHTTP(c spec.WAFConfig) string {
	var b strings.Builder
	b.WriteString(managedHeader + "# KitePanel WAF: shared maps and zones.\n")
	fmt.Fprintf(&b, "geo $kp_waf_white { default 0; include %s/white.conf; }\n", wafDir)
	fmt.Fprintf(&b, "geo $kp_waf_black { default 0; include %s/black.conf; include %s/bans.conf; }\n", wafDir, wafDir)
	fmt.Fprintf(&b, "geo $kp_waf_geo { default \"\"; include %s/geo.conf; }\n", wafDir)
	fmt.Fprintf(&b, "geo $kp_waf_goodbot { default 0; include %s; }\n", goodBotsConf)
	for _, p := range wafPatterns {
		fmt.Fprintf(&b, "map %s $%s { default \"\"; \"~*%s\" \"%s\"; }\n", p.Source, p.Var, p.Re, wafReasons[p.Var])
	}
	// Allowed IPs and verified search engine crawlers are never rate limited (empty key).
	b.WriteString("map \"$kp_waf_white$kp_waf_goodbot\" $kp_waf_key { \"~1\" \"\"; default $binary_remote_addr; }\n")
	// Declared here so the maps below never depend on a website's "set": without it a
	// WAF site whose vhost is gone (deleted) makes every nginx -t fail with "unknown variable".
	b.WriteString("map $host $kp_waf_reason { default \"\"; }\n")
	if slices.ContainsFunc(c.Sites, func(s spec.WAFSite) bool { return s.Enabled }) {
		// $kp_waf_reason is set by protected websites; a 429 from limit_req is a CC block.
		b.WriteString("map \"$kp_waf_reason|$status\" $kp_waf_rule { default \"\"; \"~^\\|429$\" \"cc\"; \"~^([^|]+)\\|\" \"$1\"; }\n")
		b.WriteString(`log_format kp_waf escape=json '{"t":$msec,"ip":"$remote_addr","host":"$host","m":"$request_method","u":"$request_uri","s":$status,"r":"$kp_waf_rule","ua":"$http_user_agent"}';` + "\n")
	}
	for _, s := range c.Sites {
		if s.Enabled && s.CC.Enabled {
			fmt.Fprintf(&b, "limit_req_zone $kp_waf_key zone=kp_cc_%s:10m rate=%dr/s;\n", zoneID(s.ID), s.CC.Rate)
		}
	}
	return b.String()
}

// wafLiteral turns a user pattern into an nginx regex: literal text, * as a wildcard.
func wafLiteral(p string, uri bool) string {
	var b strings.Builder
	for _, r := range p {
		switch {
		case r == '*':
			b.WriteString(".*")
		case r == ' ' && uri:
			b.WriteString(`(?:%20|\+| )`)
		case strings.ContainsRune(`.?+()[]{}|^$\`, r):
			b.WriteRune('\\')
			b.WriteRune(r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func RenderWAFSite(s spec.WAFSite, c spec.WAFConfig) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# KitePanel WAF for %s (mode: %s)\nset $kp_waf_reason \"\";\n", s.Domain, s.Mode)
	on := map[string]bool{"kp_waf_sqli": s.SQLi, "kp_waf_xss": s.XSS, "kp_waf_trav": s.Trav, "kp_waf_scan": s.Scanner, "kp_waf_ua": s.BadUA}
	for _, p := range wafPatterns {
		if on[p.Var] {
			fmt.Fprintf(&b, "if ($%s) { set $kp_waf_reason $%s; }\n", p.Var, p.Var)
		}
	}
	for _, r := range s.Rules {
		src := "$request_uri"
		if r.Field == "ua" {
			src = "$http_user_agent"
		}
		fmt.Fprintf(&b, "if (%s ~* \"%s\") { set $kp_waf_reason \"custom\"; }\n", src, wafLiteral(r.Pattern, r.Field == "uri"))
	}
	if s.Region && len(c.Countries) > 0 {
		b.WriteString("if ($kp_waf_geo) { set $kp_waf_reason \"region\"; }\n")
	}
	b.WriteString("if ($kp_waf_goodbot) { set $kp_waf_reason \"\"; }\n")
	b.WriteString("if ($kp_waf_black) { set $kp_waf_reason \"blacklist\"; }\n")
	b.WriteString("if ($kp_waf_white) { set $kp_waf_reason \"\"; }\n")
	if s.Mode == "block" {
		// The error page for a block is an internal redirect that runs these rules again:
		// it must not be blocked too, or nginx falls back to its own page.
		b.WriteString("set $kp_waf_block $kp_waf_reason;\n")
		fmt.Fprintf(&b, "if ($uri ~ \"^%s\") { set $kp_waf_block \"\"; }\n", spec.ErrorPageURI)
		b.WriteString("if ($kp_waf_block) { return 403; }\n")
	}
	if s.CC.Enabled {
		fmt.Fprintf(&b, "limit_req zone=kp_cc_%s burst=%d nodelay;\nlimit_req_status 429;\n", zoneID(s.ID), s.CC.Burst)
	}
	fmt.Fprintf(&b, "access_log %s/%s/waf.log kp_waf if=$kp_waf_rule;\n", spec.SiteLogRoot, s.Domain)
	return b.String()
}

func renderIPList(list []string) string {
	var b strings.Builder
	for _, ip := range list {
		fmt.Fprintf(&b, "%s 1;\n", ip)
	}
	return b.String()
}

// --- sync ---

func (e *Executor) WAFRun(ctx context.Context, j spec.WAFJob) error {
	switch j.Op {
	case "geoip":
		// Refresh the database, then re-render so region blocks use the new ranges.
		if err := e.geoUpdate(ctx); err != nil {
			return err
		}
		if !e.DryRun && !haveCmd("nginx") {
			return nil // nothing to re-render yet
		}
	case "sync":
	default:
		return errors.New("unknown WAF operation")
	}
	c := j.Config
	if err := c.Validate(); err != nil {
		return err
	}
	files := map[string]string{
		wafHTTPConf:            RenderWAFHTTP(c),
		wafDir + "/white.conf": renderIPList(c.Whitelist),
		wafDir + "/black.conf": renderIPList(c.Blacklist),
	}
	geo, err := geoBlockConf(c.Countries)
	if err != nil {
		e.Log("region blocking skipped: " + err.Error())
	}
	files[wafDir+"/geo.conf"] = geo
	files[goodBotsConf] = e.goodBotsFile(ctx)
	if _, err := os.Stat(wafDir + "/bans.conf"); err != nil {
		files[wafDir+"/bans.conf"] = ""
	}
	keep := map[string]bool{}
	for _, s := range c.Sites {
		if s.Enabled {
			files[wafSiteConf(s.Domain)] = RenderWAFSite(s, c)
			keep[s.Domain+".conf"] = true
		}
	}
	// Snapshot everything we touch so a failed nginx -t restores the old state.
	old := map[string][]byte{}
	for p := range files {
		if b, err := os.ReadFile(p); err == nil {
			old[p] = b
		}
	}
	var stale []string
	if ents, err := os.ReadDir(wafDir + "/sites"); err == nil {
		for _, en := range ents {
			if !keep[en.Name()] {
				p := wafDir + "/sites/" + en.Name()
				if b, err := os.ReadFile(p); err == nil {
					old[p] = b
				}
				stale = append(stale, p)
			}
		}
	}
	paths := make([]string, 0, len(files))
	for p := range files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		if e.DryRun && (p == wafHTTPConf || strings.HasPrefix(p, wafDir+"/sites/")) {
			e.Log("--- " + p + " ---\n" + strings.TrimRight(files[p], "\n"))
		}
		if err := e.writeFile(p, []byte(files[p]), 0o644); err != nil {
			return err
		}
	}
	for _, p := range stale {
		e.Log("remove " + p)
		if !e.DryRun {
			_ = os.Remove(p)
		}
	}
	restore := func() {
		if e.DryRun {
			return
		}
		for _, p := range paths {
			if b, ok := old[p]; ok {
				_ = os.WriteFile(p, b, 0o644)
			} else {
				_ = os.Remove(p)
			}
		}
		for _, p := range stale {
			_ = os.WriteFile(p, old[p], 0o644)
		}
	}
	if err := e.cmd(ctx, "nginx", "-t"); err != nil {
		restore()
		return errors.New("nginx rejected the WAF configuration; the previous rules were restored")
	}
	if err := e.cmd(ctx, "systemctl", "reload", "nginx"); err != nil {
		restore()
		return errors.New("reloading nginx failed; the previous rules were restored")
	}
	if !e.DryRun {
		b, _ := json.Marshal(c)
		_ = os.MkdirAll(filepath.Dir(wafState), 0o700)
		_ = os.WriteFile(wafState, b, 0o600)
		wafBans.configure(c)
		wafBans.loadGoodBots()
	}
	n := 0
	for _, s := range c.Sites {
		if s.Enabled {
			n++
		}
	}
	e.Log(fmt.Sprintf("WAF active on %d website(s); %d blocked IPs, %d allowed IPs, %d countries", n, len(c.Blacklist), len(c.Whitelist), len(c.Countries)))
	return nil
}

// zoneID turns a website id into an nginx zone name part (hex only).
func zoneID(id string) string { return strings.ReplaceAll(id, "-", "") }
