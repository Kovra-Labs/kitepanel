package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

// siteBundle is a website's panel data in a full backup: its row, cron jobs, FTP accounts
// and WAF settings.
type siteBundle struct {
	Site  map[string]any   `json:"site"`
	Crons []map[string]any `json:"crons,omitempty"`
	FTP   []map[string]any `json:"ftp,omitempty"`
	WAF   *wafSiteSettings `json:"waf,omitempty"`
}

// bySite groups exported rows by their site_id.
func bySite(rows map[string]map[string]any) map[string][]map[string]any {
	out := map[string][]map[string]any{}
	for _, r := range rows {
		if id, ok := r["site_id"].(string); ok {
			out[id] = append(out[id], r)
		}
	}
	return out
}

// panelRows attaches the panel's data to a full backup job, so a restore can bring back
// websites and databases that were deleted from the panel since.
func (s *Server) panelRows(ctx context.Context, j *spec.FullBackupJob, siteIDs, dbIDs []string) {
	if rows, err := s.store.ExportRows(ctx, "sites"); err == nil {
		crons, _ := s.store.ExportRows(ctx, "crons")
		ftp, _ := s.store.ExportRows(ctx, "ftp_accounts")
		cronsBy, ftpBy := bySite(crons), bySite(ftp)
		var waf map[string]wafSiteSettings
		if w, err := s.loadWAF(ctx); err == nil {
			waf = w.Sites
		}
		for i := range j.Sites {
			id := siteIDs[i]
			b := siteBundle{Site: rows[id], Crons: cronsBy[id], FTP: ftpBy[id]}
			if ws, ok := waf[id]; ok {
				b.WAF = &ws
			}
			j.Sites[i].Record, _ = json.Marshal(b)
		}
	}
	if rows, err := s.store.ExportRows(ctx, "databases"); err == nil {
		for i := range j.Databases {
			j.Databases[i].Record, _ = json.Marshal(rows[dbIDs[i]])
		}
	}
}

func decodeRow(raw json.RawMessage) (map[string]any, error) {
	var row map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&row); err != nil || row == nil {
		return nil, errors.New("no panel record")
	}
	return row, nil
}

