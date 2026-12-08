-- kitepanel:no-foreign-keys
-- v0.6: every primary key becomes a UUIDv7 (time-ordered, so ORDER BY id keeps creation order).
-- Websites keep their Linux user (kp<old id>) in the new sys_user column, so nothing changes on the server.

ALTER TABLE users ADD COLUMN uuid TEXT;
UPDATE users SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));
ALTER TABLE categories ADD COLUMN uuid TEXT;
UPDATE categories SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));
ALTER TABLE servers ADD COLUMN uuid TEXT;
UPDATE servers SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));
ALTER TABLE sites ADD COLUMN uuid TEXT;
UPDATE sites SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));
ALTER TABLE databases ADD COLUMN uuid TEXT;
UPDATE databases SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));
ALTER TABLE crons ADD COLUMN uuid TEXT;
UPDATE crons SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));
ALTER TABLE jobs ADD COLUMN uuid TEXT;
UPDATE jobs SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));
ALTER TABLE audit_logs ADD COLUMN uuid TEXT;
UPDATE audit_logs SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));
ALTER TABLE api_keys ADD COLUMN uuid TEXT;
UPDATE api_keys SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));
ALTER TABLE ftp_accounts ADD COLUMN uuid TEXT;
UPDATE ftp_accounts SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));
ALTER TABLE backup_schedules ADD COLUMN uuid TEXT;
UPDATE backup_schedules SET uuid = substr(printf('%012x', created_at * 1000 + (id % 1000)),1,8)||'-'||substr(printf('%012x', created_at * 1000 + (id % 1000)),9,4)||'-7'||substr(lower(hex(randomblob(2))),2)||'-'||substr('89ab',1+(abs(random())%4),1)||substr(lower(hex(randomblob(2))),2)||'-'||lower(hex(randomblob(6)));

UPDATE settings SET value = json_set(value, '$.sites', json((
    SELECT json_group_object(COALESCE((SELECT uuid FROM sites WHERE id = CAST(e.key AS INTEGER)), e.key), json(e.value))
    FROM json_each(settings.value, '$.sites') e)))
WHERE key = 'waf' AND json_valid(value) AND json_type(value, '$.sites') = 'object';

CREATE TABLE users_new (
    id            TEXT PRIMARY KEY NOT NULL,
    username      TEXT NOT NULL UNIQUE COLLATE NOCASE,
    email         TEXT NOT NULL DEFAULT '',
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL CHECK (role IN ('owner','admin','developer','viewer')),
    totp_secret   TEXT NOT NULL DEFAULT '',
    totp_enabled  INTEGER NOT NULL DEFAULT 0,
    theme         TEXT NOT NULL DEFAULT 'system',
    disabled      INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    last_login_at INTEGER
);
INSERT INTO users_new SELECT uuid, username, email, password_hash, role, totp_secret, totp_enabled, theme, disabled, created_at, last_login_at FROM users;

CREATE TABLE sessions_new (
    token_hash  TEXT PRIMARY KEY,
    user_id     TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    csrf        TEXT NOT NULL,
    mfa_pending INTEGER NOT NULL DEFAULT 0,
    ip          TEXT NOT NULL DEFAULT '',
    user_agent  TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    expires_at  INTEGER NOT NULL
);
INSERT INTO sessions_new SELECT token_hash, (SELECT uuid FROM users WHERE id = sessions.user_id), csrf, mfa_pending, ip, user_agent, created_at, expires_at FROM sessions;

CREATE TABLE categories_new (
    id          TEXT PRIMARY KEY NOT NULL,
    name        TEXT NOT NULL UNIQUE COLLATE NOCASE,
    color       TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL
);
INSERT INTO categories_new SELECT uuid, name, color, description, created_at FROM categories;

