package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kitepanel/kitepanel/internal/hub"
	"github.com/kitepanel/kitepanel/internal/store"
	"github.com/kitepanel/kitepanel/internal/updater"
)

func TestLatestReleaseCacheAndBroadcast(t *testing.T) {
	var calls atomic.Int32
	latest := "0.6.8"
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		v := latest
		w.Write([]byte(`[{"tag_name":"v` + v + `","body":"notes","assets":[{"name":"kitepanel_linux_amd64.tar.gz","browser_download_url":"x"},{"name":"kitepanel_linux_amd64.tar.gz.sig","browser_download_url":"y"},{"name":"kitepanel_linux_arm64.tar.gz","browser_download_url":"x"},{"name":"kitepanel_linux_arm64.tar.gz.sig","browser_download_url":"y"}]}]`))
	}))
	defer gh.Close()

	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	up := updater.New("o/r", "0.6.7")
	up.APIBase = gh.URL
	h := hub.New(st)
	s := &Server{store: st, hub: h, updater: up, version: "0.6.7", settings: newSettingsCache(st)}
	browser := &hub.Client{All: true, Send: make(chan []byte, 8)}
	h.AddClient(browser)
	ctx := context.Background()
	announcements := func() int {
		n := 0
		for {
			select {
			case b := <-browser.Send:
				if strings.Contains(string(b), `"update.available"`) {
					n++
				}
			default:
				return n
			}
		}
	}

	if rel, err := s.latestRelease(ctx, false); err != nil || rel.Version != "0.6.8" {
		t.Fatalf("first check: %v %v", rel, err)
	}
	s.latestRelease(ctx, false) // cached: no second request
	if calls.Load() != 1 {
		t.Fatalf("GitHub asked %d times, want 1", calls.Load())
	}
	s.latestRelease(ctx, true) // forced (the Check button and the 15-minute worker)
	if calls.Load() != 2 {
		t.Fatalf("forced check did not ask GitHub")
	}
	if n := announcements(); n != 1 {
		t.Fatalf("announced %d times, want once per version", n)
	}
	latest = "0.6.9"
	s.latestRelease(ctx, true)
	if n := announcements(); n != 1 {
		t.Fatalf("a newer release must be announced again, got %d", n)
	}

	// After the update the restarted panel runs the latest version: nothing is offered.
	up2 := updater.New("o/r", "0.6.9")
	up2.APIBase = gh.URL
	s2 := &Server{store: st, hub: h, updater: up2, version: "0.6.9", settings: s.settings}
	rel, _ := s2.latestRelease(ctx, false)
	if up2.Newer(rel.Version) {
		t.Fatal("an installed version is offered again")
	}
	if n := announcements(); n != 0 {
		t.Fatalf("announced an installed version")
	}
}
