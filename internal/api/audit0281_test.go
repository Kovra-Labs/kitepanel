package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/kitepanel/kitepanel/internal/auth"
	"github.com/kitepanel/kitepanel/internal/protocol"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

func nextJob(t *testing.T, jobs chan protocol.Job, action string) protocol.Job {
	t.Helper()
	select {
	case j := <-jobs:
		if j.Action != action {
			t.Fatalf("job %s, want %s", j.Action, action)
		}
		return j
	case <-time.After(5 * time.Second):
		t.Fatal("no job")
	}
	return protocol.Job{}
}

func appSiteWithEnv(t *testing.T, p *testPanel) *store.Site {
	t.Helper()
	x := &store.Site{Domain: "app.test", Type: "node", RuntimeVersion: "22", AppPort: 3000, AppCommand: "node server.js", UploadMB: 64, Enabled: true, Flat: true,
		DocRoot: ".", AppEnvSealed: p.s.sealer.Seal(`{"DATABASE_URL":"secret"}`)}
	if err := p.st.CreateSite(context.Background(), x); err != nil {
		t.Fatal(err)
	}
	return x
}

// A push must build with the same environment as the Deploy button.
func TestWebhookDeployHasEnv(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	jobs := fakeAgent(t, p)
	p.login("")
	x := appSiteWithEnv(t, p)
	if w, _ := p.do("PUT", "/api/sites/"+x.ID+"/git", map[string]string{"repo": "git@github.com:acme/site.git", "branch": "main", "dir": "/"}); w.Code != 200 {
		t.Fatalf("save: %d %s", w.Code, w.Body)
	}
	_, out := p.do("POST", "/api/sites/"+x.ID+"/git/webhook", nil)
	r := httptest.NewRequest("POST", out["path"].(string), strings.NewReader(`{"ref":"refs/heads/main"}`))
	r.RemoteAddr = "198.51.100.9:4000"
	w := httptest.NewRecorder()
	p.h.ServeHTTP(w, r)
	if w.Code != 202 {
		t.Fatalf("webhook: %d %s", w.Code, w.Body)
	}
	if j := nextJob(t, jobs, spec.ActionGitDeploy); !strings.Contains(string(j.Payload), `"DATABASE_URL":"secret"`) {
		t.Fatalf("deployed without the environment: %s", j.Payload)
	}
}

// A website that comes back from a full backup keeps its app's environment.
func TestFullRestoreKeepsEnv(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	jobs := fakeAgent(t, p)
	ctx := context.Background()
	x := appSiteWithEnv(t, p)
	rows, err := p.st.ExportRows(ctx, "sites")
	if err != nil {
		t.Fatal(err)
	}
	rec, _ := json.Marshal(siteBundle{Site: rows[x.ID]})
	_ = p.st.DeleteSite(ctx, x.ID)
	raw, _ := json.Marshal(map[string]any{"sites": []spec.FullSite{{Domain: x.Domain, User: x.SysUser, Flat: true, Record: rec}}})
	p.s.fullRestoreDone(ctx, raw)
	if j := nextJob(t, jobs, spec.ActionSiteApply); !strings.Contains(string(j.Payload), `"DATABASE_URL":"secret"`) {
		t.Fatalf("restored without the environment: %s", j.Payload)
	}
}

// Deleting marks the record first; without an agent it goes back to what it was.
func TestDeleteMarksFirst(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	p.login("")
	ctx := context.Background()
	x := appSiteWithEnv(t, p)
	db := &store.Database{Engine: "mysql", Name: "shop", Username: "shop"}
	if err := p.st.CreateDatabase(ctx, db); err != nil {
		t.Fatal(err)
	}
	_ = p.st.SetDatabaseStatus(ctx, db.ID, "active")
	acc := &store.FTPAccount{SiteID: x.ID, Username: "deploy", SFTP: true}
	if err := p.st.CreateFTP(ctx, acc); err != nil {
		t.Fatal(err)
	}
	_ = p.st.SetFTPStatus(ctx, acc.ID, "active")
	status := func() (string, string) {
		d, _ := p.st.DatabaseByID(ctx, db.ID)
		a, _ := p.st.FTPByID(ctx, acc.ID)
		return d.Status, a.Status
	}
	del := func(want int) {
		t.Helper()
		for _, path := range []string{"/api/databases/" + db.ID, "/api/ftp/" + acc.ID} {
			if w, _ := p.do("DELETE", path, nil); w.Code != want {
				t.Fatalf("%s: %d %s", path, w.Code, w.Body)
			}
		}
	}
	del(409) // no agent
	if d, a := status(); d != "active" || a != "active" {
		t.Fatalf("after a refused delete: %s %s", d, a)
	}
	jobs := fakeAgent(t, p)
	del(202)
	nextJob(t, jobs, spec.ActionDBDelete)
	nextJob(t, jobs, spec.ActionFTP)
	if d, a := status(); d != "deleting" || a != "deleting" {
		t.Fatalf("while deleting: %s %s", d, a)
	}
}

// A scheduled backup that cannot even start raises an alert.
func TestScheduledPanelBackupFailureAlerts(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	ctx := context.Background()
	p.s.cfg.DataDir = "/proc/nowhere" // no backup can be written there
	if err := p.st.SaveBackupSchedule(ctx, &store.BackupSchedule{Kind: "panel", Frequency: "daily", Hour: 3, Keep: 2, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	_, _ = p.st.DB.Exec(`UPDATE backup_schedules SET created_at=0`)
	list, _ := p.st.ListBackupSchedules(ctx)
	p.s.runDueBackups(ctx, lastDue(list[0], time.Now()).Add(time.Minute))
	alerts, _, err := p.st.ListAlerts(ctx, store.AlertFilter{}, 10, 0)
	if err != nil || len(alerts) != 1 || alerts[0].Rule != "backup" || !strings.Contains(alerts[0].Title, "panel data") {
		t.Fatalf("alerts: %+v %v", alerts, err)
	}
}

// The newest results of a busy check belong in the 7-day view.
func TestUptimeHistoryKeepsNewest(t *testing.T) {
	p := newTestPanel(t, auth.RoleAdmin)
	ctx := context.Background()
	x := appSiteWithEnv(t, p)
	c := &store.UptimeCheck{SiteID: x.ID, Path: "/", IntervalSec: 60, Enabled: true}
	if err := p.st.SaveUptimeCheck(ctx, c); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Unix()
	if _, err := p.st.DB.Exec(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i<10000)
		INSERT INTO uptime_results(check_id, ts, up, code, ms) SELECT ?, ?-i*60, 1, 200, 10 FROM n`, c.ID, now); err != nil {
		t.Fatal(err)
	}
	pts, err := p.st.UptimeHistory(ctx, c.ID, now-7*86400)
	if err != nil || len(pts) != 10001 || pts[len(pts)-1].TS != now {
		t.Fatalf("%d points %v", len(pts), err)
	}
}
