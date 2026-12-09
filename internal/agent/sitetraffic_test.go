package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
)

func TestSiteTraffic(t *testing.T) {
	dir := t.TempDir()
	old := siteStatsRoot
	defer func() { siteStatsRoot = old }()
	siteStatsRoot = dir
	os.MkdirAll(dir+"/a.com", 0o755)
	now := time.Now()
	// The last two requests fall in the current hour: at its first second and now. (One minute
	// ago failed when the test ran in the first minute of an hour.)
	line := func(ago time.Duration, status int) string {
		return fmt.Sprintf("1.1.1.1 - - [%s] \"GET / HTTP/1.1\" %d 10 \"-\" \"curl\"\n", now.Add(-ago).Format("02/Jan/2006:15:04:05 -0700"), status)
	}
	os.WriteFile(dir+"/a.com/access.log.1", []byte(line(30*time.Hour, 200)+line(23*time.Hour, 200)), 0o644)
	os.WriteFile(dir+"/a.com/access.log", []byte(line(3*time.Hour, 502)+line(now.Sub(now.Truncate(time.Hour)), 200)+line(0, 200)), 0o644)

	tr := computeTraffic("a.com", now)
	if tr.Requests != 4 || tr.Errors != 1 || len(tr.Series) != trafficHours+1 || tr.Series[len(tr.Series)-1] != 2 {
		t.Fatalf("traffic %+v", tr)
	}
	sum := 0
	for _, n := range tr.Series {
		sum += n
	}
	if sum != tr.Requests {
		t.Fatalf("series sum %d != %d", sum, tr.Requests)
	}

	r := &RPC{}
	raw, _ := json.Marshal(map[string]any{"domains": []string{"a.com", "missing.com"}})
	out, err := r.siteTraffic(context.Background(), protocol.Request{Params: raw})
	if err != nil {
		t.Fatal(err)
	}
	m := out.(map[string]*SiteTraffic)
	if m["a.com"].Requests != 4 || m["missing.com"].Requests != 0 {
		t.Fatalf("rpc %+v", m)
	}
	raw, _ = json.Marshal(map[string]any{"domains": []string{"../etc"}})
	if _, err := r.siteTraffic(context.Background(), protocol.Request{Params: raw}); err == nil {
		t.Fatal("bad domain accepted")
	}
}
