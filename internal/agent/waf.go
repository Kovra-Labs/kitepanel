package agent

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math/big"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"runtime/debug"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// WAF built from stock nginx: maps match attack patterns, geo blocks match IP lists and
// countries, limit_req throttles floods. Each protected website includes one small file
// that decides, logs (waf.log, JSON) and blocks. No nginx modules are needed.

const (
	wafHTTPConf = nginxConfDir + "/00-kitepanel-waf.conf"
	wafDir      = "/etc/nginx/kitepanel/waf"
	wafState    = "/var/lib/kite-agent/waf.json"
	wafBanState = "/var/lib/kite-agent/waf-bans.json"
	geoCSV      = "/var/lib/kite-agent/geoip/dbip-country-lite.csv"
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

// --- GeoIP (DB-IP Lite, CC BY 4.0) ---

func geoPath() string {
	if fsSandbox != "" {
		return strings.TrimSuffix(fsSandbox, "/") + geoCSV
	}
	return geoCSV
}

func (e *Executor) geoUpdate(ctx context.Context) error {
	if e.DryRun {
		e.Log("[dry-run] writing a small sample country database")
		_ = os.MkdirAll(filepath.Dir(geoPath()), 0o755)
		if err := os.WriteFile(geoPath(), []byte(sampleGeo), 0o644); err != nil {
			return err
		}
		geoDB.reset()
		return nil
	}
	var data []byte
	var err error
	now := time.Now().UTC()
	for _, t := range []time.Time{now, now.AddDate(0, -1, 0)} {
		url := "https://download.db-ip.com/free/dbip-country-lite-" + t.Format("2006-01") + ".csv.gz"
		e.Log("download " + url)
		if data, err = e.fetch(ctx, url, 64<<20); err == nil {
			break
		}
	}
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return errors.New("download is not gzip")
	}
	raw, err := io.ReadAll(io.LimitReader(zr, 256<<20))
	if err != nil {
		return err
	}
	n, err := parseGeo(raw, nil)
	if err != nil || n < 100000 {
		return errors.New("the country database looks incomplete; kept the old one")
	}
	if err := e.writeFile(geoCSV, raw, 0o644); err != nil {
		return err
	}
	geoDB.reset()
	e.Log(fmt.Sprintf("country database updated: %d ranges", n))
	return nil
}

type geoRange struct {
	start, end netip.Addr
	cc         string
}

// parseGeo reads "start,end,CC" lines; fn (if set) receives each range.
func parseGeo(raw []byte, fn func(geoRange)) (int, error) {
	r := csv.NewReader(bytes.NewReader(raw))
	r.FieldsPerRecord = 3
	r.ReuseRecord = true
	n := 0
	for {
		rec, err := r.Read()
		if errors.Is(err, io.EOF) {
			return n, nil
		}
		if err != nil {
			return n, err
		}
		a, err1 := netip.ParseAddr(rec[0])
		b, err2 := netip.ParseAddr(rec[1])
		if err1 != nil || err2 != nil || a.Is4() != b.Is4() || len(rec[2]) != 2 {
			continue
		}
		n++
		if fn != nil {
			fn(geoRange{a, b, rec[2]})
		}
	}
}

var geoDB = &geoIndex{}

type geoIndex struct {
	sync.Mutex
	loaded bool
	ranges []geoRange // sorted by start
}

func (g *geoIndex) reset() {
	g.Lock()
	g.loaded, g.ranges = false, nil
	g.Unlock()
}

