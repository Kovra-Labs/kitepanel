package api

import (
	"context"
	"errors"
	"testing"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/catalog"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

// A task a user starts twice is refused while the first one is unfinished; other targets and
// automatic tasks are not. The test panel has no agent, so an accepted task ends in another error.
func TestQueueJobOnce(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	ctx := context.Background()
	x := newTestSite(t, p)
	sv := &store.Server{Name: "local"}
	if err := p.st.CreateServer(ctx, sv); err != nil {
		t.Fatal(err)
	}
	mk := func(siteID *string, action, params string) *store.Job {
		j := &store.Job{ServerID: sv.ID, SiteID: siteID, Action: action, Params: params}
		if err := p.st.CreateJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		return j
	}
	ssl := mk(&x.ID, spec.ActionSiteSSL, `{"title":"Issue SSL for a.test"}`)
	mk(&x.ID, spec.ActionSiteApp, `{"op":"start","title":"Start app a.test"}`)
	mk(nil, spec.ActionCronRun, `{"id":"c1","title":"Run cron job a"}`)

	user, other := "u1", "another-site"
	refused := func(userID, siteID *string, action, ref string, extra map[string]any) bool {
		_, err := p.s.queueJobOnce(ctx, userID, siteID, action, "title", ref, nil, extra)
		if err == nil {
			t.Fatal("queued without an agent")
		}
		return errors.Is(err, errJobRunning)
	}
	for _, c := range []struct {
		name   string
		user   *string
		site   *string
		action string
		ref    string
		extra  map[string]any
		want   bool
	}{
		{"same certificate", &user, &x.ID, spec.ActionSiteSSL, "", nil, true},
		{"certificate of another website", &user, &other, spec.ActionSiteSSL, "", nil, false},
		{"automatic", nil, &x.ID, spec.ActionSiteSSL, "", nil, false},
		{"same app operation", &user, &x.ID, spec.ActionSiteApp, "", map[string]any{"op": "start"}, true},
		{"other app operation", &user, &x.ID, spec.ActionSiteApp, "", map[string]any{"op": "stop"}, false},
		{"same cron job", &user, nil, spec.ActionCronRun, "c1", nil, true},
		{"other cron job", &user, nil, spec.ActionCronRun, "c2", nil, false},
	} {
		if got := refused(c.user, c.site, c.action, c.ref, c.extra); got != c.want {
			t.Errorf("%s: refused %v, want %v", c.name, got, c.want)
		}
	}
	_ = p.st.FinishJob(ctx, ssl.ID, true, "")
	if refused(&user, &x.ID, spec.ActionSiteSSL, "", nil) {
		t.Error("refused after the first one finished")
	}
}

func TestAppJobOpen(t *testing.T) {
	p := newTestPanel(t, auth.RoleOwner)
	ctx := context.Background()
	sv := &store.Server{Name: "local"}
	_ = p.st.CreateServer(ctx, sv)
	for _, params := range []string{`{"action":"install","app":"php","version":"8.3"}`, `{"action":"install","app":"nginx","version":"mainline"}`} {
		if err := p.st.CreateJob(ctx, &store.Job{ServerID: sv.ID, Action: catalog.ActionInstall, Params: params}); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		app, version string
		want         bool
	}{{"php", "8.3", true}, {"php", "8.4", false}, {"nginx", "stable", true}, {"redis", "7", false}} {
		app := catalog.Default.App(c.app)
		if app == nil {
			t.Fatalf("no app %s", c.app)
		}
		if got, err := p.s.appJobOpen(ctx, app, c.version); err != nil || got != c.want {
			t.Errorf("%s %s: %v %v, want %v", c.app, c.version, got, err, c.want)
		}
	}
}
