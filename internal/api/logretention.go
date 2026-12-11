package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"

	"github.com/kitepanel/kitepanel/internal/spec"
	"github.com/kitepanel/kitepanel/internal/store"
)

// How many days the websites' raw log files are kept (logrotate on the host); the WAF history
// in the database is kept regardless.

const logRetentionApplied = "log_retention_applied" // the value the agent last confirmed

// syncLogRetention sends the setting to the agent unless the agent already confirmed it.
func (s *Server) syncLogRetention(ctx context.Context, actor *string) {
	days, _ := strconv.Atoi(s.settings.Get("log_retention_days"))
	job := spec.LogRetention{Days: days}
	if job.Validate() != nil {
		return
	}
	if kv, err := s.store.Settings(ctx); err != nil || kv[logRetentionApplied] == strconv.Itoa(days) {
		return
	}
	if _, err := s.queueJobMeta(ctx, actor, nil, spec.ActionLogRetention, "Keep website logs for "+strconv.Itoa(days)+" days", "", job, map[string]any{"days": days}); err != nil {
		slog.Warn("log retention", "err", err)
	}
}

func (s *Server) logRetentionDone(ctx context.Context, j *store.Job) {
	var p spec.LogRetention
	if json.Unmarshal([]byte(j.Params), &p) == nil && p.Validate() == nil {
		_ = s.store.SetSettings(ctx, map[string]string{logRetentionApplied: strconv.Itoa(p.Days)})
	}
}
