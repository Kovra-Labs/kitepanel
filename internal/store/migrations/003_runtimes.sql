-- kitepanel:no-foreign-keys
-- Websites can run Node.js, Python or Go apps behind Nginx.
CREATE TABLE sites_new (
    id              INTEGER PRIMARY KEY,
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
    category_id     INTEGER REFERENCES categories(id) ON DELETE SET NULL,
    note            TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT 'pending',
    ssl_expires_at  INTEGER,
    created_at      INTEGER NOT NULL
);
INSERT INTO sites_new (id, domain, aliases, type, preset, php_version, proxy_url, ssl, force_https, enabled, upload_mb, category_id, note, status, ssl_expires_at, created_at)
    SELECT id, domain, aliases, type, preset, php_version, proxy_url, ssl, force_https, enabled, upload_mb, category_id, note, status, ssl_expires_at, created_at FROM sites;
DROP TABLE sites;
ALTER TABLE sites_new RENAME TO sites;
CREATE INDEX idx_sites_port ON sites(app_port) WHERE app_port > 0;
