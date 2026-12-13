# Configuration

All VeylDock configuration is done via environment variables. No config file is required — copy `.env.example` to `.env` and edit it, or pass variables directly to the process.

---

## Core

| Variable | Type | Default | Description |
|----------|------|---------|-------------|
| `PORT` | `int` | `8080` | HTTP and WebSocket server port |
| `SMTP_PORT` | `int` | `2525` | SMTP server port |
| `VEYLDOCK_DOMAIN` | `string` | `localhost` | Primary mail domain (e.g. `mail.example.com`). Must match your MX record in production. |
| `VEYLDOCK_DOMAINS` | `string` | _(empty)_ | Optional comma-separated list of additional domains (can also be added live in Admin → Domains). |
| `ACCESS_MODE` | `string` | `public` | Initial inbox access mode (`public` = open disposable inboxes; `private` = login required for admin-created users). Toggleable live in Admin → Settings. |
| `DEFAULT_USER_QUOTA` | `int` | `10` | Default max active mailboxes per user created in Admin (`0` = unlimited). |
| `DATABASE_DRIVER` | `string` | `auto` | Database backend: `auto`, `sqlite`, `postgres`, or `mysql` (also accepts `mariadb`). |
| `DATABASE_URL` | `string` | _(empty)_ | Connection URI/DSN for PostgreSQL (`postgres://...`) or MySQL (`mysql://...`). Overrides `DATABASE_PATH`. |
| `DATABASE_PATH` | `string` | `./data/veyldock.db` | Path to the SQLite database file (when `DATABASE_URL` is empty). Directory is created on first run. |
| `MAILBOX_TTL` | `duration` | `24h` | Default mailbox lifetime. Valid values: `1h`, `6h`, `24h`, `168h` (plus `720h` for logged-in users) |
| `MAX_EMAILS_PER_MAILBOX` | `int` | `200` | Maximum emails stored per mailbox (`0` = unlimited). |
| `RESERVED_NAMES` | `string` | _(built-in)_ | Comma-separated local-parts reserved for admins (`admin`, `postmaster`, `abuse`, `root`, …). |
| `LOG_LEVEL` | `string` | `info` | Log verbosity: `debug`, `info`, `warn`, `error` |
| `APP_VERSION` | `string` | `dev` | Version string shown in the UI and `/api/v1/health`. Set automatically by GoReleaser. |

---

## External Databases (PostgreSQL & MySQL / MariaDB)

VeylDock runs out of the box with embedded SQLite, and also natively supports PostgreSQL and MySQL/MariaDB with zero CGO dependencies:

```bash
# PostgreSQL
DATABASE_DRIVER=postgres
DATABASE_URL=postgres://veyldock:secret@postgres:5432/veyldock?sslmode=disable

# MySQL / MariaDB (both URI format and Go DSN format work)
DATABASE_DRIVER=mysql
DATABASE_URL=mysql://veyldock:secret@mysql:3306/veyldock
```

Or run directly with the included Docker Compose overlays:

```bash
docker compose -f docker-compose.yml -f compose.postgres.yml up -d
# or
docker compose -f docker-compose.yml -f compose.mysql.yml up -d
```

---

## SMTP / TLS & Mail Client Bridges

| Variable | Type | Default | Description |
|----------|------|---------|-------------|
| `SMTP_MAX_SIZE_MB` | `int` | `25` | Maximum accepted SMTP message size in MiB. Messages over this limit are rejected at the protocol level before the DATA stream. |
| `SMTP_HELO_HOST` | `string` | `VEYLDOCK_DOMAIN` | EHLO/HELO hostname advertised on Direct MX outbound connections and Submission greetings. |
| `SMTP_STARTTLS` | `bool` | `false` | Enable STARTTLS on the inbound SMTP server. Set to `true` to advertise STARTTLS. |
| `IMAP_ENABLED` / `IMAP_PORT` | `bool` / `int` | `false` / `1143` | Enable IMAP4rev1 bridge for Thunderbird, Apple Mail, and K-9. |
| `POP3_ENABLED` / `POP3_PORT` | `bool` / `int` | `false` / `1110` | Enable POP3 bridge for external mail clients. |
| `SUBMISSION_ENABLED` / `SUBMISSION_PORT` | `bool` / `int` | `false` / `587` | Enable authenticated ESMTP Submission (`STARTTLS` + `AUTH PLAIN`/`LOGIN` backed by per-user App Passwords). |
| `SUBMISSIONS_ENABLED` / `SUBMISSIONS_PORT` | `bool` / `int` | `false` / `465` | Enable authenticated implicit-TLS SMTPS Submission on port `465`. |
| `MAILBRIDGE_TLS` | `bool` | _(inherits `SMTP_STARTTLS`)_ | Enable STARTTLS on IMAP/POP3/Submission ports; auto-generates an ephemeral cert if `TLS_CERT_FILE` is empty. |
| `TLS_CERT_FILE` | `string` | _(auto)_ | Path to TLS certificate PEM file. When empty, an ephemeral ECDSA-P256 cert is generated in memory at startup. |
| `TLS_KEY_FILE` | `string` | _(auto)_ | Path to TLS private key PEM file. Paired with `TLS_CERT_FILE`. |

