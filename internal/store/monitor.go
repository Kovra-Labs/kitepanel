package store

import (
	"context"
	"database/sql"
	"strings"
)

// Notification channels

type NotifyChannel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Kind       string `json:"kind"`
	Config     string `json:"-"` // sealed JSON
	Enabled    bool   `json:"enabled"`
	LastError  string `json:"last_error"`
	LastSentAt *int64 `json:"last_sent_at"`
	CreatedAt  int64  `json:"created_at"`
}

const channelCols = `id, name, kind, config, enabled, last_error, last_sent_at, created_at`

func scanChannel(row interface{ Scan(...any) error }) (*NotifyChannel, error) {
	c := &NotifyChannel{}
	var last sql.NullInt64
	if err := row.Scan(&c.ID, &c.Name, &c.Kind, &c.Config, &c.Enabled, &c.LastError, &last, &c.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	if last.Valid {
		c.LastSentAt = &last.Int64
	}
	return c, nil
}

func (s *Store) ListChannels(ctx context.Context) ([]*NotifyChannel, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+channelCols+` FROM notify_channels ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []*NotifyChannel{}
	for rows.Next() {
		c, err := scanChannel(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) ChannelByID(ctx context.Context, id string) (*NotifyChannel, error) {
	return scanChannel(s.DB.QueryRowContext(ctx, `SELECT `+channelCols+` FROM notify_channels WHERE id=?`, id))
}

func (s *Store) SaveChannel(ctx context.Context, c *NotifyChannel) error {
	if c.ID == "" {
		c.ID, c.CreatedAt = NewID(), now()
		_, err := s.DB.ExecContext(ctx, `INSERT INTO notify_channels(id, name, kind, config, enabled, created_at) VALUES(?,?,?,?,?,?)`,
			c.ID, c.Name, c.Kind, c.Config, c.Enabled, c.CreatedAt)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE notify_channels SET name=?, config=?, enabled=? WHERE id=?`, c.Name, c.Config, c.Enabled, c.ID)
	return err
}

