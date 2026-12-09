<p align="center"><img src="docs/logo.png" width="96" alt="KitePanel logo"></p>
<h1 align="center">KitePanel</h1>
<p align="center">Open-source, self-hosted control panel for running websites on your own Ubuntu/Debian server.</p>

---

KitePanel is a lightweight alternative to aaPanel for **one server**: you install it on the machine
that hosts your websites. The panel (Go + React, a single binary) runs unprivileged; a small local
`kite-agent` does the privileged work and installs software from its **official upstream sources**.

## Features

- **Dashboard**: realtime CPU, memory, disk, load, network and disk I/O of this server (WebSocket, every 2 s) plus 30-day history, with a getting-started checklist.
- **Websites** (Nginx): PHP (generic, WordPress, Laravel presets), static HTML or reverse proxy to a local app (WebSockets supported). Each site gets its own Linux user, PHP-FPM pool with `open_basedir`, `/www/wwwroot/<domain>` folder and logs. Configs are validated (`nginx -t`, `php-fpm -t`) and rolled back on error. Group sites into **categories**.
- **Per-website nginx**: editable document root, neutral error pages for nginx's own errors (default, custom HTML per status, or off), and an nginx config editor for admins (tested with `nginx -t`, rolled back on error).
- **SSL**: free Let's Encrypt certificates via certbot (webroot), automatic renewal, force HTTPS + HSTS.
- **Databases**: MariaDB/MySQL and PostgreSQL databases with a dedicated local user; passwords are shown once and never stored by the panel.
- **Cron**: per-website jobs run as the site's user, system jobs as root; run-now and per-job log files.
- **Apps**: Node.js, Python and Go websites run as systemd services (own Linux user, hardened unit) behind Nginx, with encrypted environment variables, build command and app logs.
- **Files**: file manager and editor with chunked upload/download, permissions, zip/tar.gz. Admins see the whole server; developers only their websites, acting as the website user.
- **Logs**: panel activity, website access/error/app/WAF logs, SSH logins, system audit logs (journal, syslog, auth, kernel, packages, firewall) and software logs, with filters and CSV export. A read-only **Logs API** (`/api/v1/logs/...`) with scoped, IP-restricted, expiring API keys feeds SIEMs and monitoring.
- **Docker**: containers, Compose projects (editor + up/down/pull), images, volumes and networks.
- **WAF** (native Nginx, no modules): SQL injection, XSS, path traversal, scanner and bad-bot rules, custom rules, per-IP rate limiting, block/allow lists, country blocking, auto-ban, log-only mode, traffic overview and attack map.
- **Security**: security score, UFW firewall rules, SSH hardening checked with `sshd -t`, Fail2ban jail, bans, listening ports. The SSH and panel ports always stay reachable.
- **Config files**: edit nginx.conf, php.ini, my.cnf, postgresql.conf, redis.conf and more from the App Store, with backup, validation and automatic rollback; start / stop / restart / reload every service.
- **Website monitoring**: requests, visitors, bandwidth, errors, top pages and referrers per website.
- **phpMyAdmin / pgAdmin** one click from Databases, on a separate HTTPS port under a secret path.
- **FTP / SFTP accounts** per website (SFTP through OpenSSH, FTP/FTPS through Pure-FTPd), chrooted to the website folder.
- **Backups** of websites, databases, the panel or the **whole server** (websites, databases with their users, panel data and server configs in one archive): on demand or daily/weekly with retention, download and restore all or part of it.
- **Repair**: one click finds crashed services and broken configs, fixes what is safe and reports the rest.
- **Clean up**: measures and frees disk space (package cache, unused packages, old journal and rotated logs, temp files, crash dumps, Docker leftovers, old backups, oversized website logs); only what you tick is deleted.
- **Requests per website**: a 24-hour requests sparkline on every website row.
- **Wildcard SSL** through DNS verification (Cloudflare, DigitalOcean).
- **Terminal**: browser shell, also opened in a website's folder as the website user (xterm.js) for owners/admins, audited, closed after 30 minutes idle.
- **App Store**: nothing is preinstalled; everything (Nginx, Apache, OpenLiteSpeed, Caddy, PHP 8.0–8.6 side by side, MariaDB, MySQL, PostgreSQL, Redis, Memcached, Node.js, Python, Composer, phpMyAdmin, Docker, Supervisor, Fail2ban, UFW, Certbot) is installed from here and can be **configured** (upload limits, memory, timeouts, …), started/stopped and updated.
- **Official sources only**: nginx.org, sury.org / Ondřej PPA, dlm.mariadb.com, repo.mysql.com, apt.postgresql.org, packages.redis.io, nodejs.org, download.docker.com, … Repository keys are pinned per repo (`signed-by`) and direct downloads are SHA-256 verified.
- **Auto updates**: upstream versions and end-of-life status via endoflife.date; optional daily patch updates.
- **Panel self-update** from signed GitHub releases (ed25519), with one-click rollback.
- **Multi-user**: owner, admin, developer and viewer roles; developers manage only the websites assigned to them (settings, SSL, databases, cron), viewers are read-only. 2FA (TOTP), audit log.
- **Languages**: English (default) and Bahasa Indonesia.
- **Theming**: dark/light/system mode per user; configurable theme colour that the whole UI (logo included) follows.
- **Security**: unique access URL (random port + secret entrance path) and random owner account on install, login captcha after failed attempts, IP allow-list, CSRF protection, strict CSP, login throttling, privilege separation (the panel never runs as root).

## Architecture

```
 Browser ──HTTPS/WSS──► kitepanel (panel, user "kitepanel", SQLite)
                              │  WSS on localhost, pinned certificate, secret
                              ▼
                        kite-agent (root) ──► nginx, php-fpm, databases, cron, certbot
```

