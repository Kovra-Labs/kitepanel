-- kitepanel:no-foreign-keys
-- Website and server categories are gone: drop the table and the category_id columns.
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
    flat            INTEGER NOT NULL DEFAULT 0,
    docker_access   INTEGER NOT NULL DEFAULT 0
);
INSERT INTO sites_new (id, sys_user, domain, aliases, type, preset, php_version, proxy_url, runtime_version, app_port, app_command, app_build, app_env,
    ssl, force_https, enabled, upload_mb, note, status, ssl_expires_at, created_at, wildcard, ssl_dns, error_pages, error_html, doc_root, nginx_conf, flat, docker_access)
SELECT id, sys_user, domain, aliases, type, preset, php_version, proxy_url, runtime_version, app_port, app_command, app_build, app_env,
    ssl, force_https, enabled, upload_mb, note, status, ssl_expires_at, created_at, wildcard, ssl_dns, error_pages, error_html, doc_root, nginx_conf, flat, docker_access FROM sites;
DROP TABLE sites;
ALTER TABLE sites_new RENAME TO sites;
CREATE INDEX idx_sites_port ON sites(app_port) WHERE app_port > 0;

CREATE TABLE servers_new (
    id            TEXT PRIMARY KEY NOT NULL,
    name          TEXT NOT NULL,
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
INSERT INTO servers_new (id, name, secret_hash, hostname, os, os_version, arch, agent_version, ip, cpus, mem_total, apps, last_seen_at, created_at)
SELECT id, name, secret_hash, hostname, os, os_version, arch, agent_version, ip, cpus, mem_total, apps, last_seen_at, created_at FROM servers;
DROP TABLE servers;
ALTER TABLE servers_new RENAME TO servers;

DROP TABLE categories;