func (g *geoIndex) load() bool {
	g.Lock()
	defer g.Unlock()
	if g.loaded {
		return len(g.ranges) > 0
	}
	g.loaded = true
	raw, err := os.ReadFile(geoPath())
	if err != nil {
		return false
	}
	// ~700k ranges: size the slice once and share the country strings, then hand the
	// parsing garbage back to the OS (the live attack map keeps this index loaded).
	g.ranges = make([]geoRange, 0, bytes.Count(raw, []byte{'\n'})+1)
	codes := map[string]string{}
	_, _ = parseGeo(raw, func(r geoRange) {
		cc, ok := codes[r.cc]
		if !ok {
			cc = strings.Clone(r.cc)
			codes[cc] = cc
		}
		r.cc = cc
		g.ranges = append(g.ranges, r)
	})
	sort.Slice(g.ranges, func(i, j int) bool { return g.ranges[i].start.Less(g.ranges[j].start) })
	debug.FreeOSMemory()
	return len(g.ranges) > 0
}

func (g *geoIndex) country(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil || !g.load() {
		return ""
	}
	a = a.Unmap()
	i := sort.Search(len(g.ranges), func(i int) bool { return a.Less(g.ranges[i].start) }) - 1
	if i >= 0 && !g.ranges[i].end.Less(a) && g.ranges[i].cc != "ZZ" { // ZZ: reserved and private ranges
		return g.ranges[i].cc
	}
	return ""
}

func geoBlockConf(countries []string) (string, error) {
	if len(countries) == 0 {
		return "", nil
	}
	if !geoDB.load() {
		return "", errors.New("no country database yet: update it from the WAF page")
	}
	geoDB.Lock()
	defer geoDB.Unlock()
	var b strings.Builder
	for _, r := range geoDB.ranges {
		if slices.Contains(countries, r.cc) {
			for _, p := range rangePrefixes(r.start, r.end) {
				fmt.Fprintf(&b, "%s %s;\n", p, r.cc)
			}
		}
	}
	return b.String(), nil
}

// rangePrefixes splits an inclusive address range into CIDR prefixes.
func rangePrefixes(a, b netip.Addr) []netip.Prefix {
	bits := a.BitLen()
	start := new(big.Int).SetBytes(a.AsSlice())
	end := new(big.Int).SetBytes(b.AsSlice())
	one := big.NewInt(1)
	var out []netip.Prefix
	for start.Cmp(end) <= 0 && len(out) < 256 {
		size := 0
		if start.Sign() == 0 {
			size = bits
		} else {
			size = int(start.TrailingZeroBits())
		}
		span := new(big.Int).Sub(end, start)
		span.Add(span, one)
		for size > 0 && new(big.Int).Lsh(one, uint(size)).Cmp(span) > 0 {
			size--
		}
		buf := make([]byte, bits/8)
		start.FillBytes(buf)
		addr, _ := netip.AddrFromSlice(buf)
		out = append(out, netip.PrefixFrom(addr, bits-size))
		start.Add(start, new(big.Int).Lsh(one, uint(size)))
	}
	return out
}

// --- statistics ---

type wafStatsReq struct {
	Hours int      `json:"hours"`
	Sites []string `json:"sites"`
}

type wafBucket struct {
	T        int64 `json:"t"`
	Requests int   `json:"requests"`
	Blocked  int   `json:"blocked"`
}

type wafCount struct {
	Key     string `json:"key"`
	Count   int    `json:"count"`
	Country string `json:"country,omitempty"`
}

type wafEvent struct {
	LogEntry
	Site    string `json:"site"`
	Country string `json:"country,omitempty"`
}

type WAFStats struct {
	Since     int64       `json:"since"`
	Bucket    int64       `json:"bucket"`
	Requests  int         `json:"requests"`
	Blocked   int         `json:"blocked"`
	Series    []wafBucket `json:"series"`
	Rules     []wafCount  `json:"rules"`
	Sites     []wafCount  `json:"sites"`
	IPs       []wafCount  `json:"ips"`
	Countries []wafCount  `json:"countries"`
	Recent    []wafEvent  `json:"recent"`
	Geo       bool        `json:"geo"`
	Approx    bool        `json:"approx"`
	Bans      []WAFBan    `json:"bans"`
}

const maxCountLines = 2_000_000

