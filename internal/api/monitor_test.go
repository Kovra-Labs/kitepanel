package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/notify"
	"github.com/kitepanel/kitepanel/internal/store"
)

func firing(t *testing.T, st *store.Store, key string) bool {
	t.Helper()
	_, err := st.FiringAlert(context.Background(), key)
	return err == nil
}

func TestThresholdNeedsDurationAndResolves(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	ctx := context.Background()
	rule := threshold{On: true, Value: 90, Minutes: 5}
	p.s.checkThreshold(ctx, "cpu", "CPU usage", rule, 95, "%")
	if firing(t, p.st, "cpu") {
		t.Fatal("fired before the duration")
	}
	p.s.monState().since["cpu"] = time.Now().Add(-6 * time.Minute)
	p.s.checkThreshold(ctx, "cpu", "CPU usage", rule, 95, "%")
	if !firing(t, p.st, "cpu") {
		t.Fatal("did not fire after the duration")
	}
	// Still high: no duplicate alert.
	p.s.checkThreshold(ctx, "cpu", "CPU usage", rule, 96, "%")
	list, _, _ := p.st.ListAlerts(ctx, store.AlertFilter{Status: store.AlertFiring}, 10, 0)
	if len(list) != 1 {
		t.Fatalf("want 1 firing alert, got %d", len(list))
	}
	p.s.checkThreshold(ctx, "cpu", "CPU usage", rule, 20, "%")
	if firing(t, p.st, "cpu") {
		t.Fatal("not resolved")
	}
}

func TestEventsAreThrottled(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	ctx := context.Background()
	for range 3 {
		p.s.event(ctx, store.Alert{Rule: "waf", Key: "waf_spike", Level: "warning", Title: "x"}, time.Hour)
	}
	_, n, _ := p.st.ListAlerts(ctx, store.AlertFilter{Status: store.AlertEvent}, 10, 0)
	if n != 1 {
		t.Fatalf("want 1 event, got %d", n)
	}
}

func TestChannelSecretsNeverReturned(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	token := "123456:ABCdefGhIJKlmnOPQrstUVwxyz012345"
	w, out := p.do("POST", "/api/notify/channels", map[string]any{"name": "ops", "kind": "telegram", "enabled": true,
		"config": map[string]string{"bot_token": token, "chat_id": "42"}})
	if w.Code != 200 {
		t.Fatalf("create: %d %v", w.Code, out)
	}
	if strings.Contains(w.Body.String(), "ABCdef") {
		t.Fatal("token returned on create")
	}
	id := out["id"].(string)
	w, _ = p.do("GET", "/api/notify/channels", nil)
	if strings.Contains(w.Body.String(), "ABCdef") || !strings.Contains(w.Body.String(), `"bot_token_set":true`) {
		t.Fatalf("list: %s", w.Body.String())
	}
	// Saving without a token keeps the stored one.
	if w, out := p.do("PUT", "/api/notify/channels/"+id, map[string]any{"name": "ops2", "kind": "telegram", "enabled": true,
		"config": map[string]string{"chat_id": "43"}}); w.Code != 200 {
		t.Fatalf("update: %d %v", w.Code, out)
	}
	c, _ := p.st.ChannelByID(context.Background(), id)
	cfg, _ := p.s.channelConfig(c)
	if cfg.BotToken != token || cfg.ChatID != "43" {
		t.Fatalf("stored config: %+v", cfg)
	}
	var raw map[string]any
	if json.Unmarshal([]byte(c.Config), &raw) == nil {
		t.Fatal("channel config stored in clear")
	}
}

func TestChannelValidation(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	p.login("")
	w, _ := p.do("POST", "/api/notify/channels", map[string]any{"name": "x", "kind": "webhook", "enabled": true,
		"config": map[string]string{"url": "file:///etc/shadow"}})
	if w.Code != 422 {
		t.Fatalf("bad URL accepted: %d", w.Code)
	}
}

