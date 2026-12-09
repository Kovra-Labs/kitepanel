-- Error pages for nginx's own errors, the served folder, and an admin's own nginx config.
ALTER TABLE sites ADD COLUMN error_pages TEXT NOT NULL DEFAULT 'panel';
ALTER TABLE sites ADD COLUMN error_html TEXT NOT NULL DEFAULT '';
ALTER TABLE sites ADD COLUMN doc_root TEXT NOT NULL DEFAULT 'public';
ALTER TABLE sites ADD COLUMN nginx_conf TEXT NOT NULL DEFAULT '';