func (s *Store) DeleteChannel(ctx context.Context, id string) error {
	res, err := s.DB.ExecContext(ctx, `DELETE FROM notify_channels WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// ChannelSent records the outcome of a delivery ("" error = success).
func (s *Store) ChannelSent(ctx context.Context, id, errMsg string) {
	if errMsg == "" {
		_, _ = s.DB.ExecContext(ctx, `UPDATE notify_channels SET last_error='', last_sent_at=? WHERE id=?`, now(), id)
		return
	}
	_, _ = s.DB.ExecContext(ctx, `UPDATE notify_channels SET last_error=? WHERE id=?`, truncateStr(errMsg, 300), id)
}

func truncateStr(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// Alerts

type Alert struct {
	ID         string  `json:"id"`
	Rule       string  `json:"rule"`
	Key        string  `json:"key"`
	Level      string  `json:"level"`
	Title      string  `json:"title"`
	Message    string  `json:"message"`
	SiteID     *string `json:"site_id"`
	Status     string  `json:"status"`
	CreatedAt  int64   `json:"created_at"`
	ResolvedAt *int64  `json:"resolved_at"`
}

const (
	AlertFiring   = "firing"
	AlertResolved = "resolved"
	AlertEvent    = "event"
)

const alertCols = `id, rule, key, level, title, message, site_id, status, created_at, resolved_at`

func scanAlert(row interface{ Scan(...any) error }) (*Alert, error) {
	a := &Alert{}
	var site sql.NullString
	var res sql.NullInt64
	if err := row.Scan(&a.ID, &a.Rule, &a.Key, &a.Level, &a.Title, &a.Message, &site, &a.Status, &a.CreatedAt, &res); err != nil {
		return nil, notFound(err)
	}
	if site.Valid {
		a.SiteID = &site.String
	}
	if res.Valid {
		a.ResolvedAt = &res.Int64
	}
	return a, nil
}

// FiringAlert returns the open alert with this key, if any.
func (s *Store) FiringAlert(ctx context.Context, key string) (*Alert, error) {
	return scanAlert(s.DB.QueryRowContext(ctx, `SELECT `+alertCols+` FROM alerts WHERE key=? AND status='firing' ORDER BY id DESC LIMIT 1`, key))
}

func (s *Store) InsertAlert(ctx context.Context, a *Alert) error {
	a.ID, a.CreatedAt = NewID(), now()
	_, err := s.DB.ExecContext(ctx, `INSERT INTO alerts(id, rule, key, level, title, message, site_id, status, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
		a.ID, a.Rule, a.Key, a.Level, truncateStr(a.Title, 200), truncateStr(a.Message, 2000), a.SiteID, a.Status, a.CreatedAt)
	return err
}

func (s *Store) ResolveAlert(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE alerts SET status='resolved', resolved_at=? WHERE id=? AND status='firing'`, now(), id)
	return err
}

type AlertFilter struct {
	Status string   // "" = all, firing, resolved, event
	Sites  []string // nil = every alert; else only these websites' alerts
}

func (s *Store) ListAlerts(ctx context.Context, f AlertFilter, limit, offset int) ([]*Alert, int, error) {
	where, args := []string{"1=1"}, []any{}
	if f.Status != "" {
		where, args = append(where, "status=?"), append(args, f.Status)
	}
	if f.Sites != nil {
		if len(f.Sites) == 0 {
			return []*Alert{}, 0, nil
		}
		where = append(where, "site_id IN (?"+strings.Repeat(",?", len(f.Sites)-1)+")")
		for _, id := range f.Sites {
			args = append(args, id)
		}
	}
	w := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM alerts WHERE `+w, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+alertCols+` FROM alerts WHERE `+w+` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []*Alert{}
	for rows.Next() {
		a, err := scanAlert(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

// PurgeAlerts drops closed alerts older than before (unix).
func (s *Store) PurgeAlerts(ctx context.Context, before int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM alerts WHERE status<>'firing' AND created_at<?`, before)
	return err
}

// Uptime checks

type UptimeCheck struct {
	ID            string   `json:"id"`
	SiteID        string   `json:"site_id"`
	Domain        string   `json:"domain"`
	Path          string   `json:"path"`
	HTTPS         bool     `json:"https"`
	ExpectStatus  int      `json:"expect_status"`
	Keyword       string   `json:"keyword"`
	IntervalSec   int      `json:"interval_sec"`
	Enabled       bool     `json:"enabled"`
	Up            *bool    `json:"up"`
	LastCode      int      `json:"last_code"`
	LastMS        int      `json:"last_ms"`
	LastError     string   `json:"last_error"`
	LastCheckedAt *int64   `json:"last_checked_at"`
	CreatedAt     int64    `json:"created_at"`
	Uptime24h     *float64 `json:"uptime_24h"`
}

const uptimeCols = `u.id, u.site_id, s.domain, u.path, u.https, u.expect_status, u.keyword, u.interval_sec, u.enabled, u.up, u.last_code, u.last_ms, u.last_error, u.last_checked_at, u.created_at`

func scanUptime(row interface{ Scan(...any) error }) (*UptimeCheck, error) {
	c := &UptimeCheck{}
	var up sql.NullBool
	var last sql.NullInt64
	if err := row.Scan(&c.ID, &c.SiteID, &c.Domain, &c.Path, &c.HTTPS, &c.ExpectStatus, &c.Keyword, &c.IntervalSec, &c.Enabled, &up, &c.LastCode, &c.LastMS, &c.LastError, &last, &c.CreatedAt); err != nil {
		return nil, notFound(err)
	}
	if up.Valid {
		c.Up = &up.Bool
	}
	if last.Valid {
		c.LastCheckedAt = &last.Int64
	}
	return c, nil
}

