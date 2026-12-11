-- WAF history copied from the websites' logs (api/wafhistory.go), kept for good: log rotation no longer resets it.
CREATE TABLE waf_events (
    id      INTEGER PRIMARY KEY,
    site    TEXT    NOT NULL,
    t       INTEGER NOT NULL,
    ip      TEXT    NOT NULL,
    country TEXT    NOT NULL DEFAULT '',
    rule    TEXT    NOT NULL DEFAULT '',
    method  TEXT    NOT NULL DEFAULT '',
    path    TEXT    NOT NULL DEFAULT '',
    status  INTEGER NOT NULL DEFAULT 0,
    ua      TEXT    NOT NULL DEFAULT '',
    hits    INTEGER NOT NULL DEFAULT 1 -- identical requests in the same minute
);
CREATE INDEX waf_events_t ON waf_events(t);
CREATE INDEX waf_events_site_t ON waf_events(site, t);

-- Requests and blocks per website: 5-minute rows (span 300), folded into hours (3600) after two days.
CREATE TABLE waf_series (
    site     TEXT    NOT NULL,
    span     INTEGER NOT NULL,
    t        INTEGER NOT NULL,
    requests INTEGER NOT NULL DEFAULT 0,
    blocked  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (site, span, t)
) WITHOUT ROWID;
CREATE INDEX waf_series_span_t ON waf_series(span, t); -- folding

-- Blocks per rule, country and IP: hourly rows, folded into days after two days. extra = an IP's country.
CREATE TABLE waf_keys (
    site  TEXT    NOT NULL,
    span  INTEGER NOT NULL,
    t     INTEGER NOT NULL,
    kind  TEXT    NOT NULL,
    key   TEXT    NOT NULL,
    n     INTEGER NOT NULL,
    extra TEXT    NOT NULL DEFAULT '',
    PRIMARY KEY (site, span, t, kind, key)
) WITHOUT ROWID;
CREATE INDEX waf_keys_kind_t ON waf_keys(kind, t);
CREATE INDEX waf_keys_span_t ON waf_keys(span, t); -- folding

-- Where reading each website log stopped (inode + byte position), and whether its rotated copies were imported.
CREATE TABLE waf_cursors (
    site     TEXT    NOT NULL,
    kind     TEXT    NOT NULL,
    inode    INTEGER NOT NULL DEFAULT 0,
    pos      INTEGER NOT NULL DEFAULT 0,
    imported INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (site, kind)
) WITHOUT ROWID;

-- First import of rotated copies: lines done per file (by inode), so a restart never counts a file twice.
CREATE TABLE waf_imports (
    site  TEXT    NOT NULL,
    kind  TEXT    NOT NULL,
    inode INTEGER NOT NULL,
    lines INTEGER NOT NULL DEFAULT 0,
    done  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (site, kind, inode)
) WITHOUT ROWID;