func top(m map[string]int, n int, geo bool) []wafCount {
	out := make([]wafCount, 0, len(m))
	for k, v := range m {
		c := wafCount{Key: k, Count: v}
		if geo {
			c.Country = geoDB.country(k)
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].Count > out[j].Count || out[i].Count == out[j].Count && out[i].Key < out[j].Key
	})
	if len(out) > n {
		out = out[:n]
	}
	return out
}

// accessTime pulls the timestamp out of a combined log line without a full parse.
func accessTime(line []byte) int64 {
	i := bytes.IndexByte(line, '[')
	if i < 0 || len(line) < i+27 {
		return 0
	}
	t, err := time.Parse("02/Jan/2006:15:04:05 -0700", string(line[i+1:i+27]))
	if err != nil {
		return 0
	}
	return t.Unix()
}

func (r *RPC) wafStats(_ context.Context, req protocol.Request) (any, error) {
	var q wafStatsReq
	if err := params(req, &q); err != nil {
		return nil, err
	}
	if q.Hours != 1 && q.Hours != 24 && q.Hours != 168 && q.Hours != 720 {
		q.Hours = 24
	}
	for _, d := range q.Sites {
		if !spec.ValidDomain(d) {
			return nil, userErr("invalid website")
		}
	}
	if r.DryRun {
		return fakeWAFStats(q), nil
	}
	return computeWAFStats(q, time.Now()), nil
}

func newStats(q wafStatsReq, now time.Time) *WAFStats {
	st := &WAFStats{Bucket: int64(q.Hours) * 3600 / 24}
	st.Since = now.Unix() - int64(q.Hours)*3600
	st.Since -= st.Since % st.Bucket
	for t := st.Since; t <= now.Unix(); t += st.Bucket {
		st.Series = append(st.Series, wafBucket{T: t})
	}
	return st
}

func (st *WAFStats) slot(t int64) int {
	i := int((t - st.Since) / st.Bucket)
	if i < 0 || i >= len(st.Series) {
		return -1
	}
	return i
}

func computeWAFStats(q wafStatsReq, now time.Time) *WAFStats {
	st := newStats(q, now)
	st.Geo = geoDB.load()
	rules, sites, ips, countries := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	for _, d := range q.Sites {
		dir := spec.SiteLogRoot + "/" + d
		lines, recent := 0, 0
		_, _ = scanBack(dir+"/access.log", 0, func(line []byte, _ int64) bool {
			if lines++; lines > maxCountLines {
				st.Approx = true
				return false
			}
			t := accessTime(line)
			if t < st.Since {
				return t == 0
			}
			if i := st.slot(t); i >= 0 {
				st.Series[i].Requests++
				st.Requests++
			}
			return true
		})
		_, _ = scanBack(dir+"/waf.log", 0, func(line []byte, _ int64) bool {
			ev := parseWAFLine(line)
			if ev.Time < st.Since {
				return ev.Time == 0
			}
			i := st.slot(ev.Time)
			if i < 0 {
				return true
			}
			st.Series[i].Blocked++
			st.Blocked++
			rules[ev.Result]++
			sites[d]++
			ips[ev.IP]++
			cc := ""
			if st.Geo {
				cc = geoDB.country(ev.IP)
				if cc != "" {
					countries[cc]++
				}
			}
			if recent < 50 {
				recent++
				st.Recent = append(st.Recent, wafEvent{LogEntry: ev, Site: d, Country: cc})
			}
			return true
		})
	}
	finishStats(st, rules, sites, ips, countries)
	return st
}

func finishStats(st *WAFStats, rules, sites, ips, countries map[string]int) {
	st.Rules, st.Sites, st.IPs, st.Countries = top(rules, 20, false), top(sites, 20, false), top(ips, 20, st.Geo), top(countries, 250, false)
	sort.Slice(st.Recent, func(i, j int) bool { return st.Recent[i].Time > st.Recent[j].Time })
	if len(st.Recent) > 50 {
		st.Recent = st.Recent[:50]
	}
	if st.Recent == nil {
		st.Recent = []wafEvent{}
	}
	st.Bans = wafBans.list()
}

