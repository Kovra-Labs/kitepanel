package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"fmt"
	mrand "math/rand/v2"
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

// --- live feed: the watcher adds what the WAF logs, the session sends it every 2 seconds ---

const wafLiveMaxAge = 10 // seconds: older events (e.g. queued while offline) are not "live"

type wafLiveFeed struct {
	sync.Mutex
	buf     []protocol.WAFLiveEvent
	dropped int
}

var wafFeed = &wafLiveFeed{}

// room reports whether another event fits; a full batch only counts the rest.
func (f *wafLiveFeed) room() bool {
	f.Lock()
	defer f.Unlock()
	if len(f.buf) < protocol.MaxWAFLive {
		return true
	}
	f.dropped++
	return false
}

func (f *wafLiveFeed) push(e protocol.WAFLiveEvent) {
	f.Lock()
	defer f.Unlock()
	if len(f.buf) < protocol.MaxWAFLive {
		f.buf = append(f.buf, e)
	} else {
		f.dropped++
	}
}

func (f *wafLiveFeed) drain(now time.Time) (protocol.WAFLive, bool) {
	f.Lock()
	defer f.Unlock()
	cut := now.Unix() - wafLiveMaxAge
	evs := slices.DeleteFunc(f.buf, func(e protocol.WAFLiveEvent) bool { return e.T < cut })
	out := protocol.WAFLive{Events: slices.Clone(evs), Dropped: f.dropped}
	f.buf, f.dropped = f.buf[:0], 0
	return out, len(out.Events) > 0 || out.Dropped > 0
}

// wafTestMarker tags the requests of a WAF test in the query string.
const wafTestMarker = "kp_waf_test="

func liveEvent(ev LogEntry, site string, geo bool) protocol.WAFLiveEvent {
	e := protocol.WAFLiveEvent{T: ev.Time, IP: ev.IP, Site: site, Rule: ev.Result, Method: ev.Method, Path: ev.Path, Status: ev.Status}
	// Only the panel's own test (from this server) counts: anyone can put the marker in a URL.
	if a, err := netip.ParseAddr(ev.IP); err == nil && a.Unmap().IsLoopback() {
		e.Test = strings.Contains(ev.Path, wafTestMarker)
	}
	if geo {
		e.Country = geoDB.country(ev.IP)
	}
	return e
}

// fakeWAFLive feeds the dry-run attack map with a few clearly synthetic events.
func fakeWAFLive(rng *mrand.Rand, now time.Time) {
	rules := []string{"sqli", "xss", "scanner", "scanner", "bad-ua", "cc", "cc", "traversal", "region", "blacklist", "custom"}
	ccs := []string{"CN", "US", "RU", "DE", "NL", "BR", "IN", "VN", "ID", "FR", "SG", "KR", "GB", "UA", "IR", "HK"}
	paths := map[string]string{"sqli": "/products?id=1%20UNION%20SELECT%20password%20FROM%20users", "xss": "/search?q=%3Cscript%3Ealert(1)%3C/script%3E",
		"scanner": "/.env", "bad-ua": "/", "cc": "/api/login", "traversal": "/download?file=../../etc/passwd", "region": "/", "blacklist": "/wp-login.php", "custom": "/xmlrpc.php"}
	sites := wafBans.enabledDomains()
	if len(sites) == 0 {
		sites = []string{"example.com"}
	}
	n := rng.IntN(4)
	if rng.IntN(20) == 0 {
		n += 15 // a short flood now and then
	}
	for range n {
		r := rules[rng.IntN(len(rules))]
		status := 403
		if r == "cc" {
			status = 429
		}
		wafFeed.push(protocol.WAFLiveEvent{T: now.Unix(), IP: fmt.Sprintf("%d.%d.%d.%d", 23+rng.IntN(180), rng.IntN(255), rng.IntN(255), 1+rng.IntN(250)),
			Country: ccs[min(int(rng.ExpFloat64()*4), len(ccs)-1)], Site: sites[rng.IntN(len(sites))], Rule: r, Method: "GET", Path: paths[r], Status: status})
	}
}

func (w *wafBanner) enabledDomains() []string {
	w.Lock()
	defer w.Unlock()
	var out []string
	for _, s := range w.cfg.Sites {
		if s.Enabled {
			out = append(out, s.Domain)
		}
	}
	return out
}

