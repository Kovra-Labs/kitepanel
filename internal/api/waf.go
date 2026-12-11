package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// WAF settings live in the settings table as one JSON document; every change re-renders
// the whole nginx WAF on the agent (it is small) so the server always matches the panel.

const wafSettingKey = "waf"

type wafSiteSettings struct {
	Enabled bool           `json:"enabled"`
	Mode    string         `json:"mode"`
	SQLi    bool           `json:"sqli"`
	XSS     bool           `json:"xss"`
	Trav    bool           `json:"traversal"`
	Scanner bool           `json:"scanner"`
	BadUA   bool           `json:"bad_ua"`
	Region  bool           `json:"region"`
	CC      spec.WAFCC     `json:"cc"`
	Rules   []spec.WAFRule `json:"rules"`
}

type wafSettings struct {
	Sites     map[string]wafSiteSettings `json:"sites"`
	Blacklist []string                   `json:"blacklist"`
	Whitelist []string                   `json:"whitelist"`
	Countries []string                   `json:"countries"`
	AutoBan   spec.WAFAutoBan            `json:"auto_ban"`
}

func defaultWAFSite() wafSiteSettings {
	return wafSiteSettings{Mode: "block", SQLi: true, XSS: true, Trav: true, Scanner: true, BadUA: true,
		CC: spec.WAFCC{Rate: 20, Burst: 40}, Rules: []spec.WAFRule{}}
}

var wafMu sync.Mutex // serialises read-modify-write of the settings document

func (s *Server) loadWAF(ctx context.Context) (*wafSettings, error) {
	kv, err := s.store.Settings(ctx)
	if err != nil {
		return nil, err
	}
	w := &wafSettings{Sites: map[string]wafSiteSettings{}, AutoBan: spec.WAFAutoBan{Threshold: 30, Minutes: 60}}
	if raw := kv[wafSettingKey]; raw != "" {
		if err := json.Unmarshal([]byte(raw), w); err != nil {
			return nil, err
		}
	}
	for _, l := range []*[]string{&w.Blacklist, &w.Whitelist, &w.Countries} {
		if *l == nil {
			*l = []string{}
		}
	}
	return w, nil
}

// wafConfig builds the agent payload from settings and the current websites.
func (s *Server) wafConfig(ctx context.Context, w *wafSettings) (spec.WAFConfig, []string, error) {
	sites, err := s.store.ListSites(ctx, nil)
	if err != nil {
		return spec.WAFConfig{}, nil, err
	}
	c := spec.WAFConfig{Blacklist: w.Blacklist, Whitelist: w.Whitelist, Countries: w.Countries, AutoBan: w.AutoBan, Sites: []spec.WAFSite{}}
	var domains []string
	for _, x := range sites {
		ss, ok := w.Sites[x.ID]
		if !ok || !ss.Enabled {
			continue
		}
		c.Sites = append(c.Sites, spec.WAFSite{ID: x.ID, Domain: x.Domain, Enabled: true, Mode: ss.Mode, SQLi: ss.SQLi, XSS: ss.XSS, Trav: ss.Trav,
			Scanner: ss.Scanner, BadUA: ss.BadUA, Region: ss.Region, CC: ss.CC, Rules: ss.Rules})
		domains = append(domains, x.Domain)
	}
	return c, domains, nil
}

// saveWAF validates, stores and queues a sync job.
func (s *Server) saveWAF(w http.ResponseWriter, r *http.Request, set *wafSettings, op, title, action, target string) {
	ctx := r.Context()
	c, _, err := s.wafConfig(ctx, set)
	if err != nil {
		internalErr(w, r, err)
		return
	}
	if err := c.Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(set)
	if err := s.store.SetSettings(ctx, map[string]string{wafSettingKey: string(raw)}); err != nil {
		internalErr(w, r, err)
		return
	}
	u := userFrom(ctx)
	job, err := s.queueJob(ctx, &u.ID, nil, spec.ActionWAF, title, "", spec.WAFJob{Op: op, Config: c})
	if err != nil {
		jobErr(w, r, err)
		return
	}
	s.audit(r, action, truncate(target, 500))
	writeJSON(w, 202, job)
}

