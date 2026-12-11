package agent

import (
	"context"
	"fmt"
	mrand "math/rand/v2"
	"net"
	"net/netip"
	"slices"
	"sync"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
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

func liveEvent(ev LogEntry, site string, geo bool) protocol.WAFLiveEvent {
	e := protocol.WAFLiveEvent{T: ev.Time, IP: ev.IP, Site: site, Rule: ev.Result, Method: ev.Method, Path: ev.Path, Status: ev.Status}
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