func (w *wafBanner) site(domain string) (spec.WAFSite, bool) {
	w.Lock()
	defer w.Unlock()
	for _, s := range w.cfg.Sites {
		if s.Enabled && s.Domain == domain {
			return s, true
		}
	}
	return spec.WAFSite{}, false
}

// allowListed reports whether the WAF allow list (not the crawler list) covers ip.
func (w *wafBanner) allowListed(ip string) bool {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	w.Lock()
	defer w.Unlock()
	return slices.ContainsFunc(w.white, func(p netip.Prefix) bool { return p.Contains(a) })
}

// --- WAF test: harmless samples of each attack class, sent from this server to itself ---

type wafProbe struct {
	Rule    string `json:"rule"` // the class it should trigger; "" for the normal request
	Method  string `json:"method"`
	Path    string `json:"path"`
	UA      string `json:"-"`
	Enabled bool   `json:"enabled"`         // the class is on for this website
	Status  int    `json:"status"`          // 0: no answer
	Logged  string `json:"logged"`          // rule the WAF logged, "" when none
	Error   string `json:"error,omitempty"` // why there was no answer
}

type WAFTest struct {
	Site        string     `json:"site"`
	Mode        string     `json:"mode"`        // block | log
	Scheme      string     `json:"scheme"`      // https | http
	AllowListed bool       `json:"allowlisted"` // 127.0.0.1 is on the allow list: nothing can be blocked
	Probes      []wafProbe `json:"probes"`
}

const wafTestUA = "Mozilla/5.0 (KitePanel WAF test)"

func wafTestProbes(s spec.WAFSite) []wafProbe {
	return []wafProbe{
		{Rule: "", Path: "/", UA: wafTestUA, Enabled: true},
		{Rule: "sqli", Path: "/?id=1%20UNION%20SELECT%20NULL,NULL--", UA: wafTestUA, Enabled: s.SQLi},
		{Rule: "xss", Path: "/?q=%3Cscript%3Ealert(1)%3C/script%3E", UA: wafTestUA, Enabled: s.XSS},
		{Rule: "traversal", Path: "/?file=../../etc/passwd", UA: wafTestUA, Enabled: s.Trav},
		{Rule: "scanner", Path: "/.env", UA: wafTestUA, Enabled: s.Scanner},
		{Rule: "bad-ua", Path: "/", UA: "sqlmap/1.8 (KitePanel WAF test)", Enabled: s.BadUA},
	}
}

// withMarker adds the test tag: kp_waf_test=<nonce>.<probe index>.
func withMarker(path, nonce string, i int) string {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	return path + sep + wafTestMarker + nonce + "." + strconv.Itoa(i)
}

