package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/kitepanel/kitepanel/internal/hub"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
	"github.com/kitepanel/kitepanel/internal/updater"
)

// minSelfUpdateAgent is the first agent that can replace itself; older ones are updated by hand once.
const minSelfUpdateAgent = "0.6.4"

var (
	errAgentTooOld = errors.New("this agent is too old to update itself")
	errAgentBusy   = conflict("an App Store job is still running: wait for it or cancel it first")
)

// listDownloads returns App Store installs, updates and removals plus agent updates.
func (s *Server) listDownloads(w http.ResponseWriter, r *http.Request) {
	jobs, err := s.store.ListAppJobs(r.Context(), 50)
	if err != nil {
		internalErr(w, r, err)
		return
	}
	writeJSON(w, 200, jobs)
}

// controlJob pauses, resumes, stops or retries an App Store job.
func (s *Server) controlJob(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		writeErr(w, 404, "job not found")
		return
	}
	var in struct {
		Action string `json:"action"` // pause | resume | stop | retry
	}
	if !readJSON(w, r, &in) {
		return
	}
	j, err := s.store.JobByID(r.Context(), id)
	if err != nil || !strings.HasPrefix(j.Action, "app.") {
		writeErr(w, 404, "job not found")
		return
	}
	if in.Action == "retry" {
		s.retryJob(w, r, j)
		return
	}
	want := map[string]string{protocol.JobPause: store.JobRunning, protocol.JobResume: store.JobPaused, protocol.JobStop: ""}
	need, valid := want[in.Action]
	switch {
	case !valid:
		writeErr(w, 422, "invalid action")
		return
	case !store.JobOpen(j.Status), need != "" && j.Status != need:
		writeErr(w, 409, "the job cannot be "+map[string]string{"pause": "paused", "resume": "resumed", "stop": "cancelled"}[in.Action]+" now")
		return
	}
	if err := s.hub.Control(j.ServerID, j.ID, in.Action); err != nil {
		writeErr(w, 409, err.Error())
		return
	}
	s.audit(r, "job."+in.Action, j.ID)
	writeJSON(w, 202, map[string]any{"ok": true})
}

// retryJob queues a finished App Store job again with the same, re-validated parameters.
func (s *Server) retryJob(w http.ResponseWriter, r *http.Request, j *store.Job) {
	if store.JobOpen(j.Status) {
		writeErr(w, 409, "the job is still running")
		return
	}
	var in appActionInput
	if json.Unmarshal([]byte(j.Params), &in) != nil {
		writeErr(w, 422, "this job cannot be retried")
		return
	}
	sv, err := s.onlineHost(r.Context())
	if err != nil {
		jobErr(w, r, err)
		return
	}
	job, code, err := s.queueAppJob(r.Context(), sv, actorID(r), in)
	if err != nil {
		writeErr(w, code, err.Error())
		return
	}
	s.audit(r, "retry "+in.Action+" "+in.App, in.Version)
	writeJSON(w, 202, job)
}

// agentUpdate brings the agent to the panel's own version (after a manual panel update or rollback).
func (s *Server) agentUpdate(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	if err := s.updateAgent(ctx, actorID(r), strings.TrimSuffix(s.version, "-dev")); err != nil {
		writeAgentErr(w, err)
		return
	}
	s.audit(r, "agent.updated", s.version)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func writeAgentErr(w http.ResponseWriter, err error) {
	var c errConflict
	switch {
	case errors.Is(err, errAgentTooOld):
		writeErr(w, 409, "the agent is older than "+minSelfUpdateAgent+" and must be updated once by hand")
	case errors.As(err, &c):
		writeErr(w, 409, c.msg)
	default:
		slog.Error("agent update", "err", err)
		writeErr(w, 502, "agent update failed: "+err.Error())
	}
}

// updateAgent asks the agent to install a signed release version and waits until it is back.
// It does nothing when the agent already runs that version or a newer one.
func (s *Server) updateAgent(ctx context.Context, userID *string, version string) error {
	sv, err := s.onlineHost(ctx)
	if err != nil {
		return err
	}
	current := s.hub.AgentVersion(sv.ID)
	if updater.Compare(version, current) <= 0 {
		return nil
	}
	if updater.Compare(current, minSelfUpdateAgent) < 0 {
		return errAgentTooOld
	}
	open, err := s.store.ListAppJobs(ctx, 20)
	if err != nil {
		return err
	}
	for _, j := range open {
		if store.JobOpen(j.Status) {
			return errAgentBusy
		}
	}
	payload, _ := json.Marshal(spec.AgentUpdate{Repo: s.cfg.UpdateRepo, Version: version})
	params, _ := json.Marshal(map[string]string{"title": "Update kite-agent to " + version, "version": version})
	job := &store.Job{ServerID: sv.ID, UserID: userID, Action: spec.ActionAgentUpdate, Params: string(params)}
	if err := s.store.CreateJob(ctx, job); err != nil {
		return err
	}
	s.hub.Broadcast(hub.JobEvent("job.created", job, job))
	if err := s.hub.Dispatch(sv.ID, job.ID, protocol.Job{Action: spec.ActionAgentUpdate, Payload: payload}); err != nil {
		_ = s.store.FinishJob(ctx, job.ID, false, err.Error())
		return err
	}
	// Wait for the result, then for the restarted agent to say hello with the new version.
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for done := false; ; {
		select {
		case <-ctx.Done():
			return errors.New("timed out waiting for the agent")
		case <-tick.C:
		}
		if !done {
			j, err := s.store.JobByID(ctx, job.ID)
			if err != nil {
				return err
			}
			if store.JobOpen(j.Status) {
				continue
			}
			if j.Status != store.JobSuccess {
				return errors.New(j.Error)
			}
			done = true
			if s.hub.DryRun(sv.ID) { // a dry-run agent does not restart
				return nil
			}
		}
		if s.hub.Online(sv.ID) && updater.Compare(s.hub.AgentVersion(sv.ID), version) >= 0 {
			return nil
		}
	}
}
