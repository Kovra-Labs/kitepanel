# Security policy

Please report vulnerabilities privately through GitHub Security Advisories
("Report a vulnerability" on the repository's Security tab). Do not open public issues for security bugs.

## Design notes

- The controller runs as an unprivileged `kitepanel` user under a hardened systemd unit.
- Privileged work happens in the local `kite-agent`. App installs only run recipes embedded in its binary (the panel selects app, version and options from an allow-list). Website, database, cron and config payloads are re-validated by the agent (`internal/spec`) and rendered from its own templates; configs are tested and rolled back on failure.
- By design, the browser **Terminal** and **system cron jobs** execute owner/admin-chosen commands as root. They need the `terminal` / admin permission, are written to the audit log, and terminal sessions close after 30 minutes idle (max 5).
- Each website runs as its own Linux user with its own PHP-FPM pool (`open_basedir`); website cron jobs run as that user. Developers can only reach websites assigned to them.
- Binaries executed as root live in `/opt/kitepanel/bin`, owned by root and not writable by the panel user.
- Database passwords are passed to the database over stdin, redacted from job logs and never stored by the panel.
- Agent ↔ controller traffic is TLS with certificate pinning (self-signed) or CA validation, authenticated by a secret stored hashed.
- Enrollment tokens are single-use and expire after one hour.
- Passwords use argon2id; TOTP seeds are encrypted at rest (AES-GCM); session and agent tokens are stored as SHA-256 hashes.
- Panel updates are verified with an ed25519 signature compiled into release builds.
- **Files** run inside `os.Root` scoped to `/` (admins) or `/www/wwwroot/<domain>` (developers): `..` and symlinks cannot leave the scope, hard-linked files are refused in website scopes, new files are owned by the website user, setuid/setgid and `chown` are admin-only, and archive extraction skips links and entries that escape the folder.
- **API keys** (`kpk_…`) are read-only, shown once and stored as SHA-256 hashes; effective access is the key's scopes intersected with the owner's current rights. Keys can be limited by IP and expiry and are rate limited; session cookies are ignored on `/api/v1`.
- **Security** changes keep the live SSH port and the panel port allowed before UFW is enabled, refuse to delete the rule that keeps them open, refuse to disable SSH passwords when no key is installed, and restore the previous SSH drop-in if `sshd -t` fails.
- **WAF** configuration is rendered by the agent from validated values only (custom rule patterns use a safe character set and are escaped); a failed `nginx -t` restores the previous files. Request bodies are not inspected.
- **Docker** container details never include environment variable values; image and project names are validated before reaching the `docker` CLI.
- **Access**: a new install picks a random port, a random security entrance path and a random owner username/password; they are printed once and stored in `initial-credentials` (0600). Failed sign-ins are rate limited per IP and per username; after 3 failures a single-use 5-digit image code is required (drawn as paths, not text).
- **Config files** can only be edited when listed in the agent's built-in catalog for an installed app version; the agent keeps the file's owner and mode, backs it up (0600, outside include directories), validates it and restores it on failure. Editing needs the admin `apps.manage` permission.
- **Database tools** (phpMyAdmin, pgAdmin) are never served on the panel's origin: Nginx publishes them on a separate HTTPS port under a random path, phpMyAdmin runs in its own PHP-FPM pool as an unprivileged user with `open_basedir`, root login and empty passwords disabled, and pgAdmin runs as its own user under a hardened systemd unit. The first pgAdmin password is passed through the environment, never on a command line or stored by the panel.
- **FTP / SFTP accounts** are second logins with the website user's UID/GID. SFTP users have no shell and are confined by `ChrootDirectory /www/wwwroot` + `ForceCommand internal-sftp` (other websites' folders are 0750 and owned by other users); forwarding, TTY and tunnels are off, and a final `Match all` keeps these rules from applying to anyone else. The agent only changes or deletes Linux users it created. Pure-FTPd accepts only its own virtual users (no PAM/system logins), chroots everyone and offers TLS.
- **Backups** are root-only files (0600 in 0700 folders) in `/www/backup`. Website archives are extracted and swapped in as the website user, never as root. Panel backups contain the encryption key: downloading one needs the `backups.manage` permission and is audited.
- **DNS API tokens** for wildcard certificates are encrypted on the panel, never returned by the API, and written by the agent only to a root-only certbot credentials file; they are never passed on a command line or written to job logs. Use tokens limited to DNS editing of the zone.
- **Terminal in a folder**: opening a terminal needs the `terminal` permission (admins). Choosing the website user runs the shell with that user's UID/GID and no extra groups.
- **Repair** needs the admin `system.repair` permission. The agent only restarts services it manages after their config test passes, only rewrites configs of websites the panel knows (an unknown broken `kp-` config is moved aside, never deleted) and leaves other failed units alone. The panel program is only replaced by a release whose ed25519 signature verifies.
- **Full backups** contain database password hashes, SSL private keys and the panel encryption key; they are root-only (0600) like other backups. A full restore checks every config path against the agent's allow-list before extracting (no `..`, links only inside the Let's Encrypt folder) and needs the confirmation word in the UI. Database password hashes are validated before use and never passed on a command line.
- **Identifiers** are random UUIDv7 values, so record ids cannot be guessed or enumerated; every request is still checked against the user's permissions.
- The panel creates files with umask 077.
