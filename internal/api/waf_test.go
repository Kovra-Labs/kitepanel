package api

import (
	"context"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/store"
)

func TestWAFResyncAndForget(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := &Server{store: st, version: "0.9.1"}
	ctx := context.Background()
	synced := func() string { kv, _ := st.Settings(ctx); return kv[wafSyncedKey] }

	// WAF never set up: nothing to send, marked done for this version.
	s.resyncWAF(ctx)
	if synced() != "0.9.1" {
		t.Fatalf("unused WAF not marked synced: %q", synced())
	}

	// Set up but no agent online: not marked, so the next connect retries.
	_ = st.SetSettings(ctx, map[string]string{wafSyncedKey: "", wafSettingKey: `{"sites":{"a":{"enabled":true,"mode":"block"},"b":{"enabled":true,"mode":"log"}}}`})
	s.resyncWAF(ctx)
	if synced() != "" {
		t.Fatalf("marked synced without an agent: %q", synced())
	}

	// A deleted website leaves the stored settings even if the sync cannot run yet.
	s.forgetWAFSite(ctx, "a")
	w, err := s.loadWAF(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := w.Sites["a"]; ok || len(w.Sites) != 1 {
		t.Fatalf("sites after forget: %+v", w.Sites)
	}
	s.forgetWAFSite(ctx, "missing") // no-op
}

func TestGeoDue(t *testing.T) {
	at := func(s string) time.Time { v, _ := time.Parse("2006-01-02", s); return v }
	cases := []struct {
		updated, now string
		due          bool
	}{
		{"", "2026-12-10", true},            // never downloaded
		{"2026-12-02", "2026-12-28", false}, // this month's
		{"2026-11-20", "2026-12-02", false}, // new month, file may not be out yet
		{"2026-11-20", "2026-12-03", true},  // new month's file is out
		{"2026-10-01", "2026-12-01", true},  // over 40 days old
	}
	for _, c := range cases {
		var u int64
		if c.updated != "" {
			u = at(c.updated).Unix()
		}
		if got := geoDue(u, at(c.now)); got != c.due {
			t.Errorf("updated %s, now %s: due=%v", c.updated, c.now, got)
		}
	}
}