// ListUptimeChecks returns checks of the given websites (nil = all), with their 24h uptime.
func (s *Store) ListUptimeChecks(ctx context.Context, sites []string) ([]*UptimeCheck, error) {
	q, args := `SELECT `+uptimeCols+` FROM uptime_checks u JOIN sites s ON s.id=u.site_id`, []any{}
	if sites != nil {
		if len(sites) == 0 {
			return []*UptimeCheck{}, nil
		}
		q += ` WHERE u.site_id IN (?` + strings.Repeat(",?", len(sites)-1) + `)`
		for _, id := range sites {
			args = append(args, id)
		}
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY s.domain, u.path`, args...)
	if err != nil {
		return nil, err
	}
	out := []*UptimeCheck{}
	byID := map[string]*UptimeCheck{}
	for rows.Next() {
		c, err := scanUptime(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		out = append(out, c)
		byID[c.ID] = c
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// One grouped query for every check's 24h uptime (no N+1).
	ur, err := s.DB.QueryContext(ctx, `SELECT check_id, AVG(up)*100 FROM uptime_results WHERE ts>? GROUP BY check_id`, now()-86400)
	if err != nil {
		return nil, err
	}
	defer ur.Close()
	for ur.Next() {
		var id string
		var pct float64
		if err := ur.Scan(&id, &pct); err != nil {
			return nil, err
		}
		if c := byID[id]; c != nil {
			c.Uptime24h = &pct
		}
	}
	return out, ur.Err()
}

func (s *Store) UptimeCheckByID(ctx context.Context, id string) (*UptimeCheck, error) {
	return scanUptime(s.DB.QueryRowContext(ctx, `SELECT `+uptimeCols+` FROM uptime_checks u JOIN sites s ON s.id=u.site_id WHERE u.id=?`, id))
}

func (s *Store) SaveUptimeCheck(ctx context.Context, c *UptimeCheck) error {
	if c.ID == "" {
		c.ID, c.CreatedAt = NewID(), now()
		_, err := s.DB.ExecContext(ctx, `INSERT INTO uptime_checks(id, site_id, path, https, expect_status, keyword, interval_sec, enabled, created_at) VALUES(?,?,?,?,?,?,?,?,?)`,
			c.ID, c.SiteID, c.Path, c.HTTPS, c.ExpectStatus, c.Keyword, c.IntervalSec, c.Enabled, c.CreatedAt)
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE uptime_checks SET path=?, https=?, expect_status=?, keyword=?, interval_sec=?, enabled=? WHERE id=?`,
		c.Path, c.HTTPS, c.ExpectStatus, c.Keyword, c.IntervalSec, c.Enabled, c.ID)
	return err
}

func (s *Store) DeleteUptimeCheck(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM uptime_checks WHERE id=?`, id)
	return err
}

// RecordUptime stores one check result.
func (s *Store) RecordUptime(ctx context.Context, id string, up bool, code, ms int, errMsg string) error {
	t := now()
	if _, err := s.DB.ExecContext(ctx, `INSERT INTO uptime_results(check_id, ts, up, code, ms) VALUES(?,?,?,?,?)`, id, t, up, code, ms); err != nil {
		return err
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE uptime_checks SET up=?, last_code=?, last_ms=?, last_error=?, last_checked_at=? WHERE id=?`,
		up, code, ms, truncateStr(errMsg, 300), t, id)
	return err
}

type UptimePoint struct {
	TS   int64 `json:"ts"`
	Up   bool  `json:"up"`
	Code int   `json:"code"`
	MS   int   `json:"ms"`
}

func (s *Store) UptimeHistory(ctx context.Context, id string, since int64) ([]UptimePoint, error) {
	// Enough for the longest range (30 days) of a check every minute.
	rows, err := s.DB.QueryContext(ctx, `SELECT ts, up, code, ms FROM uptime_results WHERE check_id=? AND ts>=? ORDER BY ts LIMIT 45000`, id, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UptimePoint{}
	for rows.Next() {
		var p UptimePoint
		if err := rows.Scan(&p.TS, &p.Up, &p.Code, &p.MS); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) PurgeUptime(ctx context.Context, before int64) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM uptime_results WHERE ts<?`, before)
	return err
}