// loopbackClient sends every request to this server's nginx, whatever the host name says.
// Certificates are not checked: the connection never leaves the machine.
func loopbackClient() *http.Client {
	d := &net.Dialer{Timeout: time.Second}
	return &http.Client{
		Timeout: 1500 * time.Millisecond,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				_, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				return d.DialContext(ctx, "tcp4", "127.0.0.1:"+port)
			},
			TLSClientConfig:   &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // loopback self-test
			DisableKeepAlives: true,
			ForceAttemptHTTP2: false,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (r *RPC) wafTest(ctx context.Context, req protocol.Request) (any, error) {
	var q struct {
		Site string `json:"site"`
	}
	if err := params(req, &q); err != nil {
		return nil, err
	}
	if !spec.ValidDomain(q.Site) {
		return nil, userErr("invalid website")
	}
	s, ok := wafBans.site(q.Site)
	if !ok && !r.DryRun {
		return nil, userErr("the WAF is off on this website")
	}
	if !ok {
		s = spec.WAFSite{Domain: q.Site, Mode: "block", SQLi: true, XSS: true, Trav: true, Scanner: true, BadUA: true}
	}
	out := &WAFTest{Site: q.Site, Mode: s.Mode, Scheme: "https", AllowListed: wafBans.allowListed("127.0.0.1"), Probes: wafTestProbes(s)}
	for i := range out.Probes {
		out.Probes[i].Method = "GET"
	}
	if r.DryRun {
		fakeWAFTest(out, time.Now())
		return out, nil
	}
	nonce := strings.ToLower(rand.Text()[:12])
	c := loopbackClient()
	send := func(i int) {
		p := &out.Probes[i]
		hreq, err := http.NewRequestWithContext(ctx, p.Method, out.Scheme+"://"+q.Site+withMarker(p.Path, nonce, i), nil)
		if err != nil {
			p.Error = "invalid request"
			return
		}
		hreq.Header.Set("User-Agent", p.UA)
		res, err := c.Do(hreq)
		if err != nil {
			p.Error = "no answer from the website"
			return
		}
		res.Body.Close()
		p.Status = res.StatusCode
	}
	// The normal request picks the scheme: HTTPS when the website answers it, else HTTP.
	send(0)
	if out.Probes[0].Status == 0 {
		out.Scheme = "http"
		out.Probes[0].Error = ""
		send(0)
	}
	for i := 1; i < len(out.Probes); i++ {
		if ctx.Err() != nil {
			break
		}
		send(i)
	}
	// nginx writes the log line after the answer: give it a moment.
	want := 0
	for _, p := range out.Probes {
		if p.Enabled && p.Rule != "" && p.Status != 0 {
			want++
		}
	}
	for try := 0; try < 8; try++ {
		if readTestLog(q.Site, nonce, out.Probes) >= want {
			break
		}
		select {
		case <-ctx.Done():
			return out, nil
		case <-time.After(200 * time.Millisecond):
		}
	}
	return out, nil
}

// readTestLog fills Logged from the website's waf.log and returns how many probes it found.
func readTestLog(domain, nonce string, probes []wafProbe) int {
	tag := []byte(wafTestMarker + nonce + ".")
	found, lines := 0, 0
	_, _ = scanBack(wafLogRoot+"/"+domain+"/waf.log", 0, func(line []byte, _ int64) bool {
		if lines++; lines > 5000 {
			return false
		}
		i := bytes.Index(line, tag)
		if i < 0 {
			return true
		}
		rest := line[i+len(tag):]
		end := bytes.IndexFunc(rest, func(r rune) bool { return r < '0' || r > '9' })
		if end < 0 {
			end = len(rest)
		}
		n, err := strconv.Atoi(string(rest[:end]))
		if err != nil || n < 0 || n >= len(probes) || probes[n].Logged != "" {
			return true
		}
		if ev := parseWAFLine(line); ev.Result != "" {
			probes[n].Logged = ev.Result
			found++
		}
		return true
	})
	return found
}

// fakeWAFTest answers as a working WAF would, and shows the samples on the dry-run map.
func fakeWAFTest(t *WAFTest, now time.Time) {
	for i := range t.Probes {
		p := &t.Probes[i]
		switch {
		case p.Rule == "":
			p.Status = 200
		case !p.Enabled:
			p.Status = 200
		default:
			p.Logged, p.Status = p.Rule, 403
			wafFeed.push(protocol.WAFLiveEvent{T: now.Unix(), IP: "127.0.0.1", Site: t.Site, Rule: p.Rule, Method: p.Method,
				Path: withMarker(p.Path, "dryrun", i), Status: 403, Test: true})
		}
	}
}

// --- server location for the attack map ---

// wafLocate returns the country of the first public address that has one: the
// addresses the panel was opened with first, then this server's own interfaces.
func (r *RPC) wafLocate(_ context.Context, req protocol.Request) (any, error) {
	var q struct {
		IPs []string `json:"ips"`
	}
	if err := params(req, &q); err != nil {
		return nil, err
	}
	if len(q.IPs) > 8 {
		return nil, userErr("too many addresses")
	}
	if r.DryRun {
		return map[string]any{"country": "SG", "geo": true}, nil
	}
	if !geoDB.load() {
		return map[string]any{"country": "", "geo": false}, nil
	}
	cands := []netip.Addr{}
	for _, s := range q.IPs {
		if a, err := netip.ParseAddr(s); err == nil {
			cands = append(cands, a.Unmap())
		}
	}
	if addrs, err := net.InterfaceAddrs(); err == nil {
		for _, x := range addrs {
			if p, err := netip.ParsePrefix(x.String()); err == nil {
				cands = append(cands, p.Addr().Unmap())
			}
		}
	}
	for _, a := range cands {
		if !a.IsGlobalUnicast() || a.IsPrivate() {
			continue
		}
		if cc := geoDB.country(a.String()); cc != "" {
			return map[string]any{"country": cc, "geo": true}, nil
		}
	}
	return map[string]any{"country": "", "geo": true}, nil
}
