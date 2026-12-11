package agent

import (
	"bytes"
	"context"
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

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