CREATE TABLE servers_new (
    id            TEXT PRIMARY KEY NOT NULL,
    name          TEXT NOT NULL,
    category_id   TEXT REFERENCES categories(id) ON DELETE SET NULL,
    secret_hash   TEXT NOT NULL DEFAULT '',
    hostname      TEXT NOT NULL DEFAULT '',
    os            TEXT NOT NULL DEFAULT '',
    os_version    TEXT NOT NULL DEFAULT '',
    arch          TEXT NOT NULL DEFAULT '',
    agent_version TEXT NOT NULL DEFAULT '',
    ip            TEXT NOT NULL DEFAULT '',
    cpus          INTEGER NOT NULL DEFAULT 0,
    mem_total     INTEGER NOT NULL DEFAULT 0,
    apps          TEXT NOT NULL DEFAULT '[]',
    last_seen_at  INTEGER,
    created_at    INTEGER NOT NULL
);
INSERT INTO servers_new SELECT uuid, name, (SELECT uuid FROM categories WHERE id = servers.category_id), secret_hash, hostname, os, os_version, arch, agent_version, ip, cpus, mem_total, apps, last_seen_at, created_at FROM servers;

CREATE TABLE enroll_tokens_new (
    token_hash TEXT PRIMARY KEY,
    server_id  TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
);
INSERT INTO enroll_tokens_new SELECT token_hash, (SELECT uuid FROM servers WHERE id = enroll_tokens.server_id), expires_at FROM enroll_tokens;

CREATE TABLE metrics_new (
    server_id TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    ts        INTEGER NOT NULL,
    cpu       REAL NOT NULL,
    mem       REAL NOT NULL,
    disk      REAL NOT NULL,
    load1     REAL NOT NULL,
    net_rx    REAL NOT NULL,
    net_tx    REAL NOT NULL,
    PRIMARY KEY (server_id, ts)
) WITHOUT ROWID;
INSERT INTO metrics_new SELECT (SELECT uuid FROM servers WHERE id = metrics.server_id), ts, cpu, mem, disk, load1, net_rx, net_tx FROM metrics;

CREATE TABLE sites_new (
    id              TEXT PRIMARY KEY NOT NULL,
    sys_user        TEXT NOT NULL UNIQUE,
    domain          TEXT NOT NULL UNIQUE,
    aliases         TEXT NOT NULL DEFAULT '[]',
    type            TEXT NOT NULL CHECK (type IN ('php','static','proxy','node','python','go')),
    preset          TEXT NOT NULL DEFAULT 'default',
    php_version     TEXT NOT NULL DEFAULT '',
    proxy_url       TEXT NOT NULL DEFAULT '',
    runtime_version TEXT NOT NULL DEFAULT '',
    app_port        INTEGER NOT NULL DEFAULT 0,
    app_command     TEXT NOT NULL DEFAULT '',
    app_build       TEXT NOT NULL DEFAULT '',
    app_env         TEXT NOT NULL DEFAULT '',
    ssl             INTEGER NOT NULL DEFAULT 0,
    force_https     INTEGER NOT NULL DEFAULT 0,
    enabled         INTEGER NOT NULL DEFAULT 1,
    upload_mb       INTEGER NOT NULL DEFAULT 64,
    category_id     TEXT REFERENCES categories(id) ON DELETE SET NULL,
    note            TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'pending',
    ssl_expires_at  INTEGER,
    created_at      INTEGER NOT NULL,
    wildcard        INTEGER NOT NULL DEFAULT 0,
    ssl_dns         TEXT NOT NULL DEFAULT ''
);
INSERT INTO sites_new SELECT uuid, 'kp' || id, domain, aliases, type, preset, php_version, proxy_url, runtime_version, app_port, app_command, app_build, app_env,
    ssl, force_https, enabled, upload_mb, (SELECT uuid FROM categories WHERE id = sites.category_id), note, status, ssl_expires_at, created_at, wildcard, ssl_dns FROM sites;

CREATE TABLE user_sites_new (
    user_id TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    site_id TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, site_id)
);
INSERT INTO user_sites_new SELECT (SELECT uuid FROM users WHERE id = user_sites.user_id), (SELECT uuid FROM sites WHERE id = user_sites.site_id) FROM user_sites;