func (s *Server) getWAF(w http.ResponseWriter, r *http.Request) {
	set, err := s.loadWAF(r.Context())
	if err != nil {
		internalErr(w, r, err)
		return
	}
	sites, err := s.store.ListSites(r.Context(), nil)
	if err != nil {
		internalErr(w, r, err)
		return
	}
	type siteRow struct {
		ID     string `json:"id"`
		Domain string `json:"domain"`
		wafSiteSettings
	}
	rows := []siteRow{}
	for _, x := range sites {
		ss, ok := set.Sites[x.ID]
		if !ok {
			ss = defaultWAFSite()
		}
		if ss.Rules == nil {
			ss.Rules = []spec.WAFRule{}
		}
		rows = append(rows, siteRow{ID: x.ID, Domain: x.Domain, wafSiteSettings: ss})
	}
	var geo json.RawMessage
	if data, code, _ := s.agentFS(r.Context(), protocol.ReqWAFGeo, map[string]any{}); code == 0 {
		geo = data
	}
	writeJSON(w, 200, map[string]any{"sites": rows, "blacklist": set.Blacklist, "whitelist": set.Whitelist, "countries": set.Countries,
		"auto_ban": set.AutoBan, "geo": geo})
}

func (s *Server) putWAFSite(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "website not found")
		return
	}
	var in wafSiteSettings
	if !readJSONLimit(w, r, &in, 256<<10) {
		return
	}
	site, err := s.store.SiteByID(r.Context(), id)
	if err != nil {
		writeErr(w, 404, "website not found")
		return
	}
	if in.Rules == nil {
		in.Rules = []spec.WAFRule{}
	}
	// Validate as the agent will, with this site's identity.
	if err := (spec.WAFSite{ID: id, Domain: site.Domain, Mode: in.Mode, CC: in.CC, Rules: in.Rules}).Validate(); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	wafMu.Lock()
	defer wafMu.Unlock()
	set, err := s.loadWAF(r.Context())
	if err != nil {
		internalErr(w, r, err)
		return
	}
	set.Sites[id] = in
	state := "off"
	if in.Enabled {
		state = "on, " + in.Mode
	}
	s.saveWAF(w, r, set, "sync", "WAF for "+site.Domain, "waf.site", site.Domain+": "+state)
}

func cleanList(in []string, upper bool) []string {
	out := []string{}
	for _, v := range in {
		v = strings.TrimSpace(v)
		if upper {
			v = strings.ToUpper(v)
		}
		if v != "" && !slices.Contains(out, v) {
			out = append(out, v)
		}
	}
	return out
}

func (s *Server) putWAFGlobal(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Blacklist []string        `json:"blacklist"`
		Whitelist []string        `json:"whitelist"`
		Countries []string        `json:"countries"`
		AutoBan   spec.WAFAutoBan `json:"auto_ban"`
	}
	if !readJSONLimit(w, r, &in, 2<<20) {
		return
	}
	wafMu.Lock()
	defer wafMu.Unlock()
	set, err := s.loadWAF(r.Context())
	if err != nil {
		internalErr(w, r, err)
		return
	}
	set.Blacklist, set.Whitelist, set.Countries, set.AutoBan = cleanList(in.Blacklist, false), cleanList(in.Whitelist, false), cleanList(in.Countries, true), in.AutoBan
	// Never let the admin's own address end up blocked.
	if ip := s.clientIP(r); slices.Contains(set.Blacklist, ip) {
		writeErr(w, 400, "your own IP address ("+ip+") is in the block list")
		return
	}
	s.saveWAF(w, r, set, "sync", "WAF global settings", "waf.global",
		"block "+strconv.Itoa(len(set.Blacklist))+", allow "+strconv.Itoa(len(set.Whitelist))+", countries "+strings.Join(set.Countries, ","))
}

