package api

import (
	"context"
	"strings"
	"testing"

	"github.com/kitepanel/kitepanel/internal/config"
	"github.com/kitepanel/kitepanel/internal/hub"
	"github.com/kitepanel/kitepanel/internal/store"
)

// Each audit entry pings admins' live log views; developers (no audit.view) get nothing.
func TestAuditSignalsAdminsOnly(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	h := hub.New(st)
	New(Options{Config: &config.Config{}, Store: st, Hub: h})
	admin := &hub.Client{All: true, Send: make(chan []byte, 4)}
	dev := &hub.Client{Sites: map[string]bool{"s1": true}, Send: make(chan []byte, 4)}
	h.AddClient(admin)
	h.AddClient(dev)
	st.Audit(context.Background(), nil, "x", "auth.login_failed", "", "203.0.113.5")
	if len(admin.Send) != 1 || !strings.Contains(string(<-admin.Send), `"audit.new"`) {
		t.Fatal("admin not signalled")
	}
	if len(dev.Send) != 0 {
		t.Fatal("developer got the audit signal")
	}
}