CREATE TABLE databases_new (
    id         TEXT PRIMARY KEY NOT NULL,
    engine     TEXT NOT NULL CHECK (engine IN ('mysql','postgresql')),
    name       TEXT NOT NULL,
    username   TEXT NOT NULL,
    site_id    TEXT REFERENCES sites(id) ON DELETE SET NULL,
    note       TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL DEFAULT 'pending',
    created_at INTEGER NOT NULL,
    UNIQUE (engine, name),
    UNIQUE (engine, username)
);
INSERT INTO databases_new SELECT uuid, engine, name, username, (SELECT uuid FROM sites WHERE id = databases.site_id), note, status, created_at FROM databases;

CREATE TABLE crons_new (
    id          TEXT PRIMARY KEY NOT NULL,
    site_id     TEXT REFERENCES sites(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    schedule    TEXT NOT NULL,
    command     TEXT NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  INTEGER NOT NULL
);
INSERT INTO crons_new SELECT uuid, (SELECT uuid FROM sites WHERE id = crons.site_id), name, schedule, command, enabled, created_at FROM crons;

CREATE TABLE jobs_new (
    id          TEXT PRIMARY KEY NOT NULL,
    server_id   TEXT NOT NULL REFERENCES servers(id) ON DELETE CASCADE,
    user_id     TEXT REFERENCES users(id) ON DELETE SET NULL,
    site_id     TEXT,
    action      TEXT NOT NULL,
    params      TEXT NOT NULL DEFAULT '{}',
    status      TEXT NOT NULL DEFAULT 'queued',
    output      TEXT NOT NULL DEFAULT '',
    error       TEXT NOT NULL DEFAULT '',
    created_at  INTEGER NOT NULL,
    finished_at INTEGER
);
-- Record ids inside params are only needed while a job runs; jobs cut short by the upgrade fail.
INSERT INTO jobs_new SELECT uuid, (SELECT uuid FROM servers WHERE id = jobs.server_id), (SELECT uuid FROM users WHERE id = jobs.user_id), (SELECT uuid FROM sites WHERE id = jobs.site_id), action,
    CASE WHEN json_valid(params) THEN json_remove(params, '$.id') ELSE params END,
    CASE WHEN status IN ('queued','running') THEN 'failed' ELSE status END, output,
    CASE WHEN status IN ('queued','running') THEN 'interrupted by the panel upgrade' ELSE error END,
    created_at, CASE WHEN status IN ('queued','running') THEN created_at ELSE finished_at END FROM jobs;

CREATE TABLE audit_logs_new (
    id         TEXT PRIMARY KEY NOT NULL,
    user_id    TEXT,
    username   TEXT NOT NULL DEFAULT '',
    action     TEXT NOT NULL,
    target     TEXT NOT NULL DEFAULT '',
    ip         TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL
);
INSERT INTO audit_logs_new SELECT uuid, (SELECT uuid FROM users WHERE id = audit_logs.user_id), username, action, target, ip, created_at FROM audit_logs;

CREATE TABLE api_keys_new (
    id           TEXT PRIMARY KEY NOT NULL,
    user_id      TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    name         TEXT NOT NULL,
    prefix       TEXT NOT NULL,
    token_hash   TEXT NOT NULL UNIQUE,
    scopes       TEXT NOT NULL DEFAULT '[]',
    site_ids     TEXT,               -- JSON array of website ids; NULL = every website the owner can access
    allowed_ips  TEXT NOT NULL DEFAULT '',
    expires_at   INTEGER,
    created_at   INTEGER NOT NULL,
    last_used_at INTEGER,
    last_used_ip TEXT NOT NULL DEFAULT ''
);
INSERT INTO api_keys_new SELECT uuid, (SELECT uuid FROM users WHERE id = api_keys.user_id), name, prefix, token_hash, scopes,
    CASE WHEN site_ids IS NULL THEN NULL ELSE (SELECT COALESCE(json_group_array(s.uuid), '[]') FROM json_each(api_keys.site_ids) e JOIN sites s ON s.id = e.value) END,
    allowed_ips, expires_at, created_at, last_used_at, last_used_ip FROM api_keys;

CREATE TABLE ftp_accounts_new (
    id         TEXT PRIMARY KEY NOT NULL,
    site_id    TEXT NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    username   TEXT NOT NULL UNIQUE,
    sftp       INTEGER NOT NULL DEFAULT 1,
    ftp        INTEGER NOT NULL DEFAULT 0,
    note       TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL DEFAULT 'pending',
    created_at INTEGER NOT NULL
);
INSERT INTO ftp_accounts_new SELECT uuid, (SELECT uuid FROM sites WHERE id = ftp_accounts.site_id), username, sftp, ftp, note, status, created_at FROM ftp_accounts;

CREATE TABLE backup_schedules_new (
    id         TEXT PRIMARY KEY NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('site','database','panel')),
    target_id  TEXT NOT NULL DEFAULT '',
    frequency  TEXT NOT NULL CHECK (frequency IN ('daily','weekly')),
    hour       INTEGER NOT NULL DEFAULT 3,
    weekday    INTEGER NOT NULL DEFAULT 0,
    keep       INTEGER NOT NULL DEFAULT 7,
    enabled    INTEGER NOT NULL DEFAULT 1,
    last_run   INTEGER,
    created_at INTEGER NOT NULL,
    UNIQUE (kind, target_id)
);
INSERT INTO backup_schedules_new SELECT uuid, kind,
    CASE kind WHEN 'site' THEN (SELECT uuid FROM sites WHERE id = backup_schedules.target_id) WHEN 'database' THEN (SELECT uuid FROM databases WHERE id = backup_schedules.target_id) ELSE '' END,
    frequency, hour, weekday, keep, enabled, last_run, created_at FROM backup_schedules
    WHERE kind = 'panel' OR (kind = 'site' AND target_id IN (SELECT id FROM sites)) OR (kind = 'database' AND target_id IN (SELECT id FROM databases));

