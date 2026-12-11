package agent

import (
	"compress/gzip"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
)

func wafLine(t int64, ip, rule, path string) string {
	return fmt.Sprintf(`{"t":%d.123,"ip":"%s","host":"a.test","m":"GET","u":"%s","s":403,"r":"%s","ua":"curl"}`+"\n", t, ip, path, rule)
}

func appendFile(t *testing.T, name, s string) {
	t.Helper()
	f, err := os.OpenFile(name, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString(s)
	f.Close()
}

func ingestDir(t *testing.T) string {
	dir := t.TempDir()
	old := wafIngestRoot
	wafIngestRoot = dir
	t.Cleanup(func() { wafIngestRoot = old })
	os.MkdirAll(dir+"/a.test", 0o755)
	return dir + "/a.test"
}

func hits(out *protocol.WAFIngest) (n int) {
	for _, e := range out.Events {
		n += e.Hits
	}
	return n
}

func TestWAFIngestFollowsAcrossRotation(t *testing.T) {
	dir := ingestDir(t)
	log := dir + "/waf.log"
	// Two identical hits in one minute collapse; the last line is still being written.
	appendFile(t, log, wafLine(1_000_020, "198.51.100.1", "scanner", "/.env")+wafLine(1_000_030, "198.51.100.1", "scanner", "/.env")+wafLine(1_000_040, "203.0.113.9", "sqli", "/?id=1")+`{"t":1000050,"ip":"203.0`)
	out, err := ingest(protocol.WAFIngestReq{Domain: "a.test", Kind: "waf"})
	if err != nil || !out.Exists || len(out.Events) != 2 || out.Events[0].Hits != 2 || out.More {
		t.Fatalf("first chunk: %+v %v", out, err)
	}
	// The partial line is finished, one more lands, then logrotate renames the file and nginx writes a new one.
	appendFile(t, log, `.113.10","m":"GET","u":"/x","s":403,"r":"xss"}`+"\n"+wafLine(1_000_060, "203.0.113.11", "xss", "/y"))
	os.Rename(log, log+".1")
	appendFile(t, log, wafLine(1_090_000, "203.0.113.12", "cc", "/login"))
	next, err := ingest(protocol.WAFIngestReq{Domain: "a.test", Kind: "waf", Inode: out.Inode, Offset: out.Offset})
	if err != nil || next.Gap || hits(next) != 3 || next.Inode == out.Inode {
		t.Fatalf("after rotation: %+v %v", next, err)
	}
	// Nothing new: nothing twice.
	again, _ := ingest(protocol.WAFIngestReq{Domain: "a.test", Kind: "waf", Inode: next.Inode, Offset: next.Offset})
	if len(again.Events) != 0 || again.Offset != next.Offset {
		t.Fatalf("re-read: %+v", again)
	}
	// The old position is gone (panel was off for days): start over at the live file and say so.
	gone, _ := ingest(protocol.WAFIngestReq{Domain: "a.test", Kind: "waf", Inode: 999_999_999, Offset: 10})
	if !gone.Gap || hits(gone) != 1 {
		t.Fatalf("gap: %+v", gone)
	}
}

func TestWAFIngestChunksAndLongLines(t *testing.T) {
	dir := ingestDir(t)
	old := ingestWAFLines
	ingestWAFLines = 2
	defer func() { ingestWAFLines = old }()
	appendFile(t, dir+"/waf.log", wafLine(1_000_000, "198.51.100.1", "sqli", "/a")+strings.Repeat("x", ingestLineCap+10)+"\n"+wafLine(1_000_100, "198.51.100.2", "xss", "/b")+wafLine(1_000_200, "198.51.100.3", "xss", "/c"))
	var all, rounds int
	q := protocol.WAFIngestReq{Domain: "a.test", Kind: "waf"}
	for {
		out, err := ingest(q)
		if err != nil {
			t.Fatal(err)
		}
		all += hits(out)
		rounds++
		q.Inode, q.Offset = out.Inode, out.Offset
		if !out.More || rounds > 5 {
			break
		}
	}
	if all != 3 || rounds != 2 {
		t.Fatalf("got %d events in %d rounds", all, rounds)
	}
}

func TestWAFIngestHistoryAndAccess(t *testing.T) {
	dir := ingestDir(t)
	old := ingestAccessLines
	ingestAccessLines = 2
	defer func() { ingestAccessLines = old }()
	acc := func(ts string) string {
		return `203.0.113.5 - - [` + ts + ` +0000] "GET / HTTP/1.1" 200 5 "-" "curl"` + "\n"
	}
	os.WriteFile(dir+"/access.log.1", []byte(acc("01/Jan/2026:00:00:10")+acc("01/Jan/2026:00:04:59")+acc("01/Jan/2026:00:05:00")), 0o644)
	f, _ := os.Create(dir + "/access.log.2.gz")
	zw := gzip.NewWriter(f)
	zw.Write([]byte(acc("31/Dec/2025:23:59:00")))
	zw.Close()
	f.Close()
	// .1 in pages of two lines, by Skip.
	p1, _ := ingest(protocol.WAFIngestReq{Domain: "a.test", Kind: "access", File: 1})
	p2, _ := ingest(protocol.WAFIngestReq{Domain: "a.test", Kind: "access", File: 1, Skip: p1.Lines, Inode: p1.Inode})
	jan := int64(1767225600)
	if !p1.More || p1.Counts[jan] != 2 || p2.More || p2.Counts[jan+300] != 1 {
		t.Fatalf("pages: %+v / %+v", p1, p2)
	}
	gz, _ := ingest(protocol.WAFIngestReq{Domain: "a.test", Kind: "access", File: 2})
	if !gz.Exists || gz.Counts[jan-300] != 1 {
		t.Fatalf("gz: %+v", gz)
	}
	if none, _ := ingest(protocol.WAFIngestReq{Domain: "a.test", Kind: "access", File: 3}); none.Exists {
		t.Fatal("a missing copy exists")
	}
	// Renamed underneath the import: the panel is told by a different inode and no data.
	if moved, _ := ingest(protocol.WAFIngestReq{Domain: "a.test", Kind: "access", File: 1, Inode: p1.Inode + 1}); len(moved.Counts) != 0 || moved.Inode == p1.Inode+1 {
		t.Fatalf("moved: %+v", moved)
	}
}

func TestWAFIngestRejectsBadInput(t *testing.T) {
	r := &RPC{}
	for _, q := range []string{`{"domain":"../etc","kind":"waf"}`, `{"domain":"a.test","kind":"passwd"}`, `{"domain":"a.test","kind":"waf","file":9999}`, `{"domain":"a.test","kind":"waf","offset":-1}`} {
		if _, err := r.wafIngest(t.Context(), protocol.Request{Params: []byte(q)}); err == nil {
			t.Errorf("accepted %s", q)
		}
	}
}

func TestLogrotateRetention(t *testing.T) {
	old := logrotatePath
	logrotatePath = t.TempDir() + "/kitepanel"
	defer func() { logrotatePath = old }()
	if logDays() != 31 {
		t.Fatal("default without a file")
	}
	conf := logrotateConf(366)
	// Workers cannot reopen files in the root-only log folders: a reload has the master open them.
	if !strings.Contains(conf, "rotate 366\n") || !strings.Contains(conf, "maxage 366\n") || !strings.Contains(conf, "rotate 8\n") || !strings.Contains(conf, "systemctl reload nginx") || strings.Contains(conf, "reopen") {
		t.Fatalf("conf:\n%s", conf)
	}
	os.WriteFile(logrotatePath, []byte(conf), 0o644)
	if logDays() != 366 {
		t.Fatal("a template rewrite must keep the chosen retention")
	}
	os.WriteFile(logrotatePath, []byte(logrotateConf(999)), 0o644)
	if logDays() != 31 {
		t.Fatal("an out-of-range value was kept")
	}
	e := &Executor{}
	if e.LogRetention(t.Context(), spec.LogRetention{Days: 3}) == nil {
		t.Fatal("accepted 3 days")
	}
}