// --- event list: filtered and paged on the agent, newest first ---

const (
	maxEventPage  = 100
	maxEventsSeek = 10_000 // deepest event a page may reach
)

type wafEventsReq struct {
	Hours int      `json:"hours"`
	Sites []string `json:"sites"`
	Rule  string   `json:"rule"`
	Q     string   `json:"q"`
	Page  int      `json:"page"`
	Per   int      `json:"per_page"`
}

type WAFEvents struct {
	Events []wafEvent `json:"events"`
	Total  int        `json:"total"`
	Page   int        `json:"page"`
	Per    int        `json:"per_page"`
	Approx bool       `json:"approx"`
}

func (q *wafEventsReq) normalize() error {
	if q.Hours != 1 && q.Hours != 24 && q.Hours != 168 && q.Hours != 720 {
		q.Hours = 24
	}
	if q.Per < 1 || q.Per > maxEventPage {
		q.Per = 50
	}
	q.Page = max(q.Page, 1)
	if (q.Page-1)*q.Per >= maxEventsSeek {
		q.Page = (maxEventsSeek-1)/q.Per + 1
	}
	if len(q.Rule) > 32 || len(q.Q) > 200 {
		return userErr("filter too long")
	}
	q.Q = strings.ToLower(strings.TrimSpace(q.Q))
	for _, d := range q.Sites {
		if !spec.ValidDomain(d) {
			return userErr("invalid website")
		}
	}
	return nil
}

func (q *wafEventsReq) match(e wafEvent) bool {
	if q.Rule != "" && e.Result != q.Rule {
		return false
	}
	if q.Q == "" {
		return true
	}
	for _, v := range []string{e.IP, e.Path, e.Site, e.UA, e.Country} {
		if strings.Contains(strings.ToLower(v), q.Q) {
			return true
		}
	}
	return false
}

func (r *RPC) wafEvents(_ context.Context, req protocol.Request) (any, error) {
	var q wafEventsReq
	if err := params(req, &q); err != nil {
		return nil, err
	}
	if err := q.normalize(); err != nil {
		return nil, err
	}
	if r.DryRun {
		_, evs := fakeWAFData(wafStatsReq{Hours: q.Hours, Sites: q.Sites})
		return pageWAFEvents(q, evs, false), nil
	}
	return computeWAFEvents(q, time.Now()), nil
}

// computeWAFEvents counts every match but keeps only the newest page*per of each site.
func computeWAFEvents(q wafEventsReq, now time.Time) *WAFEvents {
	since := now.Unix() - int64(q.Hours)*3600
	keep := q.Page * q.Per
	geo := geoDB.load()
	var all []wafEvent
	total, approx := 0, false
	for _, d := range q.Sites {
		kept, lines := 0, 0
		_, _ = scanBack(spec.SiteLogRoot+"/"+d+"/waf.log", 0, func(line []byte, _ int64) bool {
			if lines++; lines > maxCountLines {
				approx = true
				return false
			}
			ev := parseWAFLine(line)
			if ev.Time < since {
				return ev.Time == 0
			}
			e := wafEvent{LogEntry: ev, Site: d}
			if geo {
				e.Country = geoDB.country(ev.IP)
			}
			if !q.match(e) {
				return true
			}
			total++
			if kept < keep {
				kept++
				all = append(all, e)
			}
			return true
		})
	}
	out := pageWAFEvents(q, all, approx)
	out.Total = max(out.Total, total)
	return out
}

func pageWAFEvents(q wafEventsReq, evs []wafEvent, approx bool) *WAFEvents {
	m := evs[:0:0]
	for _, e := range evs {
		if q.match(e) {
			m = append(m, e)
		}
	}
	sort.SliceStable(m, func(i, j int) bool { return m[i].Time > m[j].Time })
	out := &WAFEvents{Total: len(m), Page: q.Page, Per: q.Per, Approx: approx, Events: []wafEvent{}}
	if from := (q.Page - 1) * q.Per; from < len(m) {
		out.Events = m[from:min(from+q.Per, len(m))]
	}
	return out
}