func TestDeliverySendsToEnabledChannels(t *testing.T) {
	notify.AllowPrivate = true
	defer func() { notify.AllowPrivate = false }()
	got := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		got <- b["title"].(string)
	}))
	defer srv.Close()
	p := newTestPanel(t, auth.RoleOwner)
	ctx := context.Background()
	raw, _ := json.Marshal(notify.Config{URL: srv.URL})
	_ = p.st.SaveChannel(ctx, &store.NotifyChannel{Name: "hook", Kind: "webhook", Enabled: true, Config: p.s.sealer.Seal(string(raw))})
	_ = p.st.SaveChannel(ctx, &store.NotifyChannel{Name: "off", Kind: "webhook", Enabled: false, Config: p.s.sealer.Seal(string(raw))})
	p.s.raise(ctx, store.Alert{Rule: "disk", Key: "disk", Level: "warning", Title: "Disk usage high"})
	select {
	case title := <-got:
		if title != "Disk usage high" {
			t.Fatalf("title %q", title)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no notification")
	}
	p.s.settle(ctx, "disk")
	select {
	case title := <-got:
		if title != "Resolved: Disk usage high" {
			t.Fatalf("title %q", title)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no resolve notification")
	}
	select {
	case <-got:
		t.Fatal("disabled channel was used")
	case <-time.After(300 * time.Millisecond):
	}
}

func TestUptimeProbeAlwaysUsesThisServer(t *testing.T) {
	var host string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host = r.Host
		if r.URL.Path == "/down" {
			w.WriteHeader(503)
			return
		}
		_, _ = w.Write([]byte("hello kite"))
	}))
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	oldHost, oldPorts := localWebHost, localWebPorts
	localWebHost, localWebPorts = "127.0.0.1", [2]string{port, port}
	defer func() { localWebHost, localWebPorts = oldHost, oldPorts }()

	ctx := context.Background()
	// The domain is only the Host header: the connection still goes to 127.0.0.1.
	r := probeUptime(ctx, &store.UptimeCheck{Domain: "example.com", Path: "/", Keyword: "kite"})
	if !r.up || r.code != 200 || !strings.HasPrefix(host, "example.com") {
		t.Fatalf("up check: %+v host=%s", r, host)
	}
	if r := probeUptime(ctx, &store.UptimeCheck{Domain: "example.com", Path: "/", Keyword: "missing"}); r.up || r.err != "keyword not found" {
		t.Fatalf("keyword: %+v", r)
	}
	if r := probeUptime(ctx, &store.UptimeCheck{Domain: "example.com", Path: "/down"}); r.up || r.code != 503 {
		t.Fatalf("down: %+v", r)
	}
}

func TestUptimeInputValidation(t *testing.T) {
	for path, ok := range map[string]bool{"/": true, "/health?x=1": true, "": true, "health": false, "/a b": false, "/../etc": false, "/x#y": false} {
		in := uptimeInput{Path: path, IntervalSec: 300}
		if (in.validate() == "") != ok {
			t.Errorf("%q: want ok=%v", path, ok)
		}
	}
	if (&uptimeInput{Path: "/", IntervalSec: 7}).validate() == "" {
		t.Error("odd interval accepted")
	}
}

func TestDevelopersSeeOnlyTheirSitesAlerts(t *testing.T) {
	p := newTestPanel(t, auth.RoleDeveloper)
	p.login("")
	ctx := context.Background()
	p.s.raise(ctx, store.Alert{Rule: "cpu", Key: "cpu", Level: "warning", Title: "server-wide"})
	_, out := p.do("GET", "/api/alerts", nil)
	if out["total"] != float64(0) {
		t.Fatalf("developer saw server alerts: %v", out)
	}
}

func TestAlertRulesValidation(t *testing.T) {
	r := defaultAlertRules
	if r.validate() != nil {
		t.Fatal("defaults invalid")
	}
	r.CPU.Value = 150
	if r.validate() == nil {
		t.Fatal("150% accepted")
	}
}
