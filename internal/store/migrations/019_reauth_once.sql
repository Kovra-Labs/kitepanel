-- Per account: a sensitive action asks for the password once per sign-in instead of every 15 minutes.
ALTER TABLE users ADD COLUMN reauth_once INTEGER NOT NULL DEFAULT 0;