---

## Attachment Limits

VeylDock enforces two independent layers of size control:

| Variable | Type | Default | Description |
|----------|------|---------|-------------|
| `MAX_ATTACHMENT_SIZE_MB` | `int` | `25` | Per-attachment cap in MiB. Attachments exceeding this are silently skipped; the email body is still saved. |
| `MAX_TOTAL_ATTACHMENT_MB` | `int` | `50` | Total attachment budget per email in MiB. Once exhausted, remaining attachments are skipped. |
| `MAX_BODY_KB` | `int` | `512` | Body text/HTML cap in KiB. Oversized bodies are truncated with a notice appended. |

### Example — restricting attachment sizes

```bash
MAX_ATTACHMENT_SIZE_MB=10 MAX_TOTAL_ATTACHMENT_MB=20 MAX_BODY_KB=256 ./veyldock
```

---

## Security

| Variable | Type | Default | Description |
|----------|------|---------|-------------|
| `ADMIN_PASSWORD` | `string` | _(empty)_ | **Optional.** Overrides the DB-managed admin password for Docker/CI deployments. When unset, VeylDock prints a one-time setup token to logs and lets you complete setup at `/admin/setup`. |
| `ADMIN_SETUP_TOKEN` | `string` | _(auto)_ | Optional fixed bootstrap token for `/admin/setup` (if unset, a random token is printed on startup). |
| `SESSION_SECRET` | `string` | _(auto)_ | Optional HMAC-SHA256 signing secret for session cookies (auto-generated and stored in SQLite if unset). |
| `TRUSTED_PROXIES` | `string` | _(empty)_ | Comma-separated proxy IPs/CIDRs (e.g. `127.0.0.1/32,172.16.0.0/12`). Only trusted proxies may supply `X-Forwarded-For` / `X-Real-IP` / `X-Forwarded-Proto`. |
| `ALLOWED_ORIGINS` | `string` | _(empty)_ | Optional comma-separated origins allowed for CORS & cross-origin WebSockets (same-origin WS is always allowed). |
| `API_KEY` | `string` | _(empty)_ | Protects all `/api/v1/*` endpoints with `X-API-Key` header auth (logged-in browser sessions are also allowed). Generate with `openssl rand -hex 32`. |

---

## Cache (Optional)

| Variable | Type | Default | Description |
|----------|------|---------|-------------|
| `REDIS_URL` | `string` | _(empty)_ | Redis or Upstash URL for optional mailbox caching. Supports `redis://` and `rediss://` (TLS). When empty, SQLite is used exclusively. |

---

## Self-Registration, Invites & 2FA

| Variable | Type | Default | Description |
|----------|------|---------|-------------|
| `SIGNUP_MODE` | `string` | `disabled` | Initial registration policy (`disabled`, `invite`, or `open`; can also be changed live in **Admin → Settings**). |
| `PUBLIC_BASE_URL` | `string` | _(empty)_ | Canonical base URL (e.g. `https://mail.example.com`) used when generating Admin Invite links and Password Reset emails. When unset, inferred from request headers. |

---

## Inbound Spam Filtering & Rate Limiting

These settings can also be adjusted live in **Admin → Settings → Inbound Spam Protection** without restarting the container:

