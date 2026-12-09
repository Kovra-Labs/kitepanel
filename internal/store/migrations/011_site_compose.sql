-- kitepanel:no-foreign-keys
-- Websites can run a Docker Compose project: the type check gains 'compose'.
CREATE TABLE sites_new (
    id              TEXT PRIMARY KEY NOT NULL,
    sys_user        TEXT NOT NULL UNIQUE,
    domain          TEXT NOT NULL UNIQUE,
    aliases         TEXT NOT NULL DEFAULT '[]',
    type            TEXT NOT NULL CHECK (type IN ('php','static','proxy','node','python','go','compose')),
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
    ssl_dns         TEXT NOT NULL DEFAULT '',
    error_pages     TEXT NOT NULL DEFAULT 'panel',
    error_html      TEXT NOT NULL DEFAULT '',
    doc_root        TEXT NOT NULL DEFAULT 'public',
    nginx_conf      TEXT NOT NULL DEFAULT '',
    flat            INTEGER NOT NULL DEFAULT 0
);
INSERT INTO sites_new (id, sys_user, domain, aliases, type, preset, php_version, proxy_url, runtime_version, app_port, app_command, app_build, app_env,
    ssl, force_https, enabled, upload_mb, category_id, note, status, ssl_expires_at, created_at, wildcard, ssl_dns, error_pages, error_html, doc_root, nginx_conf, flat)
SELECT id, sys_user, domain, aliases, type, preset, php_version, proxy_url, runtime_version, app_port, app_command, app_build, app_env,
    ssl, force_https, enabled, upload_mb, category_id, note, status, ssl_expires_at, created_at, wildcard, ssl_dns, error_pages, error_html, doc_root, nginx_conf, flat FROM sites;
DROP TABLE sites;
ALTER TABLE sites_new RENAME TO sites;
CREATE INDEX idx_sites_port ON sites(app_port) WHERE app_port > 0;