// blockIP adds one address to the block list (from the report screens).
func (s *Server) wafBlockIP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IP string `json:"ip"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	in.IP = strings.TrimSpace(in.IP)
	if !spec.ValidIPOrCIDR(in.IP) {
		writeErr(w, 400, "invalid IP address")
		return
	}
	if in.IP == s.clientIP(r) {
		writeErr(w, 400, "that is your own IP address")
		return
	}
	wafMu.Lock()
	defer wafMu.Unlock()
	set, err := s.loadWAF(r.Context())
	if err != nil {
		internalErr(w, r, err)
		return
	}
	if !slices.Contains(set.Blacklist, in.IP) {
		set.Blacklist = append(set.Blacklist, in.IP)
	}
	s.saveWAF(w, r, set, "sync", "WAF: block "+in.IP, "waf.block", in.IP)
}

func (s *Server) wafGeoUpdate(w http.ResponseWriter, r *http.Request) {
	wafMu.Lock()
	defer wafMu.Unlock()
	set, err := s.loadWAF(r.Context())
	if err != nil {
		internalErr(w, r, err)
		return
	}
	s.saveWAF(w, r, set, "geoip", "Update country database", "waf.geoip", "DB-IP Lite")
}

func (s *Server) wafStats(w http.ResponseWriter, r *http.Request) {
	set, err := s.loadWAF(r.Context())
	if err != nil {
		internalErr(w, r, err)
		return
	}
	_, domains, err := s.wafConfig(r.Context(), set)
	if err != nil {
		internalErr(w, r, err)
		return
	}
	hours, _ := strconv.Atoi(r.URL.Query().Get("hours"))
	if domains == nil {
		domains = []string{}
	}
	if data, ok := s.fileCall(w, r, protocol.ReqWAFStats, map[string]any{"hours": hours, "sites": domains}); ok {
		writeRaw(w, data)
	}
}

// wafEvents lists blocked requests on protected websites, filtered and paged by the agent.
func (s *Server) wafEvents(w http.ResponseWriter, r *http.Request) {
	set, err := s.loadWAF(r.Context())
	if err != nil {
		internalErr(w, r, err)
		return
	}
	_, domains, err := s.wafConfig(r.Context(), set)
	if err != nil {
		internalErr(w, r, err)
		return
	}
	if domains == nil {
		domains = []string{}
	}
	q := r.URL.Query()
	hours, _ := strconv.Atoi(q.Get("hours"))
	page, _ := strconv.Atoi(q.Get("page"))
	per, _ := strconv.Atoi(q.Get("per_page"))
	rule, search := q.Get("rule"), q.Get("q")
	if len(rule) > 32 || len(search) > 200 {
		writeErr(w, 400, "filter too long")
		return
	}
	p := map[string]any{"hours": hours, "sites": domains, "rule": rule, "q": search, "page": page, "per_page": per}
	if data, ok := s.fileCall(w, r, protocol.ReqWAFEvents, p); ok {
		writeRaw(w, data)
	}
}

func (s *Server) wafUnban(w http.ResponseWriter, r *http.Request) {
	var in struct {
		IP string `json:"ip"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	if data, ok := s.fileCall(w, r, protocol.ReqWAFUnban, map[string]any{"ip": in.IP}); ok {
		s.audit(r, "waf.unban", in.IP)
		writeRaw(w, data)
	}
}

// wafTestBusy allows one WAF test at a time.
var wafTestBusy sync.Mutex

// wafTest sends harmless attack samples from the server to one protected website.
func (s *Server) wafTest(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SiteID string `json:"site_id"`
	}
	if !readJSON(w, r, &in) {
		return
	}
	site, err := s.store.SiteByID(r.Context(), in.SiteID)
	if err != nil {
		writeErr(w, 404, "website not found")
		return
	}
	set, err := s.loadWAF(r.Context())
	if err != nil {
		internalErr(w, r, err)
		return
	}
	if !set.Sites[site.ID].Enabled {
		writeErr(w, 400, "the WAF is off on this website")
		return
	}
	if !wafTestBusy.TryLock() {
		writeErr(w, 429, "a WAF test is already running")
		return
	}
	defer wafTestBusy.Unlock()
	if data, ok := s.fileCall(w, r, protocol.ReqWAFTest, map[string]any{"site": site.Domain}); ok {
		s.audit(r, "waf.test", site.Domain)
		writeRaw(w, data)
	}
}