// fakeWAFStats gives the dry-run UI believable, clearly synthetic numbers.
func fakeWAFStats(q wafStatsReq) *WAFStats {
	st, _ := fakeWAFData(q)
	return st
}

// fakeWAFData also returns every synthetic event, before the stats keep the latest 50.
func fakeWAFData(q wafStatsReq) (*WAFStats, []wafEvent) {
	now := time.Now()
	st := newStats(q, now)
	st.Geo = true
	rng := rand.New(rand.NewPCG(uint64(q.Hours), 7))
	rules, sites, ips, countries := map[string]int{}, map[string]int{}, map[string]int{}, map[string]int{}
	ruleNames := []string{"sqli", "xss", "scanner", "scanner", "bad-ua", "cc", "cc", "traversal", "region", "blacklist", "custom"}
	ccs := []string{"CN", "US", "RU", "DE", "NL", "BR", "IN", "VN", "ID", "FR", "SG", "KR", "GB", "UA", "IR"}
	pool := make([]string, 60)
	poolCC := make([]string, 60)
	for i := range pool {
		pool[i] = fmt.Sprintf("%d.%d.%d.%d", 23+rng.IntN(180), rng.IntN(255), rng.IntN(255), 1+rng.IntN(250))
		poolCC[i] = ccs[min(int(rng.ExpFloat64()*3), len(ccs)-1)]
	}
	domains := q.Sites
	if len(domains) == 0 {
		domains = []string{"example.com"}
	}
	paths := map[string]string{"sqli": "/products?id=1%20UNION%20SELECT%20password%20FROM%20users", "xss": "/search?q=%3Cscript%3Ealert(1)%3C/script%3E", "scanner": "/.env",
		"bad-ua": "/", "cc": "/api/login", "traversal": "/download?file=../../etc/passwd", "region": "/", "blacklist": "/wp-login.php", "custom": "/xmlrpc.php"}
	for i := range st.Series {
		base := 400 + rng.IntN(300) + int(250*float64(i%24)/24)
		st.Series[i].Requests = base * q.Hours / 24
		if q.Hours == 1 {
			st.Series[i].Requests = 20 + rng.IntN(40)
		}
		blocked := int(float64(st.Series[i].Requests) * (0.02 + rng.Float64()*0.06))
		if i == len(st.Series)*2/3 {
			blocked += st.Series[i].Requests / 3 // a small CC burst
		}
		st.Series[i].Blocked = blocked
		st.Requests += st.Series[i].Requests
		st.Blocked += blocked
		for k := 0; k < blocked; k++ {
			p := int(rng.ExpFloat64() * 10)
			if p >= len(pool) {
				p = rng.IntN(len(pool))
			}
			rule := ruleNames[rng.IntN(len(ruleNames))]
			if i == len(st.Series)*2/3 && k%2 == 0 {
				rule = "cc"
			}
			d := domains[rng.IntN(len(domains))]
			rules[rule]++
			sites[d]++
			ips[pool[p]]++
			countries[poolCC[p]]++
			t := st.Series[i].T + int64(rng.IntN(int(st.Bucket)))
			if t > now.Unix() {
				t = now.Unix()
			}
			if len(st.Recent) < 2000 {
				status := 403
				if rule == "cc" {
					status = 429
				}
				st.Recent = append(st.Recent, wafEvent{LogEntry: LogEntry{Time: t, IP: pool[p], Method: "GET", Path: paths[rule], Status: status, Result: rule, UA: "Mozilla/5.0 (dry-run)"}, Site: d, Country: poolCC[p]})
			}
		}
	}
	all := slices.Clone(st.Recent)
	finishStats(st, rules, sites, ips, countries)
	for i := range st.IPs {
		st.IPs[i].Country = poolCC[slices.Index(pool, st.IPs[i].Key)]
	}
	if len(st.Bans) == 0 {
		st.Bans = []WAFBan{{IP: pool[0], Until: now.Add(37 * time.Minute).Unix(), Hits: 212, Site: domains[0]}}
	}
	return st, all
}

