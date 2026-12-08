# Roadmap

## Done — v0.1 (foundation)
- Panel + root agent architecture with pinned TLS
- Realtime monitoring and history
- App Store with official-source recipes, upstream version/EOL checks, daily patch auto-update
- Multi-user with roles, 2FA, audit log
- Settings: name, theme colour, security entrance, IP allow-list, sessions, retention
- Signed panel self-update with rollback; installer for Ubuntu/Debian

## Done — v0.2 (self-hosted websites)
- Single-server focus: the dashboard monitors this server; remote servers removed
- Installer installs nothing else; every service comes from the App Store and is configurable there (Nginx, PHP, MariaDB/MySQL, PostgreSQL, Redis) with start/stop/restart
- Websites on Nginx: static, PHP (per-site PHP version, FPM pool, Linux user, `open_basedir`), reverse proxy with WebSockets; aliases; WordPress/Laravel presets; categories
- Let's Encrypt (certbot webroot) with auto-renewal, force HTTPS + HSTS
- Databases & users (MariaDB/MySQL, PostgreSQL), password reset
- Cron jobs (per site or system), run now, log files
- Web terminal (root, admin only, audited)
- Per-website access for developers and viewers

## Done — v0.3 (operations)
- Node.js, Python and Go websites as systemd services
- Files: file manager and editor
- Logs (panel, websites, SSH, system audit, software) and read-only Logs API with scoped keys
- Docker: containers, Compose projects, images, volumes, networks
- Security: UFW, SSH hardening, Fail2ban, security score
- WAF: native Nginx rules, rate limiting, block/allow lists, country blocking, auto-ban, attack map
- `VERSION` file, CHANGELOG and "What's new" in the panel

## Done — v0.4
- Config file editor with backup/validation/rollback; reload for every service
- Website traffic monitoring
- phpMyAdmin / pgAdmin web access
- Unique access URL, random owner, login captcha
- Websites in `/www/wwwroot`, App Store logos, dashboard software & websites cards

## Done — v0.5
- SFTP/FTP accounts per website
- Scheduled backups and restore (websites, databases, panel)
- Wildcard certificates through DNS (Cloudflare, DigitalOcean)
- Terminal opened in a website/folder

## Done — v0.6
- Repair: crashed services, broken website configs, panel data and program
- Full server backup and restore (websites, databases with users, panel, configs)
- 24-hour requests chart per website
- UUID identifiers for every panel record
- English / Bahasa Indonesia UI

## Next — v0.7
- Off-site backup targets (S3-compatible, SFTP)
- More DNS providers
- Apache / OpenLiteSpeed / Caddy as website backends
- Redirects, custom Nginx snippets
- Sync SSL expiry after certbot renewals
- phpMyAdmin SSO
- WAF: request body inspection (optional ModSecurity/Coraza)

## Later
- One-click apps (WordPress, Laravel, Ghost)
- Notifications (Telegram, email, webhook) and metric alerts
- Agent self-update from the panel
