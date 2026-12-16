package store

import (
	"context"
	"testing"
)

func TestAppJobsAndStates(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	sv := &Server{Name: "local"}
	if err := st.CreateServer(ctx, sv); err != nil {
		t.Fatal(err)
	}
	mk := func(action string) *Job {
		j := &Job{ServerID: sv.ID, Action: action, Params: "{}"}
		if err := st.CreateJob(ctx, j); err != nil {
			t.Fatal(err)
		}
		return j
	}
	install, site, agent := mk("app.install"), mk("site.apply"), mk("agent.update")
	for _, l := range []string{"==> [1/3] apt_key x", "noise", "==> [2/3] apt_install nginx", "Setting up nginx"} {
		_ = st.AppendJobOutput(ctx, install.ID, l)
	}
	_ = st.SetJobStatus(ctx, install.ID, JobPaused)
	_ = st.FinishJobAs(ctx, agent.ID, JobStopped, "stopped by user")

	jobs, err := st.ListAppJobs(ctx, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]*Job{}
	for _, j := range jobs {
		got[j.ID] = j
	}
	if len(jobs) != 2 || got[site.ID] != nil {
		t.Fatalf("want only App Store and agent jobs, got %d", len(jobs))
	}
	if j := got[install.ID]; j.Status != JobPaused || j.Step != "[2/3] apt_install nginx" {
		t.Fatalf("install: status %q step %q", j.Status, j.Step)
	}
	if j := got[agent.ID]; j.Status != JobStopped || j.Step != "" || j.FinishedAt == nil {
		t.Fatalf("agent: %+v", j)
	}

	// A disconnect also closes paused jobs.
	if ok, err := st.FailOpenJob(ctx, install.ID, "agent disconnected"); !ok || err != nil {
		t.Fatalf("open job not failed: %v %v", ok, err)
	}
	if ok, _ := st.FailOpenJob(ctx, agent.ID, "agent disconnected"); ok {
		t.Fatal("a finished job was failed again")
	}
	if j, _ := st.JobByID(ctx, install.ID); j.Status != JobFailed {
		t.Fatalf("paused job after disconnect: %q", j.Status)
	}
}

func TestListJobsByAction(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	sv := &Server{Name: "local"}
	if err := st.CreateServer(ctx, sv); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{"site.git_deploy", "site.apply", "site.git_deploy"} {
		if err := st.CreateJob(ctx, &Job{ServerID: sv.ID, Action: a, Params: "{}"}); err != nil {
			t.Fatal(err)
		}
	}
	all, _ := st.ListJobs(ctx, nil, "", "", 50)
	deploys, err := st.ListJobs(ctx, nil, "", "site.git_deploy", 50)
	if err != nil || len(all) != 3 || len(deploys) != 2 {
		t.Fatalf("all %d, deploys %d, %v", len(all), len(deploys), err)
	}
	for _, j := range deploys {
		if j.Action != "site.git_deploy" {
			t.Fatalf("got %s", j.Action)
		}
	}
}
