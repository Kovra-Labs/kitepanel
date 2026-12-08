package agent

import (
	"context"
	"sync"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

// SiteTraffic is a website's last 24 hours of requests, one bucket per hour (oldest first).
type SiteTraffic struct {
	Requests int   `json:"requests"`
	Errors   int   `json:"errors"` // 5xx
	Series   []int `json:"series"`
	Approx   bool  `json:"approx,omitempty"`
}

const (
	trafficHours    = 24
	trafficMaxLines = 500_000 // per website, keeps the list page fast on busy sites
	trafficTTL      = time.Minute
)

var trafficCache = struct {
	sync.Mutex
	m map[string]trafficEntry
}{m: map[string]trafficEntry{}}

type trafficEntry struct {
	at time.Time
	t  *SiteTraffic
}

// computeTraffic reads the current and previous access logs backwards until 24 hours ago.
func computeTraffic(domain string, now time.Time) *SiteTraffic {
	since := now.Unix() - trafficHours*3600
	since -= since % 3600
	t := &SiteTraffic{Series: make([]int, trafficHours+1)}
	lines := 0
	base := siteStatsRoot + "/" + domain + "/access.log"
	for _, name := range []string{base, base + ".1"} {
		old := false
		_, _ = scanBack(name, 0, func(l []byte, _ int64) bool {
			if lines++; lines > trafficMaxLines {
				t.Approx = true
				return false
			}
			e, ok := parseAccess(string(l))
			if !ok {
				return true
			}
			if e.Time < since {
				old = true
				return false
			}
			if i := int((e.Time - since) / 3600); i < len(t.Series) {
				t.Series[i]++
				t.Requests++
				if e.Status >= 500 {
					t.Errors++
				}
			}
			return true
		})
		if old || t.Approx {
			break
		}
	}
	return t
}

func fakeTraffic(domain string, now time.Time) *SiteTraffic {
	st := fakeSiteStats(domain, trafficHours, now)
	t := &SiteTraffic{}
	for _, b := range st.Series {
		t.Series = append(t.Series, b.Requests)
		t.Requests += b.Requests
		t.Errors += b.Errors
	}
	return t
}

func (r *RPC) siteTraffic(_ context.Context, req protocol.Request) (any, error) {
	var q struct {
		Domains []string `json:"domains"`
	}
	if err := params(req, &q); err != nil {
		return nil, err
	}
	if len(q.Domains) > 1000 {
		return nil, userErr("too many websites")
	}
	now := time.Now()
	out := map[string]*SiteTraffic{}
	for _, d := range q.Domains {
		d = spec.NormalizeDomain(d)
		if !spec.ValidDomain(d) {
			return nil, userErr("invalid website")
		}
		trafficCache.Lock()
		c, ok := trafficCache.m[d]
		trafficCache.Unlock()
		if ok && now.Sub(c.at) < trafficTTL {
			out[d] = c.t
			continue
		}
		t := map[bool]func(string, time.Time) *SiteTraffic{true: fakeTraffic, false: computeTraffic}[r.DryRun](d, now)
		trafficCache.Lock()
		for k, v := range trafficCache.m {
			if now.Sub(v.at) > 10*trafficTTL {
				delete(trafficCache.m, k) // deleted websites
			}
		}
		trafficCache.m[d] = trafficEntry{now, t}
		trafficCache.Unlock()
		out[d] = t
	}
	return out, nil
}
