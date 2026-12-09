package api

import (
	"context"
	"testing"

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