// fullRestoreDone re-adds restored websites and databases that the panel no longer
// lists, with their old ids (the website's Linux user is derived from it).
func (s *Server) fullRestoreDone(ctx context.Context, data json.RawMessage) {
	var out struct {
		Sites     []spec.FullSite `json:"sites"`
		Databases []spec.FullDB   `json:"databases"`
	}
	if json.Unmarshal(data, &out) != nil {
		return
	}
	cats := map[string]bool{}
	if list, err := s.store.ListCategories(ctx); err == nil {
		for _, c := range list {
			cats[c.ID] = true
		}
	}
	added, cronChanged := 0, false
	for _, x := range out.Sites {
		var b siteBundle
		dec := json.NewDecoder(bytes.NewReader(x.Record))
		dec.UseNumber()
		row := map[string]any(nil)
		if len(x.Record) > 0 && dec.Decode(&b) == nil {
			row = b.Site
		}
		if row == nil {
			// Backups made before 0.19.1 have no record: a static website with the same user,
			// whose type can be changed afterwards.
			docRoot := spec.DefaultDocRoot
			if x.Flat {
				docRoot = "."
			}
			row = map[string]any{"id": store.NewID(), "domain": x.Domain, "sys_user": x.User, "type": "static", "aliases": "[]",
				"enabled": true, "upload_mb": int64(64), "doc_root": docRoot, "flat": x.Flat, "created_at": time.Now().Unix(),
				"note": "Restored from a full backup: check the website type."}
		}
		id, _ := row["id"].(string)
		if row["domain"] != x.Domain || id == "" || row["sys_user"] != x.User || (x.Record != nil && store.SysUserFor(id) != x.User) {
			slog.Warn("full restore: website record does not match", "domain", x.Domain)
			continue
		}
		if c, ok := row["category_id"].(string); ok && !cats[c] {
			row["category_id"] = nil
		}
		if env, ok := row["app_env"].(string); ok && env != "" {
			if _, err := s.sealer.Open(env); err != nil {
				row["app_env"] = "" // sealed with another panel's key
			}
		}
		row["status"] = "pending"
		err := s.store.ImportRow(ctx, "sites", row)
		if err != nil && !errors.Is(err, store.ErrConflict) {
			slog.Error("full restore: re-adding website", "domain", x.Domain, "err", err)
			continue
		}
		site, gerr := s.store.SiteByID(ctx, id)
		if gerr != nil || site.Domain != x.Domain {
			continue // the domain now belongs to another website
		}
		if err == nil {
			if _, err := s.queueJob(ctx, nil, &site.ID, spec.ActionSiteApply, "Set up restored website "+site.Domain, "", siteSpec(site)); err != nil {
				_ = s.store.SetSiteStatus(ctx, site.ID, "error")
			}
			added++
		}
		// What still exists is kept as it is; only missing items come back.
		if s.restoreSiteExtras(ctx, site, b) {
			cronChanged = true
		}
	}
	for _, d := range out.Databases {
		row, err := decodeRow(d.Record)
		if err != nil {
			row = map[string]any{"id": store.NewID(), "engine": d.Engine, "name": d.Name, "username": d.User, "created_at": time.Now().Unix()}
		}
		if row["name"] != d.Name || row["engine"] != d.Engine || row["username"] != d.User {
			slog.Warn("full restore: database record does not match", "name", d.Name)
			continue
		}
		if sid, ok := row["site_id"].(string); ok {
			if _, err := s.store.SiteByID(ctx, sid); err != nil {
				row["site_id"] = nil
			}
		}
		for _, k := range []string{"password_sealed", "password_pending"} {
			if v, ok := row[k].(string); ok && v != "" {
				if _, err := s.sealer.Open(v); err != nil {
					row[k] = ""
				}
			}
		}
		row["status"] = "active" // created and imported by the restore
		if err := s.store.ImportRow(ctx, "databases", row); err != nil {
			if !errors.Is(err, store.ErrConflict) {
				slog.Error("full restore: re-adding database", "name", d.Name, "err", err)
			}
			continue
		}
		added++
	}
	if added > 0 {
		slog.Info("full restore: re-added to the panel", "count", added)
	}
	if cronChanged {
		s.syncCron(ctx, nil)
	}
	// Restored WAF files may belong to websites whose WAF settings are gone.
	s.resyncWAFNow(ctx)
}

func (s *Server) resyncWAFNow(ctx context.Context) {
	wafMu.Lock()
	defer wafMu.Unlock()
	if kv, err := s.store.Settings(ctx); err != nil || kv[wafSettingKey] == "" {
		return
	}
	if w, err := s.loadWAF(ctx); err == nil {
		if err := s.syncWAF(ctx, w); err != nil {
			slog.Error("waf sync after full restore", "err", err)
		}
	}
}

// restoreSiteExtras re-adds a website's missing cron jobs, FTP accounts and WAF settings.
// It reports whether cron jobs were added.
func (s *Server) restoreSiteExtras(ctx context.Context, site *store.Site, b siteBundle) bool {
	crons := false
	for _, r := range b.Crons {
		if r["site_id"] != site.ID {
			continue
		}
		if err := s.store.ImportRow(ctx, "crons", r); err == nil {
			crons = true
		} else if !errors.Is(err, store.ErrConflict) {
			slog.Error("full restore: re-adding cron job", "site", site.Domain, "err", err)
		}
	}
	for _, r := range b.FTP {
		name, _ := r["username"].(string)
		if r["site_id"] != site.ID || (spec.FTPAccount{Username: name, SiteUser: site.SysUser, Domain: site.Domain, SFTP: true}).Validate() != nil {
			continue
		}
		r["status"] = "active" // the agent restored the login itself
		if err := s.store.ImportRow(ctx, "ftp_accounts", r); err != nil && !errors.Is(err, store.ErrConflict) {
			slog.Error("full restore: re-adding FTP account", "site", site.Domain, "err", err)
		}
	}
	if b.WAF != nil {
		wafMu.Lock()
		if w, err := s.loadWAF(ctx); err == nil {
			if _, ok := w.Sites[site.ID]; !ok {
				if w.Sites == nil {
					w.Sites = map[string]wafSiteSettings{}
				}
				w.Sites[site.ID] = *b.WAF
				raw, _ := json.Marshal(w)
				_ = s.store.SetSettings(ctx, map[string]string{wafSettingKey: string(raw)})
			}
		}
		wafMu.Unlock()
	}
	return crons
}
