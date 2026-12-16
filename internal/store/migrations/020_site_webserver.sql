-- The web server behind nginx a website runs (nginx = none), its local port and the user's own config ("" = generated).
ALTER TABLE sites ADD COLUMN web_server TEXT NOT NULL DEFAULT 'nginx';
ALTER TABLE sites ADD COLUMN web_port INTEGER NOT NULL DEFAULT 0;
ALTER TABLE sites ADD COLUMN web_conf TEXT NOT NULL DEFAULT '';
