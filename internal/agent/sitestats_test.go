package agent

import (
	"compress/gzip"
	"fmt"
	"os"
	"testing"
	"time"
)

func TestSiteStats(t *testing.T) {
	dir := t.TempDir()
	old := siteStatsRoot
	defer func() { siteStatsRoot = old }()
	siteStatsRoot = dir
	os.MkdirAll(dir+"/a.com", 0o755)
	now := time.Now()
	line := func(ago time.Duration, ip, path string, status, bytes int) string {
		return fmt.Sprintf("%s - - [%s] \"GET %s HTTP/1.1\" %d %d \"https://ref.example/\" \"curl\"\n", ip, now.Add(-ago).Format("02/Jan/2006:15:04:05 -0700"), path, status, bytes)
	}
	cur := line(30*time.Hour, "9.9.9.9", "/ancient", 200, 1) + line(2*time.Hour, "1.1.1.1", "/a?x=1", 200, 100) + line(time.Hour, "1.1.1.1", "/a", 500, 50) + line(time.Minute, "2.2.2.2", "/b", 404, 10)
	os.WriteFile(dir+"/a.com/access.log", []byte(cur), 0o644)
	os.WriteFile(dir+"/a.com/access.log.1", []byte(line(40*time.Hour, "3.3.3.3", "/day2", 200, 7)), 0o644)
	f, _ := os.Create(dir + "/a.com/access.log.2.gz")
	zw := gzip.NewWriter(f)
	zw.Write([]byte(line(33*24*time.Hour, "4.4.4.4", "/tooold", 200, 1) + line(60*time.Hour, "5.5.5.5", "/day3", 301, 3)))
	zw.Close()
	f.Close()

	st := computeSiteStats("a.com", 24, now)
	if st.Requests != 3 || st.Bytes != 160 || st.Visitors != 2 || st.Status[5] != 1 || st.Status[4] != 1 || st.Status[2] != 1 {
		t.Fatalf("24h: %+v", st)
	}
	if st.Paths[0].Key != "/a" || st.Paths[0].Count != 2 {
		t.Errorf("query string not folded: %+v", st.Paths)
	}
	// The current file already reaches past 24h, so rotated files must not be read.
	st = computeSiteStats("a.com", 168, now)
	if st.Requests != 6 || st.Status[3] != 1 {
		t.Fatalf("7d (with rotations): %+v", st)
	}
	st = computeSiteStats("a.com", 720, now)
	if st.Requests != 6 {
		t.Fatalf("30d must skip lines older than the range: %d", st.Requests)
	}
}
