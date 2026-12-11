package agent

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

func resetFeed() { wafFeed = &wafLiveFeed{} }

func TestWAFLiveFeedFromWatcher(t *testing.T) {
	resetFeed()
	defer resetFeed()
	dir := t.TempDir()
	os.MkdirAll(dir+"/a.test", 0o755)
	old := wafLogRoot
	wafLogRoot = dir
	defer func() { wafLogRoot = old }()
	w := &wafBanner{offsets: map[string]int64{}, hits: map[string][]int64{}, bans: map[string]WAFBan{}}
	w.configure(spec.WAFConfig{Sites: []spec.WAFSite{{ID: tid(1), Domain: "a.test", Enabled: true}},
		AutoBan: spec.WAFAutoBan{Enabled: true, Threshold: 3, Minutes: 10}})
	path := dir + "/a.test/waf.log"
	w.offsets[path] = 0
	now := time.Now()
	line := func(ip, u, r string) string {
		return fmt.Sprintf(`{"t":%d.5,"ip":"%s","host":"a.test","m":"GET","u":"%s","s":403,"r":"%s","ua":"x"}`+"\n", now.Unix(), ip, u, r)
	}
	var b strings.Builder
	b.WriteString(line("203.0.113.9", "/.env", "scanner"))
	for i := range 5 { // a WAF test: loopback must never be banned
		b.WriteString(line("127.0.0.1", "/?"+wafTestMarker+"abc."+fmt.Sprint(i), "sqli"))
	}
	b.WriteString(line("198.51.100.7", "/?"+wafTestMarker+"spoof.1", "sqli")) // a remote copy of the marker
	os.WriteFile(path, []byte(b.String()), 0o644)
	if w.tick(now) {
		t.Fatalf("loopback was banned: %+v", w.list())
	}
	batch, ok := wafFeed.drain(now)
	if !ok || len(batch.Events) != 7 {
		t.Fatalf("batch %+v", batch)
	}
	if e := batch.Events[0]; e.IP != "203.0.113.9" || e.Site != "a.test" || e.Rule != "scanner" || e.Test {
		t.Errorf("first %+v", e)
	}
	if !batch.Events[1].Test {
		t.Error("test request not marked")
	}
	if batch.Events[6].Test {
		t.Error("a remote request with the test marker was marked as a test")
	}
	if _, ok := wafFeed.drain(now); ok {
		t.Error("drain did not empty the feed")
	}
}

func TestWAFLiveFeedCapAndAge(t *testing.T) {
	f := &wafLiveFeed{}
	now := time.Now()
	f.push(protocol.WAFLiveEvent{T: now.Unix() - 60, IP: "old"})
	for range protocol.MaxWAFLive + 5 {
		if f.room() {
			f.push(protocol.WAFLiveEvent{T: now.Unix(), IP: "x"})
		}
	}
	b, ok := f.drain(now)
	if !ok || len(b.Events) != protocol.MaxWAFLive-1 || b.Dropped != 6 {
		t.Fatalf("events %d dropped %d", len(b.Events), b.Dropped)
	}
	for _, e := range b.Events {
		if e.IP == "old" {
			t.Fatal("stale event sent")
		}
	}
}

func TestWAFTestProbesTriggerTheirRule(t *testing.T) {
	re := map[string]*regexp.Regexp{}
	for _, p := range wafPatterns {
		re[wafReasons[p.Var]] = regexp.MustCompile("(?i)" + p.Re)
	}
	probes := wafTestProbes(spec.WAFSite{SQLi: true, XSS: true, Trav: true, Scanner: true, BadUA: true})
	for i, p := range probes {
		uri := withMarker(p.Path, "abcdef", i)
		for rule, r := range re {
			subject := uri
			if rule == "bad-ua" {
				subject = p.UA
			}
			hit := r.MatchString(subject)
			if want := rule == p.Rule; hit != want {
				t.Errorf("probe %q (%s): rule %s matched=%v", p.Rule, subject, rule, hit)
			}
		}
		if !p.Enabled {
			t.Errorf("probe %q disabled", p.Rule)
		}
	}
	if off := wafTestProbes(spec.WAFSite{SQLi: true}); off[2].Enabled || !off[1].Enabled {
		t.Error("Enabled does not follow the website's classes")
	}
}

func TestWAFTestReadsLog(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(dir+"/a.test", 0o755)
	old := wafLogRoot
	wafLogRoot = dir
	defer func() { wafLogRoot = old }()
	log := `{"t":1,"ip":"127.0.0.1","host":"a.test","m":"GET","u":"/?id=1&kp_waf_test=n1.1","s":403,"r":"sqli","ua":"x"}
{"t":1,"ip":"127.0.0.1","host":"a.test","m":"GET","u":"/.env?kp_waf_test=other.4","s":403,"r":"scanner","ua":"x"}
{"t":1,"ip":"127.0.0.1","host":"a.test","m":"GET","u":"/.env?kp_waf_test=n1.4","s":403,"r":"scanner","ua":"x"}
{"t":1,"ip":"127.0.0.1","host":"a.test","m":"GET","u":"/?kp_waf_test=n1.99","s":403,"r":"xss","ua":"x"}
`
	os.WriteFile(dir+"/a.test/waf.log", []byte(log), 0o644)
	probes := wafTestProbes(spec.WAFSite{SQLi: true, Scanner: true})
	if n := readTestLog("a.test", "n1", probes); n != 2 {
		t.Fatalf("found %d", n)
	}
	if probes[1].Logged != "sqli" || probes[4].Logged != "scanner" || probes[2].Logged != "" {
		t.Errorf("%+v", probes)
	}
}

func TestLoopbackClientIgnoresHostName(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Host + r.URL.RequestURI() + " " + r.UserAgent()
		http.Redirect(w, r, "https://elsewhere.test/", http.StatusMovedPermanently)
	}))
	defer srv.Close()
	port := srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	req, _ := http.NewRequest("GET", "http://site.invalid:"+port+"/.env?kp_waf_test=x.4", nil)
	req.Header.Set("User-Agent", wafTestUA)
	res, err := loopbackClient().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 301 {
		t.Errorf("redirect followed: %d", res.StatusCode)
	}
	if want := "site.invalid:" + port + "/.env?kp_waf_test=x.4 " + wafTestUA; got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

func TestGeoReservedIsUnknown(t *testing.T) {
	old := geoDB
	defer func() { geoDB = old }()
	geoDB = &geoIndex{loaded: true}
	_, _ = parseGeo([]byte("5.0.0.0,5.255.255.255,DE\n127.0.0.0,127.255.255.255,ZZ\n"), func(r geoRange) { geoDB.ranges = append(geoDB.ranges, r) })
	if cc := geoDB.country("5.9.10.11"); cc != "DE" {
		t.Errorf("5.9.10.11 → %q", cc)
	}
	if cc := geoDB.country("127.0.0.1"); cc != "" {
		t.Errorf("reserved range → %q, want none", cc)
	}
}
