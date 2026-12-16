package store

import (
	"context"
	"fmt"
	"testing"
)

func wafStore(t *testing.T) *Store {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestWAFEventsFilterAndPage(t *testing.T) {
	st, ctx := wafStore(t), context.Background()
	var evs []WAFEvent
	// 120 newer scanner hits push the single bot hit out of any "latest 50" list.
	for i := range 120 {
		evs = append(evs, WAFEvent{Time: int64(100_000 + i), IP: "198.51.100.1", Path: "/.env", Rule: "scanner", Hits: 1})
	}
	if err := st.SaveWAFChunk(ctx, "a.test", "waf", WAFChunk{Events: evs}, nil); err != nil {
		t.Fatal(err)
	}
	st.SaveWAFChunk(ctx, "b.test", "waf", WAFChunk{Events: []WAFEvent{{Time: 99_000, IP: "203.0.113.9", Path: "/", Rule: "bad-ua", UA: "sqlmap/1.7", Country: "NL", Hits: 3}}}, nil)
	both := []string{"a.test", "b.test"}
	if out, total, _, err := st.ListWAFEvents(ctx, WAFEventFilter{Sites: both, Rule: "bad-ua", Limit: 50}); err != nil || total != 1 || out[0].IP != "203.0.113.9" || out[0].Hits != 3 || out[0].Site != "b.test" {
		t.Fatalf("rule filter: %+v %d %v", out, total, err)
	}
	if _, total, _, _ := st.ListWAFEvents(ctx, WAFEventFilter{Sites: both, Q: "SQLMAP", Limit: 50}); total != 1 {
		t.Fatalf("search: %d", total)
	}
	// LIKE wildcards in a search are literal.
	if _, total, _, _ := st.ListWAFEvents(ctx, WAFEventFilter{Sites: both, Q: "%", Limit: 50}); total != 0 {
		t.Fatalf("wildcard search matched %d", total)
	}
	out, total, _, _ := st.ListWAFEvents(ctx, WAFEventFilter{Sites: both, Limit: 50, Offset: 100})
	if total != 121 || len(out) != 21 || out[0].Time != 100_019 || out[20].Rule != "bad-ua" {
		t.Fatalf("page 3: total %d, %d events", total, len(out))
	}
	// Websites the caller may not see stay out, and none at all means nothing.
	if _, total, _, _ := st.ListWAFEvents(ctx, WAFEventFilter{Sites: []string{"b.test"}, Limit: 50}); total != 1 {
		t.Fatalf("site filter: %d", total)
	}
	if _, total, _, _ := st.ListWAFEvents(ctx, WAFEventFilter{Limit: 50}); total != 0 {
		t.Fatalf("no sites: %d", total)
	}
	top, _ := st.WAFTop(ctx, both, "ip", 0, true, 5)
	if len(top) != 2 || top[0].Key != "198.51.100.1" || top[0].Count != 120 || top[1].Country != "NL" {
		t.Fatalf("top from events: %+v", top)
	}
}

func TestWAFChunkCursorAndFold(t *testing.T) {
	st, ctx := wafStore(t), context.Background()
	day := int64(20_000 * WAFDay)
	// Two days of traffic: 10 requests every 5 minutes, one block an hour from a rotating IP.
	for h := int64(0); h < 48; h++ {
		req := map[int64]int{}
		for m := int64(0); m < 12; m++ {
			req[day+h*WAFHour+m*WAFFine] = 10
		}
		ev := []WAFEvent{{Time: day + h*WAFHour + 30, IP: fmt.Sprintf("198.51.100.%d", h%3), Country: "DE", Rule: "sqli", Hits: 1}}
		if err := st.SaveWAFChunk(ctx, "a.test", "waf", WAFChunk{Events: ev, Requests: req}, &WAFCursor{Inode: 42, Pos: h}); err != nil {
			t.Fatal(err)
		}
	}
	if c, _ := st.WAFCursor(ctx, "a.test", "waf"); c.Inode != 42 || c.Pos != 47 || c.Imported {
		t.Fatalf("cursor: %+v", c)
	}
	st.MarkWAFImported(ctx, "a.test", "waf")
	if c, _ := st.WAFCursor(ctx, "a.test", "waf"); !c.Imported || c.Pos != 47 {
		t.Fatalf("imported: %+v", c)
	}
	sum := func() (req, blk int) {
		b, err := st.WAFSeries(ctx, []string{"a.test"}, 0, WAFDay)
		if err != nil {
			t.Fatal(err)
		}
		for _, x := range b {
			req, blk = req+x.Requests, blk+x.Blocked
		}
		return
	}
	r0, b0 := sum()
	if r0 != 48*12*10 || b0 != 48 {
		t.Fatalf("before fold: %d %d", r0, b0)
	}
	topBefore, _ := st.WAFTop(ctx, []string{"a.test"}, "rule", 0, false, 5)
	// Five days later both days are folded; totals and summaries must not change.
	if err := st.FoldWAF(ctx, day+7*WAFDay); err != nil {
		t.Fatal(err)
	}
	if r, b := sum(); r != r0 || b != b0 {
		t.Fatalf("after fold: %d %d", r, b)
	}
	var fine, hourKeys int
	st.DB.QueryRow(`SELECT COUNT(*) FROM waf_series WHERE span=?`, WAFFine).Scan(&fine)
	st.DB.QueryRow(`SELECT COUNT(*) FROM waf_keys WHERE span=?`, WAFHour).Scan(&hourKeys)
	if fine != 0 || hourKeys != 0 {
		t.Fatalf("not folded: %d fine rows, %d hourly keys", fine, hourKeys)
	}
	top, _ := st.WAFTop(ctx, []string{"a.test"}, "rule", 0, false, 5)
	ips, _ := st.WAFTop(ctx, []string{"a.test"}, "ip", 0, false, 5)
	if len(top) != 1 || top[0].Count != topBefore[0].Count || len(ips) != 3 || ips[0].Count != 16 || ips[0].Country != "DE" {
		t.Fatalf("summary after fold: %+v %+v", top, ips)
	}
	// Folding again changes nothing; events are never folded or removed.
	st.FoldWAF(ctx, day+8*WAFDay)
	if r, b := sum(); r != r0 || b != b0 {
		t.Fatal("second fold changed the totals")
	}
	if _, total, _, _ := st.ListWAFEvents(ctx, WAFEventFilter{Sites: []string{"a.test"}, Limit: 1}); total != 48 {
		t.Fatalf("events after fold: %d", total)
	}
}

func TestWAFFoldKeepsTopIPs(t *testing.T) {
	st, ctx := wafStore(t), context.Background()
	day := int64(20_000 * WAFDay)
	var ev []WAFEvent
	for i := range WAFKeepIPs + 50 {
		n := 1
		if i == 7 {
			n = 500
		}
		ev = append(ev, WAFEvent{Time: day + 60, IP: fmt.Sprintf("10.%d.%d.1", i/250, i%250), Rule: "cc", Hits: n})
	}
	st.SaveWAFChunk(ctx, "a.test", "waf", WAFChunk{Events: ev}, nil)
	st.FoldWAF(ctx, day+5*WAFDay)
	var n int
	st.DB.QueryRow(`SELECT COUNT(*) FROM waf_keys WHERE kind='ip'`).Scan(&n)
	top, _ := st.WAFTop(ctx, []string{"a.test"}, "ip", 0, false, 1)
	if n != WAFKeepIPs || top[0].Key != "10.0.7.1" {
		t.Fatalf("%d IPs kept, top %+v", n, top)
	}
	if _, total, _, _ := st.ListWAFEvents(ctx, WAFEventFilter{Sites: []string{"a.test"}, Limit: 1}); total != WAFKeepIPs+50 {
		t.Fatalf("events lost: %d", total)
	}
}

// Visitors decide how many blocks there are: stored details are capped per website and day, counters are not.
func TestWAFEventsAreCapped(t *testing.T) {
	st, ctx := wafStore(t), context.Background()
	day := int64(20_000 * WAFDay)
	flood := func(site string, at int64, n int) {
		ev := make([]WAFEvent, n)
		for i := range ev {
			ev[i] = WAFEvent{Time: at, IP: "198.51.100.1", Rule: "sqli", Path: fmt.Sprintf("/%d", i), Hits: 2}
		}
		if err := st.SaveWAFChunk(ctx, site, "waf", WAFChunk{Events: ev}, nil); err != nil {
			t.Fatal(err)
		}
	}
	rows := func(site string, from int64) (n int) {
		st.DB.QueryRow(`SELECT COUNT(*) FROM waf_events WHERE site=? AND t>=? AND t<?`, site, from, from+WAFDay).Scan(&n)
		return
	}
	flood("a.test", day+10, WAFKeepEvents-5)
	flood("a.test", day+20, 100) // crosses the cap
	flood("a.test", day+30, 100) // past it
	flood("a.test", day+WAFDay, 10)
	flood("b.test", day+30, 10)
	if a, next, b := rows("a.test", day), rows("a.test", day+WAFDay), rows("b.test", day); a != WAFKeepEvents || next != 10 || b != 10 {
		t.Fatalf("stored %d, next day %d, other website %d", a, next, b)
	}
	want := 2 * (WAFKeepEvents - 5 + 100 + 100 + 10)
	top, _ := st.WAFTop(ctx, []string{"a.test"}, "rule", 0, false, 5)
	sites, _ := st.WAFSiteTotals(ctx, []string{"a.test"}, 0, 5)
	if top[0].Count != want || sites[0].Count != want {
		t.Fatalf("counted %d and %d, want %d", top[0].Count, sites[0].Count, want)
	}
}