// --- auto-ban: watches waf.log and bans IPs that keep getting blocked ---

type WAFBan struct {
	IP    string `json:"ip"`
	Until int64  `json:"until"`
	Hits  int    `json:"hits"`
	Site  string `json:"site"`
}

type wafBanner struct {
	sync.Mutex
	cfg     spec.WAFConfig
	white   []netip.Prefix
	bots    []netip.Prefix // verified search engine crawlers
	offsets map[string]int64
	hits    map[string][]int64
	bans    map[string]WAFBan
}

var wafBans = &wafBanner{offsets: map[string]int64{}, hits: map[string][]int64{}, bans: map[string]WAFBan{}}

func (w *wafBanner) configure(c spec.WAFConfig) {
	w.Lock()
	defer w.Unlock()
	w.cfg, w.white = c, nil
	for _, s := range c.Whitelist {
		if p, err := netip.ParsePrefix(s); err == nil {
			w.white = append(w.white, p)
		} else if a, err := netip.ParseAddr(s); err == nil {
			w.white = append(w.white, netip.PrefixFrom(a, a.BitLen()))
		}
	}
}

func (w *wafBanner) list() []WAFBan {
	w.Lock()
	defer w.Unlock()
	out := make([]WAFBan, 0, len(w.bans))
	for _, b := range w.bans {
		out = append(out, b)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Until > out[j].Until })
	return out
}

func (w *wafBanner) whitelisted(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil || a.Unmap().IsLoopback() {
		return true // never ban this server itself (health checks, local tools)
	}
	in := func(p netip.Prefix) bool { return p.Contains(a.Unmap()) }
	return slices.ContainsFunc(w.white, in) || slices.ContainsFunc(w.bots, in)
}

// startWAFWatcher loads saved state and reads new log lines every 2 seconds: they feed
// the live attack map and the auto-ban.
func startWAFWatcher(ctx context.Context) {
	if b, err := os.ReadFile(wafState); err == nil {
		var c spec.WAFConfig
		if json.Unmarshal(b, &c) == nil {
			wafBans.configure(c)
		}
	}
	if b, err := os.ReadFile(wafBanState); err == nil {
		var list []WAFBan
		if json.Unmarshal(b, &list) == nil {
			for _, x := range list {
				wafBans.bans[x.IP] = x
			}
		}
	}
	wafBans.loadGoodBots()
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		daily := time.NewTicker(time.Hour)
		defer daily.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-t.C:
				if changed := wafBans.tick(now); changed {
					wafBans.apply(ctx)
				}
			case <-daily.C:
				wafBans.refreshGoodBots(ctx)
			}
		}
	}()
}