// wafLive tells the attack map where the server is: the country of the address the
// panel was opened with, else of the server's own public address.
func (s *Server) wafLive(w http.ResponseWriter, r *http.Request) {
	ips := []string{}
	host := r.Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		ips = append(ips, a.String())
	} else if spec.ValidDomain(host) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		addrs, _ := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		cancel()
		for _, a := range addrs[:min(len(addrs), 4)] {
			ips = append(ips, a.Unmap().String())
		}
	}
	if data, ok := s.fileCall(w, r, protocol.ReqWAFLocate, map[string]any{"ips": ips}); ok {
		writeRaw(w, data)
	}
}

const wafSyncedKey = "waf.synced_version"

// syncWAF re-renders the WAF files on the server from the stored settings (system job).
func (s *Server) syncWAF(ctx context.Context, w *wafSettings) error {
	c, _, err := s.wafConfig(ctx, w)
	if err != nil {
		return err
	}
	if err := c.Validate(); err != nil {
		return err
	}
	_, err = s.queueJob(ctx, nil, nil, spec.ActionWAF, "Sync WAF", "", spec.WAFJob{Op: "sync", Config: c})
	return err
}

// forgetWAFSite drops a deleted website's WAF settings and re-syncs, so its shared maps
// and rate-limit zone leave the server too.
func (s *Server) forgetWAFSite(ctx context.Context, siteID string) {
	wafMu.Lock()
	defer wafMu.Unlock()
	w, err := s.loadWAF(ctx)
	if err != nil {
		return
	}
	if _, ok := w.Sites[siteID]; !ok {
		return
	}
	delete(w.Sites, siteID)
	raw, _ := json.Marshal(w)
	if s.store.SetSettings(ctx, map[string]string{wafSettingKey: string(raw)}) != nil {
		return
	}
	if err := s.syncWAF(ctx, w); err != nil {
		slog.Error("waf sync after site delete", "err", err)
	}
}

// resyncWAF re-renders the WAF once per panel version, so fixes to its nginx files
// reach servers that were configured earlier. Only when the WAF has been set up.
func (s *Server) resyncWAF(ctx context.Context) {
	wafMu.Lock()
	defer wafMu.Unlock()
	kv, err := s.store.Settings(ctx)
	if err != nil || kv[wafSyncedKey] == s.version {
		return
	}
	if kv[wafSettingKey] != "" {
		w, err := s.loadWAF(ctx)
		if err != nil || s.syncWAF(ctx, w) != nil {
			return
		}
	}
	_ = s.store.SetSettings(ctx, map[string]string{wafSyncedKey: s.version})
}

// The country database (DB-IP Lite) is published monthly. It is downloaded as soon as
// the agent is online and refreshed each month; a failed try waits 6 hours.
var geoAuto struct {
	sync.Mutex
	last time.Time
}

// geoDue reports whether a database updated at (0 = none) should be refreshed now.
func geoDue(updated int64, now time.Time) bool {
	if updated == 0 {
		return true
	}
	u := time.Unix(updated, 0).UTC()
	now = now.UTC()
	// The new month's file is out after the 1st; wait until the 3rd to be safe.
	return now.Sub(u) > 40*24*time.Hour || (u.Year() != now.Year() || u.Month() != now.Month()) && now.Day() >= 3
}

func (s *Server) autoGeoIP(ctx context.Context) {
	geoAuto.Lock()
	defer geoAuto.Unlock()
	if time.Since(geoAuto.last) < 6*time.Hour {
		return
	}
	data, code, _ := s.agentFS(ctx, protocol.ReqWAFGeo, map[string]any{})
	if code != 0 {
		return // agent offline: the next connect retries
	}
	var info struct {
		Present bool  `json:"present"`
		Updated int64 `json:"updated"`
	}
	if json.Unmarshal(data, &info) != nil || (info.Present && !geoDue(info.Updated, time.Now())) {
		return
	}
	geoAuto.last = time.Now()
	wafMu.Lock()
	defer wafMu.Unlock()
	w, err := s.loadWAF(ctx)
	if err != nil {
		return
	}
	c, _, err := s.wafConfig(ctx, w)
	if err != nil || c.Validate() != nil {
		return
	}
	if _, err := s.queueJob(ctx, nil, nil, spec.ActionWAF, "Update country database (automatic)", "", spec.WAFJob{Op: "geoip", Config: c}); err != nil {
		slog.Warn("automatic country database update", "err", err)
	}
}