DROP TABLE users;
ALTER TABLE users_new RENAME TO users;
DROP TABLE sessions;
ALTER TABLE sessions_new RENAME TO sessions;
DROP TABLE categories;
ALTER TABLE categories_new RENAME TO categories;
DROP TABLE servers;
ALTER TABLE servers_new RENAME TO servers;
DROP TABLE enroll_tokens;
ALTER TABLE enroll_tokens_new RENAME TO enroll_tokens;
DROP TABLE metrics;
ALTER TABLE metrics_new RENAME TO metrics;
DROP TABLE sites;
ALTER TABLE sites_new RENAME TO sites;
DROP TABLE user_sites;
ALTER TABLE user_sites_new RENAME TO user_sites;
DROP TABLE databases;
ALTER TABLE databases_new RENAME TO databases;
DROP TABLE crons;
ALTER TABLE crons_new RENAME TO crons;
DROP TABLE jobs;
ALTER TABLE jobs_new RENAME TO jobs;
DROP TABLE audit_logs;
ALTER TABLE audit_logs_new RENAME TO audit_logs;
DROP TABLE api_keys;
ALTER TABLE api_keys_new RENAME TO api_keys;
DROP TABLE ftp_accounts;
ALTER TABLE ftp_accounts_new RENAME TO ftp_accounts;
DROP TABLE backup_schedules;
ALTER TABLE backup_schedules_new RENAME TO backup_schedules;

CREATE INDEX idx_sessions_user ON sessions(user_id);
CREATE INDEX idx_jobs_server ON jobs(server_id, id DESC);
CREATE INDEX idx_jobs_site ON jobs(site_id);
CREATE INDEX idx_audit_created ON audit_logs(created_at DESC);
CREATE INDEX idx_api_keys_user ON api_keys(user_id);
CREATE INDEX idx_sites_port ON sites(app_port) WHERE app_port > 0;
