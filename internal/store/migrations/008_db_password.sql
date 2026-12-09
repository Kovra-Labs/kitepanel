-- Database passwords, sealed with the panel key so they can be shown again and copied.
-- A new password waits in password_pending until the server confirms the change.
ALTER TABLE databases ADD COLUMN password_sealed TEXT NOT NULL DEFAULT '';
ALTER TABLE databases ADD COLUMN password_pending TEXT NOT NULL DEFAULT '';
