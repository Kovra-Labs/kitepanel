-- New websites keep their files directly in the website folder and the
-- panel's own data (PHP sessions, logs, caches) in a hidden .kp folder.
ALTER TABLE sites ADD COLUMN flat INTEGER NOT NULL DEFAULT 0;