- App installs: the panel only sends *app id + version + options*; install recipes are compiled into the agent (`internal/catalog/catalog.json`).
- Website, database, cron and config changes are sent as typed payloads that the agent validates again (`internal/spec`) before rendering files from its own templates.
- Exceptions by design: the **Terminal** and **system cron jobs** run commands chosen by an owner/admin as root. Both require the `terminal` / admin permission and are audited.

## Requirements

Ubuntu 22.04 / 24.04 / 26.04 or Debian 12 / 13, amd64 or arm64, systemd.

## Install

```bash
curl -fsSL https://raw.githubusercontent.com/Kovra-Labs/kitepanel/main/scripts/install.sh | sudo bash
```

The installer only sets up the panel and its agent; it does not install a web server or database.
It prints the URL and the initial `admin` password. Then open **App Store** (or follow the checklist on the
Dashboard) to install Nginx, PHP, a database and Certbot, and configure them from **Manage → Configure**.

Files: panel binary `/opt/kitepanel/panel/kitepanel` (owned by `kitepanel`), root-run binaries in `/opt/kitepanel/bin`
(owned by root), data in `/var/lib/kitepanel`. Reset a password:

```bash
sudo -u kitepanel /opt/kitepanel/panel/kitepanel reset-password admin -data /var/lib/kitepanel
```

## Development

Requires Go ≥ 1.26 and Node.js ≥ 22.

```bash
make dev-panel     # controller on https://127.0.0.1:7800 (data in ./.dev-data)
make dev-web       # Vite dev server on http://localhost:5173 (proxies /api)
# enroll the local agent once, in dry-run mode (logs commands instead of running them):
go run ./cmd/kitepanel add-server dev -data ./.dev-data
go run ./cmd/kite-agent enroll --url https://127.0.0.1:7800 --token <token> --fingerprint <fp> --config ./.dev-data/agent.json
make dev-agent
make test          # go vet + go test + TypeScript check
make build         # bin/kitepanel + bin/kite-agent-linux-amd64 (frontend embedded)
```

### Local test server (everything real)

The dry-run agent above only logs commands. To test for real (nginx, PHP, MySQL, website users,
files, cron, terminal) without touching your machine, run the current code in an Ubuntu 24.04
container with systemd, installed by `scripts/install.sh` exactly as on a VPS. Needs Docker.

```bash
make dev-server          # build, start the container, install; prints the panel URL and login
make dev-server-update   # rebuild and reinstall after code changes (data is kept)
scripts/dev-server.sh info | shell | logs | stop | start
make dev-server-down     # delete the server and its data
```

Ports on 127.0.0.1: panel 34000, websites 8080 (HTTP) and 8443 (HTTPS), database tools 8888.
Open a website by adding `127.0.0.1 test.local` to `/etc/hosts` and browsing `http://test.local:8080`.
Let's Encrypt cannot reach a local machine, so SSL certificates cannot be issued. The container
runs `--privileged` (systemd, Docker inside): use it for local testing only.

## Versioning

Versions are `MAJOR.MINOR.PATCH`: **MAJOR** for big updates that may need manual steps, **MINOR** for new features, **PATCH** for fixes only.
The number lives in [`VERSION`](VERSION) and every change is listed in [`CHANGELOG.md`](CHANGELOG.md) (also shown in the panel under the version button → *What's new*).
To release, bump `VERSION`, add a dated section at the top of the changelog (a test checks that both match), then build.

## Releasing

```bash
openssl genpkey -algorithm ed25519 -out release-key.pem          # once; keep it secret
PUB=$(openssl pkey -in release-key.pem -pubout -outform DER | tail -c 32 | base64)
make release PUBKEY=$PUB                                       # version from the VERSION file
scripts/sign-release.sh release-key.pem dist/kitepanel_linux_*.tar.gz
# upload dist/*.tar.gz, *.sig and *.sha256 to a GitHub release tagged v$(cat VERSION)
```

## Project layout

| Path | Purpose |
|---|---|
| `cmd/kitepanel` | panel binary (serve, reset-password, add-server for the local agent) |
| `cmd/kite-agent` | agent binary (enroll, run) |
| `internal/api` | HTTP API, WebSockets, middleware |
| `internal/hub` | agent connections, job dispatch, realtime fan-out |
| `internal/catalog` | App Store catalog, recipes, upstream version checks |
| `internal/agent` | metrics, recipes, websites, apps, databases, cron, terminal, files, logs, Docker, security, WAF |
| `internal/spec` | payloads + validation shared by panel and agent |
| `internal/store` | SQLite storage and migrations |
| `web/` | React + Vite + Tailwind frontend |

See [docs/ROADMAP.md](docs/ROADMAP.md) for what is planned next and [SECURITY.md](SECURITY.md) to report vulnerabilities.

## License

[MIT](LICENSE)

Third-party data: IP-to-country data by [DB-IP](https://db-ip.com) (CC BY 4.0), downloaded on demand by the agent.
World map from [Natural Earth](https://www.naturalearthdata.com) (public domain) via [world-atlas](https://github.com/topojson/world-atlas) (ISC), pre-projected into `web/src/assets/world.json`.

### Ports to open in your cloud firewall

| Port | Used for |
|------|----------|
| panel port (random, printed by the installer) | KitePanel |
| 80, 443 | websites |
| SSH port (22 by default) | SSH and SFTP accounts |
| 888 (if published) | phpMyAdmin / pgAdmin |
| 21, 39000-39999 (if Pure-FTPd is installed) | FTP / FTPS |
