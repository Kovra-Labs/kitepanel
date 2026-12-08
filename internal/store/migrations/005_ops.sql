-- v0.5: wildcard certificates (DNS challenge), FTP/SFTP accounts, scheduled backups.
ALTER TABLE sites ADD COLUMN wildcard INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sites ADD COLUMN ssl_dns TEXT NOT NULL DEFAULT ''; -- DNS account id; '' = HTTP challenge

CREATE TABLE ftp_accounts (
    id         INTEGER PRIMARY KEY,
    site_id    INTEGER NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
    username   TEXT NOT NULL UNIQUE,
    sftp       INTEGER NOT NULL DEFAULT 1,
    ftp        INTEGER NOT NULL DEFAULT 0,
    note       TEXT NOT NULL DEFAULT '',
    status     TEXT NOT NULL DEFAULT 'pending',
    created_at INTEGER NOT NULL
);

CREATE TABLE backup_schedules (
    id         INTEGER PRIMARY KEY,
    kind       TEXT NOT NULL CHECK (kind IN ('site','database','panel')),
    target_id  INTEGER NOT NULL DEFAULT 0,
    frequency  TEXT NOT NULL CHECK (frequency IN ('daily','weekly')),
    hour       INTEGER NOT NULL DEFAULT 3,
    weekday    INTEGER NOT NULL DEFAULT 0,
    keep       INTEGER NOT NULL DEFAULT 7,
    enabled    INTEGER NOT NULL DEFAULT 1,
    last_run   INTEGER,
    created_at INTEGER NOT NULL,
    UNIQUE (kind, target_id)
);
