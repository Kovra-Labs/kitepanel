package hub

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/store"
)

// Agent state and stop results move a job through paused and stopped; another agent cannot touch it.
func TestJobStateAndStoppedResult(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	sv, other := &store.Server{Name: "a"}, &store.Server{Name: "b"}
	_ = st.CreateServer(ctx, sv)
	_ = st.CreateServer(ctx, other)
	j := &store.Job{ServerID: sv.ID, Action: "app.install", Params: "{}"}
	_ = st.CreateJob(ctx, j)
	h := New(st)
	env := func(typ string, data any) protocol.Envelope {
		raw, _ := json.Marshal(data)
		return protocol.Envelope{Type: typ, ID: j.ID, Data: raw}
	}
	status := func() string { got, _ := st.JobByID(ctx, j.ID); return got.Status }

	h.handleAgent(ctx, &agentConn{serverID: sv.ID}, "", env(protocol.TypeJobState, protocol.JobState{State: "paused"}))
	if s := status(); s != store.JobPaused {
		t.Fatalf("after paused state: %s", s)
	}
	h.handleAgent(ctx, &agentConn{serverID: sv.ID}, "", env(protocol.TypeJobState, protocol.JobState{State: "success"}))
	if s := status(); s != store.JobPaused {
		t.Fatalf("an agent state must not finish a job: %s", s)
	}
	h.handleAgent(ctx, &agentConn{serverID: other.ID}, "", env(protocol.TypeJobResult, protocol.JobResult{OK: true}))
	if s := status(); s != store.JobPaused {
		t.Fatalf("another server finished the job: %s", s)
	}
	h.handleAgent(ctx, &agentConn{serverID: sv.ID}, "", env(protocol.TypeJobResult, protocol.JobResult{Error: "stopped by user", Stopped: true}))
	if s := status(); s != store.JobStopped {
		t.Fatalf("after stop: %s", s)
	}
}

// On connect the agent lists the jobs it still runs; its other open jobs were cut off.
func TestHelloFailsLostJobs(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	sv, other := &store.Server{Name: "a"}, &store.Server{Name: "b"}
	_ = st.CreateServer(ctx, sv)
	_ = st.CreateServer(ctx, other)
	mk := func(server string) *store.Job {
		j := &store.Job{ServerID: server, Action: "app.install", Params: "{}"}
		if err := st.CreateJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		return j
	}
	lost, running, fresh, elsewhere := mk(sv.ID), mk(sv.ID), mk(sv.ID), mk(other.ID)
	since := time.Now().Unix() + 1
	_, _ = st.DB.ExecContext(ctx, `UPDATE jobs SET created_at=? WHERE id=?`, since, fresh.ID) // sent on this connection
	h := New(st)
	var done []string
	h.OnJobDone = func(_ context.Context, j *store.Job, r protocol.JobResult) {
		if !r.OK {
			done = append(done, j.ID)
		}
	}
	hello := func(conn *agentConn, h0 protocol.Hello) {
		raw, _ := json.Marshal(h0)
		h.handleAgent(ctx, conn, "", protocol.Envelope{Type: protocol.TypeHello, Data: raw})
	}
	status := func(j *store.Job) string { got, _ := st.JobByID(ctx, j.ID); return got.Status }

	// An agent that does not report its jobs changes nothing.
	hello(&agentConn{serverID: sv.ID, since: since}, protocol.Hello{})
	if status(lost) != store.JobQueued {
		t.Fatalf("old agent failed a job: %s", status(lost))
	}

	hello(&agentConn{serverID: sv.ID, since: since}, protocol.Hello{ReportsJobs: true, Jobs: []string{running.ID}})
	if status(lost) != "failed" || status(running) != store.JobQueued || status(fresh) != store.JobQueued || status(elsewhere) != store.JobQueued {
		t.Fatalf("lost=%s running=%s fresh=%s elsewhere=%s", status(lost), status(running), status(fresh), status(elsewhere))
	}
	if len(done) != 1 || done[0] != lost.ID {
		t.Fatalf("job done hooks: %v", done)
	}
	if got, _ := st.JobByID(ctx, lost.ID); !strings.Contains(got.Error, "interrupted") {
		t.Fatalf("error: %q", got.Error)
	}
}

// A browser whose queue is full of log lines still gets job.done once it catches up.
func TestBroadcastKeepsStateEvents(t *testing.T) {
	h := New(nil)
	c := &Client{All: true, Send: make(chan []byte, 2)}
	h.AddClient(c)
	for range 5 {
		h.Broadcast(Event{Type: "job.log", Data: "line"})
	}
	h.Broadcast(Event{Type: "job.done", Data: map[string]string{"id": "j1"}})
	deadline := time.After(3 * time.Second)
	for {
		select {
		case msg := <-c.Send:
			if strings.Contains(string(msg), `"job.done"`) {
				return
			}
		case <-deadline:
			t.Fatal("job.done was dropped")
		}
	}
}

// Live WAF batches reach admins only, capped and trimmed.
func TestWAFLiveGoesToAdmins(t *testing.T) {
	h := New(nil)
	admin := &Client{All: true, Send: make(chan []byte, 4)}
	dev := &Client{Sites: map[string]bool{"s1": true}, Send: make(chan []byte, 4)}
	h.AddClient(admin)
	h.AddClient(dev)
	evs := make([]protocol.WAFLiveEvent, protocol.MaxWAFLive+3)
	for i := range evs {
		evs[i] = protocol.WAFLiveEvent{IP: "203.0.113.1", Country: "XYZ", Path: strings.Repeat("a", 1000), Rule: "sqli"}
	}
	raw, _ := json.Marshal(protocol.WAFLive{Events: evs, Dropped: 2})
	h.handleAgent(context.Background(), &agentConn{serverID: "srv"}, "", protocol.Envelope{Type: protocol.TypeWAFLive, Data: raw})
	var got struct {
		Type string           `json:"type"`
		Data protocol.WAFLive `json:"data"`
	}
	select {
	case msg := <-admin.Send:
		if err := json.Unmarshal(msg, &got); err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("admin got nothing")
	}
	if got.Type != "waf.live" || len(got.Data.Events) != protocol.MaxWAFLive || got.Data.Dropped != 5 {
		t.Fatalf("type %s events %d dropped %d", got.Type, len(got.Data.Events), got.Data.Dropped)
	}
	if e := got.Data.Events[0]; len(e.Path) > 300 || e.Country != "" {
		t.Errorf("not trimmed: %d %q", len(e.Path), e.Country)
	}
	select {
	case <-dev.Send:
		t.Error("a developer received WAF events")
	default:
	}
	if _, ok := cleanWAFLive(protocol.WAFLive{}); ok {
		t.Error("empty batch broadcast")
	}
}
