-- Single-host panel: websites, databases, cron jobs and per-app settings.
CREATE TABLE sites (
    id             INTEGER PRIMARY KEY,
    domain         TEXT NOT NULL UNIQUE,
    aliases        TEXT NOT NULL DEFAULT '[]',
    type           TEXT NOT NULL CHECK (type IN ('php','static','proxy')),
    preset         TEXT NOT NULL DEFAULT 'default',
    php_version    TEXT NOT NULL DEFAULT '',
    proxy_url      TEXT NOT NULL DEFAULT '',
    ssl            INTEGER NOT NULL DEFAULT 0,
    force_https    INTEGER NOT NULL DEFAULT 0,
    enabled        INTEGER NOT NULL DEFAULT 1,
    upload_mb      INTEGER NOT NULL DEFAULT 64,
    category_id    INTEGER REFERENCES categories(id) ON DELETE SET NULL,
    note           TEXT NOT NULL DEFAULT '',
    status         TEXT NOT NULL DEFAULT 'pending',
    ssl_expires_at INTEGER,
    created_at     INTEGER NOT NULL
);

CREATE TABLE user_sites (
    user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    site_id INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    PRIMARY KEY (user_id, site_id)
);

CREATE TABLE databases (
    id         INTEGER PRIMARY KEY,
    engine     TEXT NOT NULL CHECK (engine IN ('mysql','postgresql')),
    name       TEXT NOT NULL,
    username   TEXT NOT NULL,
    site_id    INTEGER REFERENCES sites(id) ON DELETE SET NULL,
    note       TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL DEFAULT 'pending',
    created_at INTEGER NOT NULL,
    UNIQUE (engine, name),
    UNIQUE (engine, username)
);

CREATE TABLE crons (
    id          INTEGER PRIMARY KEY,
    site_id     INTEGER REFERENCES sites(id) ON DELETE CASCADE,
    name        TEXT NOT NULL,
    schedule    TEXT NOT NULL,
    command     TEXT NOT NULL,
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  INTEGER NOT NULL
);

CREATE TABLE app_configs (
    app_id  TEXT NOT NULL,
    version TEXT NOT NULL,
    vals    TEXT NOT NULL DEFAULT '{}',
    PRIMARY KEY (app_id, version)
);

ALTER TABLE jobs ADD COLUMN site_id INTEGER;
CREATE INDEX idx_jobs_site ON jobs(site_id);

DROP TABLE user_servers;
