-- kitepanel:no-foreign-keys
-- Backup schedules may also be "full" (the whole server).
CREATE TABLE backup_schedules_new (
    id         TEXT PRIMARY KEY NOT NULL,
    kind       TEXT NOT NULL CHECK (kind IN ('site','database','panel','full')),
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
INSERT INTO backup_schedules_new SELECT id, kind, target_id, frequency, hour, weekday, keep, enabled, last_run, created_at FROM backup_schedules;
DROP TABLE backup_schedules;
ALTER TABLE backup_schedules_new RENAME TO backup_schedules;
