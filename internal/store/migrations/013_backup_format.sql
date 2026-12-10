-- Archive format of scheduled website backups: '' (tar.gz) or zip.
ALTER TABLE backup_schedules ADD COLUMN format TEXT NOT NULL DEFAULT '';
