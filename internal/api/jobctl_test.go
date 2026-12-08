package api

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/kitepanel/kitepanel/internal/config"
	"github.com/kitepanel/kitepanel/internal/hub"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

func TestControlJobRules(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	sv := &store.Server{Name: "local"}
	_ = st.CreateServer(ctx, sv)
	s := &Server{cfg: &config.Config{}, store: st, hub: hub.New(st)}
	mk := func(action, status string) string {
		j := &store.Job{ServerID: sv.ID, Action: action, Params: `{"action":"install","app":"nginx","version":"mainline"}`}
		_ = st.CreateJob(ctx, j)
		if status != store.JobQueued {
			_ = st.SetJobStatus(ctx, j.ID, status)
		}
		return j.ID
	}
	call := func(id, action string) int {
		req := httptest.NewRequest(http.MethodPost, "/api/jobs/"+id+"/control", bytes.NewBufferString(`{"action":"`+action+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.SetPathValue("id", id)
		rec := httptest.NewRecorder()
		s.controlJob(rec, req)
		return rec.Code
	}
	running, paused, done, site := mk("app.install", store.JobRunning), mk("app.install", store.JobPaused), mk("app.install", store.JobSuccess), mk(spec.ActionSiteApply, store.JobRunning)
	cases := []struct {
		id, action string
		want       int
	}{
		{site, "stop", 404},       // only App Store jobs
		{running, "explode", 422}, // unknown action
		{running, "resume", 409},  // not paused
		{paused, "pause", 409},    // already paused
		{done, "stop", 409},       // finished
		{running, "retry", 409},   // still running
		{running, "pause", 409},   // valid, but the agent is offline
		{"not-an-id", "stop", 404},
	}
	for _, c := range cases {
		if got := call(c.id, c.action); got != c.want {
			t.Errorf("%s %s: got %d want %d", c.id, c.action, got, c.want)
		}
	}
}

func TestAgentUpdateSpec(t *testing.T) {
	for _, c := range []struct {
		u  spec.AgentUpdate
		ok bool
	}{
		{spec.AgentUpdate{Repo: "Kovra-Labs/kitepanel", Version: "0.6.4"}, true},
		{spec.AgentUpdate{Repo: "Kovra-Labs/kitepanel", Version: "0.6.4-dev"}, false},
		{spec.AgentUpdate{Repo: "../evil", Version: "0.6.4"}, false},
		{spec.AgentUpdate{Repo: "a/b/c", Version: "0.6.4"}, false},
		{spec.AgentUpdate{Repo: "a/..", Version: "1.0.0"}, false},
	} {
		if err := c.u.Validate(); (err == nil) != c.ok {
			t.Errorf("%+v: err=%v", c.u, err)
		}
	}
}
