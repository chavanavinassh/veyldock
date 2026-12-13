# VeylDock

<p align="center">
  <img src="docs/screenshots/banner.png" alt="VeylDock — Self-Hosted Multi-User & Disposable Email Platform" width="100%">
</p>

<div align="center">

[![License](https://img.shields.io/badge/License-Apache%202.0-10b981?style=for-the-badge)](LICENSE)
[![Go](https://img.shields.io/badge/Go-1.25%2B-00ADD8?style=for-the-badge&logo=go&logoColor=white)](go.mod)
[![Databases](https://img.shields.io/badge/DB-SQLite%20%7C%20PostgreSQL%20%7C%20MySQL-475569?style=for-the-badge)](#database-backends)
[![Docker](https://img.shields.io/badge/Docker-Ready-2496ED?style=for-the-badge&logo=docker&logoColor=white)](docker-compose.yml)

</div>

<p align="center">
  <strong>Self-hosted email & alias platform</strong> built with Go, embedded React, and pure-Go database drivers.<br>
  Run open disposable inboxes or a private multi-user custom-domain inbox for personal and team use.
</p>

<p align="center">
  <a href="#quick-start">Quick Start</a> ·
  <a href="#features">Features</a> ·
  <a href="#database-backends">Databases</a> ·
  <a href="docs/configuration.md">Configuration</a> ·
  <a href="docs/api.md">API</a> ·
  <a href="docs/deployment.md">Deployment</a>
</p>

---

## Screenshots

> Update or replace images in [`docs/screenshots/`](docs/screenshots/README.md) with your latest captures anytime.

<p align="center">
  <img src="docs/screenshots/full-ui-dark.png" alt="VeylDock — Desktop Workspace (Dark)" width="100%">
</p>

<table>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/inbox-dark.png" alt="Inbox — Dark theme" width="100%"><br>
      <sub><b>Inbox — Dark</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/inbox-light.png" alt="Inbox — Light theme" width="100%"><br>
      <sub><b>Inbox — Light</b></sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/email-detail.png" alt="Email Reader & Previews" width="100%"><br>
      <sub><b>Email Detail</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/settings.png" alt="Settings & Integrations" width="100%"><br>
      <sub><b>Settings</b></sub>
    </td>
  </tr>
  <tr>
    <td align="center" width="50%">
      <img src="docs/screenshots/admin-dark.png" alt="Admin Dashboard — Dark" width="100%"><br>
      <sub><b>Admin Dashboard — Dark</b></sub>
    </td>
    <td align="center" width="50%">
      <img src="docs/screenshots/admin-light.png" alt="Admin Dashboard — Light" width="100%"><br>
      <sub><b>Admin Dashboard — Light</b></sub>
    </td>
  </tr>
  <tr>
    <td align="center" colspan="2">
      <img src="docs/screenshots/mobile-pwa.png" alt="Mobile Responsive & PWA" height="400"><br>
      <sub><b>Mobile & Tablet Responsive PWA</b></sub>
    </td>
  </tr>
</table>

---

## Features

| Category | Capabilities |
|----------|--------------|
| 🌐 **Self-Hosted Multi-User & Domains** | Public disposable mode or private login-required mode (`ACCESS_MODE=private`); **Invite Links**, **Open Signup**, & **Email Password Reset** (`SIGNUP_MODE`); TOTP 2FA (QR + recovery codes) & **FIDO2 Passkeys**; multi-domain hosting with built-in **DKIM signing**, **MX/A/SPF/DKIM/DMARC** DNS diagnostics, **Sub-Addressing (`+tag`)**, **Catch-All Owner Routing**, and **Shared Team Mailboxes** |
| 📬 **Aliases & Unified Inbox** | **All Inboxes** combined feed across aliases, friendly alias labels & notes, **Pause / Mute** switch to reject new mail without losing history, permanent aliases, and flexible lifetimes (`1h` / `6h` / `24h` / `7d` / `30d`) |
| 🗂 **Organization, Search & Threading** | Server-synced **Starred**, **Archive**, **Trash** (30-day auto-purge), custom **Tags**, multi-select **Bulk Actions**, cross-mailbox **Global Search**, and RFC `Message-ID` / `In-Reply-To` / `References` **Conversation Threading** |
| 📤 **Full Compose, Sent & Drafts** | Rich HTML / plain-text composer with **CC/BCC**, drag-and-drop file attachments, contact autocomplete, per-alias **Signatures**, auto-saved server-synced **Drafts**, **Sent** history linked into conversation threads, external SMTP relay OR **Direct MX (:25)** delivery, and persistent DB-backed **Retry & Bounce Queue** |
| 🔔 **Push & Mobile Alerts** | Instant WebSocket updates, Browser Desktop Notifications, installable PWA, plus **ntfy.sh**, **Telegram**, **Discord**, and custom **Webhook** alerts (with OTP-only filtering & queued retries) |
| 🛡 **Privacy, Spam & Storage** | Inbound IP rate-limiting, **DNSBL/RBL** & optional **Rspamd** scanning; native **SPF / DKIM / DMARC** verification badges; personal sender blocklists & auto-rules; One-Click `List-Unsubscribe`, tracking-param stripper (`utm_*`, `fbclid`, `gclid`), deceptive link warnings, remote image blocking; **S3 / MinIO / R2** attachment offloading & scheduled `.tar.gz` **Backups** |
| 📎 **Rich Viewing & Integrations** | Inline previews for PDF, images, `.txt`/`.json`, and `.ics` calendar invites; Print / Save as PDF; `.eml` & `.zip` export; `?quick=site.com` quick alias generator, bookmarklet, and downloadable Chrome MV3 extension package |
| 📧 **Full Mail Client Suite (IMAP / POP3 / SMTP :587/:465)** | Optional **IMAP (`:1143`)**, **POP3 (`:1110`)**, and **Authenticated SMTP Submission (`:587` STARTTLS / `:465` TLS)** with per-user SHA-256 **App Passwords** so Apple Mail, Thunderbird, and K-9 / FairEmail can both send & receive |
| 📱 **Responsive Modern UI** | Adaptive **Desktop** 3-pane workspace, **Tablet** 2-pane + slide-over drawer, **Mobile** single-pane + thumb action bar, command palette (`⌘K` / `⌘P`), and Dark / Light / System themes |
| 🗄 **Multi-Database & Caching** | Pure-Go **SQLite** (default), **PostgreSQL**, and **MySQL / MariaDB** support (`CGO_ENABLED=0`), optional **Redis / Upstash** mailbox cache, and Prometheus `/metrics` |

---

## Quick Start

### 1. Docker Compose (Recommended)

```bash
cp .env.example .env
# Edit VEYLDOCK_DOMAIN, ACCESS_MODE (public or private), and optional ADMIN_PASSWORD

# Default (SQLite persisted to Docker volume)
docker compose up -d

# With PostgreSQL 16
docker compose -f docker-compose.yml -f compose.postgres.yml up -d

# With MySQL 8.4 (or MariaDB)
docker compose -f docker-compose.yml -f compose.mysql.yml up -d

# With automatic Let's Encrypt HTTPS via Caddy + Port 25 SMTP
docker compose -f docker-compose.yml -f compose.caddy.yml up -d
```

You can combine overlays freely (for example: `-f docker-compose.yml -f compose.postgres.yml -f compose.caddy.yml`).

> **First-run Admin Setup:** When `ADMIN_PASSWORD` is left empty, VeylDock prints a one-time setup token to logs (`docker logs veyldock`) and enables first-run registration at `/admin/setup`. From **Admin**, you can create users, configure custom domains & DNS verification, manage global SMTP relay, and switch between **Public** and **Private** modes.

### 2. Single Docker Container

```bash
docker run -d --name veyldock \
  -p 8080:8080 -p 25:2525 \
  -v veyldock_data:/data \
  -e VEYLDOCK_DOMAIN=mail.yourdomain.com \
  -e ACCESS_MODE=private \
  -e DATABASE_PATH=/data/veyldock.db \
  veyldock:latest
```

### 3. Build from Source

Prerequisites: **Go 1.25+**, **Node.js 22+**, **pnpm**.

```bash
# Build React frontend (embedded into the Go binary via embed.go)
cd web
pnpm install --frozen-lockfile
pnpm run build
cd ..

# Sync Go module sums (SQLite, pgx/v5, go-sql-driver/mysql) & build binary
go mod tidy
go build -buildvcs=false -o bin/veyldock ./cmd/veyldock

# Run server
./bin/veyldock
```

Open [http://localhost:8080](http://localhost:8080) to access the web app, or `/admin` for the Admin Dashboard.

---

## Database Backends

VeylDock runs with **zero external setup** on SQLite by default, and supports **PostgreSQL** and **MySQL / MariaDB** via environment variables or `veyldock.yaml`:

| Backend | `DATABASE_DRIVER` | Example `DATABASE_URL` / `DATABASE_PATH` | Search Engine |
|---------|-------------------|------------------------------------------|---------------|
| **SQLite** *(default)* | `auto` or `sqlite` | `./data/veyldock.db` | SQLite FTS5 + triggers |
| **PostgreSQL** | `auto` or `postgres` | `postgres://veyldock:secret@postgres:5432/veyldock?sslmode=disable` | GIN `to_tsvector` + `ILIKE` |
| **MySQL / MariaDB** | `auto` or `mysql` | `mysql://veyldock:secret@mysql:3306/veyldock` | `FULLTEXT` + `LIKE` |

Embedded database credentials are automatically masked from server logs, `/api/v1/config`, and the Admin UI.

---

## Configuration

Configuration loads in priority order: **environment variables** → **`.env` file** → **`veyldock.yaml`** → built-in defaults. See [docs/configuration.md](docs/configuration.md) for the complete reference.

### Core Variables

| Variable | Default | Description |
|----------|---------|-------------|
| `PORT` | `8080` | HTTP / WebSocket server port |
| `SMTP_PORT` | `2525` | Incoming SMTP listener port (map `25:2525` in production) |
| `VEYLDOCK_DOMAIN` | `localhost` | Primary email domain (must match MX DNS record in production) |
| `VEYLDOCK_DOMAINS` | _(empty)_ | Additional comma-separated domains (also manageable live in Admin) |
| `ACCESS_MODE` | `public` | `public` (anyone can use temporary inboxes) or `private` (login required) |
| `DEFAULT_USER_QUOTA` | `10` | Default active mailbox limit per user created in Admin (`0` = unlimited) |
| `DATABASE_DRIVER` | `auto` | `auto`, `sqlite`, `postgres`, or `mysql` (`mariadb`) |
| `DATABASE_URL` | _(empty)_ | PostgreSQL or MySQL connection URI/DSN (overrides `DATABASE_PATH`) |
| `DATABASE_PATH` | `./data/veyldock.db` | SQLite file path when `DATABASE_URL` is unset |
| `MAILBOX_TTL` | `24h` | Default disposable inbox TTL (`1h`, `6h`, `24h`, `168h`) |
| `IMAP_ENABLED` / `IMAP_PORT` | `false` / `1143` | Enable built-in IMAP server for mail clients |
| `POP3_ENABLED` / `POP3_PORT` | `false` / `1110` | Enable built-in POP3 server for mail clients |
| `SUBMISSION_ENABLED` / `SUBMISSION_PORT` | `false` / `587` | Enable authenticated SMTP Submission (`STARTTLS`) for mail clients |
| `SUBMISSIONS_ENABLED` / `SUBMISSIONS_PORT` | `false` / `465` | Enable authenticated implicit-TLS SMTPS Submission (`:465`) |
| `SMTP_HELO_HOST` | `VEYLDOCK_DOMAIN` | EHLO hostname advertised during Direct MX outbound delivery |
| `SMTP_STARTTLS` | `false` | Advertise STARTTLS (`TLS_CERT_FILE` / `TLS_KEY_FILE` or auto-generated cert) |
| `ADMIN_PASSWORD` | _(empty)_ | Optional env override for admin login (disables first-run `/admin/setup` wizard) |
| `ADMIN_SETUP_TOKEN` | _(auto)_ | Optional fixed bootstrap token for `/admin/setup` |
| `SESSION_SECRET` | _(auto)_ | Optional HMAC-SHA256 signing secret (persisted in DB if unset) |
| `API_KEY` | _(empty)_ | Optional `X-API-Key` header protection on `/api/v1/*` |
| `REDIS_URL` | _(empty)_ | Optional Redis/Upstash cache URL (`redis://` or `rediss://`) |

### Optional `veyldock.yaml`

```yaml
domain: mail.example.com
domains:
  - mail.example.com
access_mode: private
http_port: 8080
smtp_port: 2525
database_driver: postgres
database_url: postgres://veyldock:secret@localhost:5432/veyldock?sslmode=disable
mailbox_ttl: 24h
imap_enabled: true
pop3_enabled: false
log_level: info
```

---

## Admin Panel

Available at `/admin` (or `/admin/setup` on first launch when `ADMIN_PASSWORD` is unset):

- **Overview** — Mailbox/email/user/domain counters, active DB engine badge, quick actions (`Purge Expired`, `Compact DB / Vacuum`)
- **Mailboxes** — Search/filter aliases, owner & status badges, inspect stored emails inline, purge individual or expired mailboxes
- **Users & Invites** — Create/edit/disable accounts, assign roles (`user` / `admin`), set custom mailbox quotas & domain restrictions, and generate expiring **Invitation Links** (`vd_inv_...`)
- **Domains** — Add/enable/set default custom domains, assign **Catch-All Owner Users**, generate & rotate **DKIM** keys, and run live **MX / A / SPF / DKIM / DMARC** DNS diagnostics
- **Logs** — Live ring-buffer log stream with severity filters (`DEBUG` / `INFO` / `WARN` / `ERROR`) and security audit events
- **Settings** — Toggle `public` vs `private` access mode and `disabled` / `invite` / `open` **Signup Policy**, configure **External SMTP Relay** or **Direct MX (:25)** delivery, manage **Spam Filtering & Rate Limits** (RBL / Rspamd), test **S3 Object Storage**, run & download **Scheduled Backups**, inspect & retry **Outbound Retry Queue**, and rotate admin password

---

## CLI Client

```bash
# Start server
./veyldock serve

# Create a mailbox & custom alias
./veyldock new
./veyldock new --local-part shopping

# List, read, watch, or test SMTP delivery
./veyldock list shopping@localhost
./veyldock read shopping@localhost <email-id>
./veyldock watch shopping@localhost
./veyldock send shopping@localhost --subject "Hello" --starttls
```

Set `VEYLDOCK_SERVER=https://mail.yourdomain.com` to target a remote VeylDock server.

---

## Documentation & Security

- **[docs/configuration.md](docs/configuration.md)** — Full environment variable, attachment limit, TLS, Redis, and multi-DB setup guide
- **[docs/deployment.md](docs/deployment.md)** — Production deployment (Docker, Podman, systemd, firewall/port `25` forwarding, Nginx/Caddy reverse proxy)
- **[docs/api.md](docs/api.md)** — REST & WebSocket API reference
- **[docs/smtp.md](docs/smtp.md)** — SMTP server, MX records, and TLS notes
- **[CONTRIBUTING.md](CONTRIBUTING.md)** & **[SECURITY.md](SECURITY.md)** — Development setup and security disclosures

### Security Highlights

- **Auth & Sessions**: bcrypt passwords, HMAC-SHA256 `HttpOnly` cookies, brute-force IP lockout, encrypted secrets at rest (AES-256-GCM for outbound SMTP passwords and alert webhook tokens)
- **Email Isolation**: Server-side HTML sanitization helpers, sandboxed `<iframe sandbox="allow-popups allow-popups-to-escape-sandbox">` rendering, default remote image blocking, tracking-parameter removal, and phishing link warnings
- **Metrics**: Prometheus counters and histograms exposed at `/metrics` (protected by admin Bearer token / session once setup completes)

---

## Architecture

```
┌────────────────────────────────────────────────────────────────┐
│                        Single Go Binary                        │
│                                                                │
│  ┌──────────────┐  ┌──────────────────┐  ┌──────────────────┐  │
│  │  SMTP Server │  │ IMAP / POP3 Bridge│  │    HTTP / WS     │  │
│  │    :2525     │  │   :1143 / :1110  │  │      :8080       │  │
│  └──────┬───────┘  └────────┬─────────┘  └────────┬─────────┘  │
│         │                   │                     │            │
│         └───────────────────▼─────────────────────┘            │
│                      Service & Outbound Layer                  │
│             (Rules · Blocklist · Relay · Webhooks)             │
│                             │                                  │
│         ┌───────────────────▼─────────────────────┐            │
│         │     Multi-Dialect Storage (Zero CGO)    │            │
│         │   SQLite  ·  PostgreSQL  ·  MySQL       │            │
│         └─────────────────────────────────────────┘            │
│                                                                │
│  Embedded React PWA (web/dist) · Tailwind · Framer Motion      │
└────────────────────────────────────────────────────────────────┘
```

---

## License

Apache 2.0 — see [LICENSE](LICENSE).