func (w *wafBanner) tick(now time.Time) bool {
	w.Lock()
	defer w.Unlock()
	changed := false
	for ip, b := range w.bans {
		if b.Until <= now.Unix() {
			delete(w.bans, ip)
			changed = true
		}
	}
	a := w.cfg.AutoBan
	geo := geoDB.load()
	for _, s := range w.cfg.Sites {
		if !s.Enabled {
			continue
		}
		path := wafLogRoot + "/" + s.Domain + "/waf.log"
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		fi, _ := f.Stat()
		off, seen := w.offsets[path]
		if !seen || fi.Size() < off {
			off = fi.Size() // start at the end; restart after rotation
			if seen {
				off = 0
			}
		}
		_, _ = f.Seek(off, io.SeekStart)
		sc := bufio.NewScanner(io.LimitReader(f, 32<<20))
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		read := off
		for sc.Scan() {
			line := sc.Bytes()
			read += int64(len(line)) + 1
			ev := parseWAFLine(line)
			if ev.IP != "" && ev.Result != "" && wafFeed.room() {
				wafFeed.push(liveEvent(ev, s.Domain, geo))
			}
			if !a.Enabled {
				continue
			}
			if ev.IP == "" || ev.Result == "blacklist" || w.whitelisted(ev.IP) {
				continue
			}
			h := append(w.hits[ev.IP], ev.Time)
			cut := now.Unix() - 60
			h = slices.DeleteFunc(h, func(t int64) bool { return t < cut })
			w.hits[ev.IP] = h
			if len(h) >= a.Threshold {
				if _, banned := w.bans[ev.IP]; !banned && len(w.bans) < 50000 {
					w.bans[ev.IP] = WAFBan{IP: ev.IP, Until: now.Add(time.Duration(a.Minutes) * time.Minute).Unix(), Hits: len(h), Site: s.Domain}
					slog.Info("waf auto-ban", "ip", ev.IP, "site", s.Domain, "hits", len(h))
					changed = true
				}
				delete(w.hits, ev.IP)
			}
		}
		f.Close()
		w.offsets[path] = read
	}
	if len(w.hits) > 100000 {
		w.hits = map[string][]int64{}
	}
	return changed
}

// apply writes bans.conf and reloads nginx, keeping the old file if nginx rejects it.
func (w *wafBanner) apply(ctx context.Context) {
	list := w.list()
	var b strings.Builder
	for _, x := range list {
		fmt.Fprintf(&b, "%s 1; # until %s\n", x.IP, time.Unix(x.Until, 0).UTC().Format(time.RFC3339))
	}
	path := wafDir + "/bans.conf"
	old, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		return
	}
	if _, err := output(ctx, "nginx", "-t"); err != nil {
		_ = os.WriteFile(path, old, 0o644)
		return
	}
	_, _ = output(ctx, "systemctl", "reload", "nginx")
	if j, err := json.Marshal(list); err == nil {
		_ = os.WriteFile(wafBanState, j, 0o600)
	}
}

// unban removes an auto-ban now.
func (r *RPC) wafUnban(ctx context.Context, req protocol.Request) (any, error) {
	var q struct {
		IP string `json:"ip"`
	}
	if err := params(req, &q); err != nil {
		return nil, err
	}
	if _, err := netip.ParseAddr(q.IP); err != nil {
		return nil, userErr("invalid IP address")
	}
	wafBans.Lock()
	_, ok := wafBans.bans[q.IP]
	delete(wafBans.bans, q.IP)
	delete(wafBans.hits, q.IP)
	wafBans.Unlock()
	if ok && !r.DryRun {
		wafBans.apply(ctx)
	}
	return map[string]any{"ok": true}, nil
}

// wafGeoInfo reports whether a country database is present and how old it is.
func (r *RPC) wafGeoInfo(_ context.Context, _ protocol.Request) (any, error) {
	fi, err := os.Stat(geoPath())
	if err != nil {
		return map[string]any{"present": false}, nil
	}
	return map[string]any{"present": true, "updated": fi.ModTime().Unix(), "size": fi.Size()}, nil
}

const sampleGeo = `1.0.0.0,1.0.0.255,AU
5.0.0.0,5.255.255.255,DE
23.0.0.0,63.255.255.255,US
64.0.0.0,99.255.255.255,US
100.0.0.0,119.255.255.255,CN
120.0.0.0,139.255.255.255,ID
140.0.0.0,159.255.255.255,RU
160.0.0.0,179.255.255.255,BR
180.0.0.0,199.255.255.255,VN
200.0.0.0,209.255.255.255,IN
2001:db8::,2001:db8:ffff:ffff:ffff:ffff:ffff:ffff,NL
`

// zoneID turns a website id into an nginx zone name part (hex only).
func zoneID(id string) string { return strings.ReplaceAll(id, "-", "") }