| Variable | Type | Default | Description |
|----------|------|---------|-------------|
| `SMTP_RATE_LIMIT_PER_MIN` | `int` | `60` | Maximum inbound SMTP messages allowed per remote IP per minute (`0` = disabled; loopback stays exempt). |
| `SPAM_RBL_MODE` | `string` | `off` | DNSBL / RBL action (`off`, `tag` to mark `X-Spam-Flag: YES` + tag `spam`, or `reject` to return SMTP `554`). |
| `SPAM_RBL_SERVERS` | `string` | _(empty)_ | Comma-separated DNSBL hostnames (e.g. `zen.spamhaus.org,bl.spamcop.net`). |
| `RSPAMD_URL` | `string` | _(empty)_ | Optional Rspamd HTTP controller URL (e.g. `http://rspamd:11333`). Sends inbound MIME bytes to `/checkv2`. |
| `RSPAMD_PASSWORD` | `string` | _(empty)_ | Optional Rspamd controller password. |
| `RSPAMD_REJECT_SCORE` | `float` | `15.0` | Reject inbound SMTP mail with `554` when Rspamd score reaches this threshold. |

---

## S3 Object Storage & Automated Backups

| Variable | Type | Default | Description |
|----------|------|---------|-------------|
| `S3_ENABLED` | `bool` | `false` | Offload new email attachments from SQLite/Postgres/MySQL to an S3-compatible bucket (AWS S3, MinIO, Cloudflare R2) using pure-Go AWS SigV4. |
| `S3_ENDPOINT` | `string` | _(empty)_ | S3 endpoint URL (e.g. `https://s3.amazonaws.com` or `http://minio:9000`). |
| `S3_REGION` | `string` | `us-east-1` | S3 signing region (`auto` for Cloudflare R2). |
| `S3_BUCKET` | `string` | _(empty)_ | Target bucket name. |
| `S3_ACCESS_KEY` / `S3_SECRET_KEY` | `string` | _(empty)_ | IAM access key ID and secret key. |
| `S3_PREFIX` | `string` | `attachments` | Key prefix for stored attachments. |
| `S3_PATH_STYLE` | `bool` | `true` | Use path-style URLs (`endpoint/bucket/key`, recommended for MinIO) or virtual-host style (`false`). |
| `BACKUP_DIR` | `string` | `./data/backups` | Local directory for `.tar.gz` database backup archives. |
| `BACKUP_SCHEDULE` | `string` | `off` | Automatic backup cadence (`off`, `hourly`, `daily`, or `weekly`; persisted & adjustable in Admin → Settings). |
| `BACKUP_KEEP_LAST` | `int` | `7` | Number of recent local backup archives to keep before pruning oldest. |
| `BACKUP_UPLOAD_S3` | `bool` | `false` | When `true` and S3 is enabled, also uploads backup archives under `backups/<filename>.tar.gz`. |

### Example — Upstash Redis

```bash
REDIS_URL=rediss://:<token>@<host>:<port> ./veyldock
```

---

## Quick Reference

```bash
# Minimal production config
PORT=8080
SMTP_PORT=2525
VEYLDOCK_DOMAIN=mail.example.com
DATABASE_PATH=/data/veyldock.db
MAILBOX_TTL=24h
ADMIN_PASSWORD=$(openssl rand -hex 32)

# With STARTTLS (production cert)
SMTP_STARTTLS=true
TLS_CERT_FILE=/etc/letsencrypt/live/mail.example.com/fullchain.pem
TLS_KEY_FILE=/etc/letsencrypt/live/mail.example.com/privkey.pem

# With API key protection
API_KEY=$(openssl rand -hex 32)
```

---

## Loading `.env` Files

VeylDock uses [`godotenv`](https://github.com/joho/godotenv) to automatically load a `.env` file from the current working directory at startup. Variables set in the environment always take precedence over `.env` file values.

```bash
cp .env.example .env
$EDITOR .env
./veyldock
```

---

## Config in Docker

When running via Docker or Docker Compose, pass variables via `environment:` or `--env-file`:

```bash
docker run -p 8080:8080 -p 2525:2525 \
  -e VEYLDOCK_DOMAIN=mail.example.com \
  -e ADMIN_PASSWORD=changeme \
  -v veyldock_data:/data \
  ghcr.io/dml-labs/veyldock:latest
```

See [deployment.md](deployment.md) for the full Docker Compose example.
