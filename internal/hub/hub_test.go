package hub

import (
	"context"
	"encoding/json"
	"testing"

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
