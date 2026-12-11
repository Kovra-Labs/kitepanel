-- Redirects, password protection, maintenance mode and PHP settings (JSON, spec.SiteExtras).
ALTER TABLE sites ADD COLUMN extras TEXT NOT NULL DEFAULT '';
-- Git deploy settings (JSON: repo, branch, dir, command, webhook token hash).
ALTER TABLE sites ADD COLUMN git TEXT NOT NULL DEFAULT '';
