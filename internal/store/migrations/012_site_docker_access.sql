-- Lets a website's Linux user use Docker (docker group) from its terminal: root-equivalent, off by default.
ALTER TABLE sites ADD COLUMN docker_access INTEGER NOT NULL DEFAULT 0;
