-- v0.25: notification channels, alert history and uptime checks.
CREATE TABLE notify_channels (
    id         TEXT PRIMARY KEY NOT NULL,
    name       TEXT NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('email','telegram','webhook')),
    config     TEXT NOT NULL, -- JSON sealed with the panel key (holds passwords and tokens)
    enabled    INTEGER NOT NULL DEFAULT 1,
    last_error TEXT NOT NULL DEFAULT '',
    last_sent_at INTEGER,
    created_at INTEGER NOT NULL
);

CREATE TABLE alerts (
    id          TEXT PRIMARY KEY NOT NULL,
    rule        TEXT NOT NULL,           -- cpu, memory, disk, load, service, ssl, agent, uptime, backup, login, waf, update
    key         TEXT NOT NULL,           -- dedupe key, e.g. "service:nginx", "ssl:<site id>"
    level       TEXT NOT NULL,           -- info | warning | critical
    title       TEXT NOT NULL,
    message     TEXT NOT NULL DEFAULT '',
    site_id     TEXT REFERENCES sites(id) ON DELETE SET NULL,
    status      TEXT NOT NULL,           -- firing | resolved | event
    created_at  INTEGER NOT NULL,
    resolved_at INTEGER
);
CREATE INDEX idx_alerts_status ON alerts(status, key);
CREATE INDEX idx_alerts_created ON alerts(created_at);

CREATE TABLE uptime_checks (
    id            TEXT PRIMARY KEY NOT NULL,
    site_id       TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    path          TEXT NOT NULL DEFAULT '/',
    https         INTEGER NOT NULL DEFAULT 1,
    expect_status INTEGER NOT NULL DEFAULT 0, -- 0 = any status below 400
    keyword       TEXT NOT NULL DEFAULT '',
    interval_sec  INTEGER NOT NULL DEFAULT 300,
    enabled       INTEGER NOT NULL DEFAULT 1,
    up            INTEGER,                     -- NULL until the first check
    last_code     INTEGER NOT NULL DEFAULT 0,
    last_ms       INTEGER NOT NULL DEFAULT 0,
    last_error    TEXT NOT NULL DEFAULT '',
    last_checked_at INTEGER,
    created_at    INTEGER NOT NULL
);
CREATE INDEX idx_uptime_site ON uptime_checks(site_id);

CREATE TABLE uptime_results (
    check_id TEXT NOT NULL REFERENCES uptime_checks(id) ON DELETE CASCADE,
    ts       INTEGER NOT NULL,
    up       INTEGER NOT NULL,
    code     INTEGER NOT NULL DEFAULT 0,
    ms       INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX idx_uptime_results ON uptime_results(check_id, ts);
