package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/kitepanel/kitepanel/internal/secure"
	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

func TestFullRestoreReaddsDeleted(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sealer, _ := secure.LoadSealer(dir)
	other, _ := secure.LoadSealer(t.TempDir())
	s := &Server{store: st, sealer: sealer, settings: newSettingsCache(st)}
	ctx := context.Background()

	site := &store.Site{Domain: "a.com", Type: "static", Enabled: true, UploadMB: 64, Note: "keep me", AppEnvSealed: other.Seal(`{"K":"v"}`)}
	if err := st.CreateSite(ctx, site); err != nil {
		t.Fatal(err)
	}
	db := &store.Database{Engine: "mysql", Name: "a_db", Username: "a_user", SiteID: &site.ID}
	if err := st.CreateDatabase(ctx, db); err != nil {
		t.Fatal(err)
	}
	cron := &store.Cron{SiteID: &site.ID, Name: "queue", Schedule: "* * * * *", Command: "php artisan schedule:run", Enabled: true}
	if err := st.SaveCron(ctx, cron); err != nil {
		t.Fatal(err)
	}
	ftp := &store.FTPAccount{SiteID: site.ID, Username: "deploy", SFTP: true}
	if err := st.CreateFTP(ctx, ftp); err != nil {
		t.Fatal(err)
	}
	_ = st.SetSettings(ctx, map[string]string{wafSettingKey: `{"sites":{"` + site.ID + `":{"enabled":true,"mode":"block","sqli":true}}}`})
	j := spec.FullBackupJob{Sites: []spec.FullSite{{Domain: "a.com", User: site.SysUser}}, Databases: []spec.FullDB{{Engine: "mysql", Name: "a_db", User: "a_user"}}}
	s.panelRows(ctx, &j, []string{site.ID}, []string{db.ID})
	if err := j.Validate(false); err != nil {
		t.Fatal(err)
	}
	_ = st.DeleteDatabase(ctx, db.ID)
	_ = st.DeleteSite(ctx, site.ID) // cascades to its cron job and FTP account
	s.forgetWAFSite(ctx, site.ID)
	if c, _ := st.ListCrons(ctx, nil); len(c) != 0 {
		t.Fatalf("cron not deleted with the site: %d", len(c))
	}

	// A record that does not match its entry is ignored.
	bad := j.Sites[0]
	bad.Domain = "b.com"
	raw, _ := json.Marshal(map[string]any{"sites": append(j.Sites, bad), "databases": j.Databases})
	s.fullRestoreDone(ctx, raw)

	got, err := st.SiteByID(ctx, site.ID)
	if err != nil {
		t.Fatalf("website not re-added: %v", err)
	}
	if got.Domain != "a.com" || got.SysUser != site.SysUser || got.Note != "keep me" || got.AppEnvSealed != "" {
		t.Fatalf("re-added website: %+v", got)
	}
	gdb, err := st.DatabaseByID(ctx, db.ID)
	if err != nil || gdb.Status != "active" || gdb.SiteID == nil || *gdb.SiteID != site.ID {
		t.Fatalf("database not re-added: %+v %v", gdb, err)
	}
	if list, _ := st.ListSites(ctx, nil); len(list) != 1 {
		t.Fatalf("sites: %d", len(list))
	}
	if c, _ := st.ListCrons(ctx, nil); len(c) != 1 || c[0].ID != cron.ID || c[0].Command != cron.Command {
		t.Fatalf("cron jobs: %+v", c)
	}
	if f, _ := st.ListFTP(ctx, nil); len(f) != 1 || f[0].Username != "deploy" || f[0].Status != "active" {
		t.Fatalf("FTP accounts: %+v", f)
	}
	if w, _ := s.loadWAF(ctx); !w.Sites[site.ID].Enabled || !w.Sites[site.ID].SQLi {
		t.Fatalf("WAF settings: %+v", w.Sites)
	}
	// Running it again changes nothing; edits made since are kept.
	_ = st.SetSettings(ctx, map[string]string{wafSettingKey: `{"sites":{"` + site.ID + `":{"enabled":true,"mode":"log"}}}`})
	s.fullRestoreDone(ctx, raw)
	if list, _ := st.ListSites(ctx, nil); len(list) != 1 {
		t.Fatalf("duplicated: %d", len(list))
	}
	if c, _ := st.ListCrons(ctx, nil); len(c) != 1 {
		t.Fatalf("cron duplicated: %d", len(c))
	}
	if w, _ := s.loadWAF(ctx); w.Sites[site.ID].Mode != "log" {
		t.Fatalf("existing WAF settings overwritten: %+v", w.Sites[site.ID])
	}
}

func TestFullRestoreOldBackupWithoutRecords(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	sealer, _ := secure.LoadSealer(dir)
	s := &Server{store: st, sealer: sealer, settings: newSettingsCache(st)}
	ctx := context.Background()
	raw, _ := json.Marshal(map[string]any{
		"sites":     []spec.FullSite{{Domain: "old.com", User: "kp5bda567e097e", Flat: true}},
		"databases": []spec.FullDB{{Engine: "mysql", Name: "old_db", User: "old_user"}},
	})
	s.fullRestoreDone(ctx, raw)
	list, _ := st.ListSites(ctx, nil)
	if len(list) != 1 || list[0].SysUser != "kp5bda567e097e" || list[0].Type != "static" || list[0].DocRoot != "." || !list[0].Flat {
		t.Fatalf("sites: %+v", list)
	}
	dbs, _ := st.ListDatabases(ctx, nil)
	if len(dbs) != 1 || dbs[0].Name != "old_db" || dbs[0].Status != "active" {
		t.Fatalf("databases: %+v", dbs)
	}
}
