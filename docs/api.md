# REST API Reference

VeylDock exposes a REST API at `/api/v1`. All request and response bodies use JSON (`Content-Type: application/json`).

---

## Authentication

When `API_KEY` is set, every `/api/v1/*` request must include the key. The `/api/v1/health` endpoint is always public.

```
X-API-Key: <your-api-key>
```

Alternatively, pass it as a query parameter:

```
GET /api/v1/mailbox?api_key=<your-api-key>
```

When `API_KEY` is not set, the API is open (default for self-hosting).

---

## Mailboxes

### Create mailbox

```
POST /api/v1/mailbox
```

**Request body** (all fields optional):

```json
{
  "localPart": "mytemp",
  "ttlHours": 1,
  "label": "Shopping",
  "notes": "Online store receipts"
}
```

| Field | Type | Constraint |
|-------|------|-----------|
| `localPart` | `string` | 3–32 chars, `[a-z0-9][a-z0-9\-\.]*[a-z0-9]`, no consecutive dots/hyphens |
| `ttlHours` | `int` | `1`, `6`, `24`, `168`, or `720` (authenticated). Omit for server default (`MAILBOX_TTL`) |
| `label` | `string` | Optional friendly alias label (max 60 chars) |
| `notes` | `string` | Optional alias notes (max 500 chars) |

**Responses:**

| Status | Meaning |
|--------|---------|
| `201 Created` | Mailbox created — body is the mailbox object |
| `400 Bad Request` | Invalid `ttlHours` value |
| `409 Conflict` | `localPart` already taken |
| `422 Unprocessable Entity` | `localPart` failed validation |
| `429 Too Many Requests` | Rate limit exceeded (20 creations / IP / hour) |

**Example:**

```bash
curl -X POST http://localhost:8080/api/v1/mailbox \
  -H "Content-Type: application/json" \
  -d '{"localPart": "mytemp", "ttlHours": 1}'
```

```json
{
  "id": "01HXYZ...",
  "address": "mytemp@localhost",
  "localPart": "mytemp",
  "domain": "localhost",
  "createdAt": "2026-06-04T08:00:00Z",
  "expiresAt": "2026-06-04T09:00:00Z",
  "emailCount": 0
}
```

---

### Get mailbox

```
GET /api/v1/mailbox/{address}
```

Returns mailbox info including email count.

**Example:**

```bash
curl http://localhost:8080/api/v1/mailbox/mytemp@localhost
```

---

### Update alias settings

```
PATCH /api/v1/mailbox/{address}
```

Partially updates an alias label (`<= 60` chars), notes (`<= 500` chars), email signature (`<= 2000` chars), or pause state (`isPaused`). When paused, incoming SMTP mail is rejected with `550 5.2.1 Mailbox is paused` while existing stored emails remain readable.

```json
{
  "label": "Shopping",
  "notes": "Store receipts",
  "signature": "Best regards,\nShopping Team",
  "isPaused": true
}
```

---

### Delete mailbox

```
DELETE /api/v1/mailbox/{address}
```

Permanently deletes the mailbox and all its emails and attachments.

**Response:** `204 No Content`

---

### Shared Team Mailbox Collaborators

```
GET    /api/v1/mailbox/{address}/members
POST   /api/v1/mailbox/{address}/members
DELETE /api/v1/mailbox/{address}/members/{userId}
```

Share a user-owned mailbox with other accounts as `editor` (read, flag, send, reply, draft) or `viewer` (read-only). Owners add/remove collaborators; collaborators may also remove themselves.

```json
{
  "username": "bob",
  "role": "editor"
}
```

---

## Authentication, Invites, Password Reset & 2FA

| Method | Endpoint | Description |
|--------|----------|-------------|
| `POST` | `/api/v1/auth/login` | Sign in with username + password (returns `status: "mfa_required"` + `mfaToken` when 2FA is active) |
| `POST` | `/api/v1/auth/login/mfa` | Complete 2FA sign-in with `{ mfaToken, code }` (TOTP or recovery code) |
| `POST` | `/api/v1/auth/passkey/login/begin` / `finish` | WebAuthn / FIDO2 passwordless or 2FA passkey assertion |
| `GET` | `/api/v1/auth/invite/{token}` | Validate an invite token & inspect granted role/quota/email lock |
| `POST` | `/api/v1/auth/register` | Register a new account (open signup or valid invite token according to `SIGNUP_MODE`) |
| `POST` | `/api/v1/auth/forgot-password` | Email a one-time password reset link to the user's recovery email |
| `POST` | `/api/v1/auth/reset-password` | Set a new password using a reset token and invalidate prior sessions |
| `PATCH` | `/api/v1/auth/profile` | Update signed-in user's `displayName` and recovery `email` |
| `GET` | `/api/v1/auth/security` | Inspect TOTP status, recovery code count, and registered passkeys |
| `POST` | `/api/v1/auth/2fa/totp/begin` / `enable` / `disable` | Enroll TOTP authenticator (returns `otpauthUrl`, then 8 one-time recovery codes) |
| `POST/DELETE` | `/api/v1/auth/2fa/passkey/...` | Register (`register/begin`, `register/finish`) or delete (`/{id}`) WebAuthn passkeys |

---

## Emails

### Global search & list emails across user aliases

```
GET /api/v1/emails?q=invoice&archived=all&trashed=false&tag=Receipts&limit=50&offset=0
```

Requires an authenticated user session. Uses SQLite FTS5 / PostgreSQL GIN / MySQL search across all active mailboxes owned by the current user (subject, sender, recipient, body text, alias label, tags, and attachment filenames), ordered newest first. Supports `q`, `archived` (`true` | `false` | `all`), `trashed` (`false` default | `true` | `all`), `sent` (`all` default | `true` | `false`), `tag`, `starred`, `read`, `hasAttachments`, and `mailbox` query parameters.

---

### Bulk update or empty trash

```
POST /api/v1/emails/bulk
POST /api/v1/mailbox/{address}/emails/bulk
DELETE /api/v1/emails/trash
```

Applies an action (`read`, `unread`, `star`, `unstar`, `archive`, `unarchive`, `trash`, `untrash`, `tag`, `untag`, or `delete`) to up to 200 email IDs in one request. `/api/v1/emails/bulk` spans any owned mailboxes; `/api/v1/mailbox/{address}/emails/bulk` is scoped to a single mailbox. `DELETE /api/v1/emails/trash` permanently empties all trashed mail for the signed-in user.

```json
{
  "ids": ["01HXYZ..."],
  "action": "archive"
}
```

---

### Update email flags

```
PATCH /api/v1/mailbox/{address}/emails/{emailId}
```

Partially updates `isRead`, `isStarred`, or `isArchived` on an email and broadcasts an `email_update` event over WebSocket.

```json
{
  "isStarred": true,
  "isArchived": false
}
```

---

### List emails

```
GET /api/v1/mailbox/{address}/emails?limit=50&offset=0
```

| Query param | Default | Description |
|-------------|---------|-------------|
| `limit` | `50` | Max emails to return (1–200) |
| `offset` | `0` | Pagination offset |

**Response** is an array of email summary objects (no body text or attachments — use the detail endpoint for those).

---

### Get email

```
GET /api/v1/mailbox/{address}/emails/{emailId}
```

Returns full email with `bodyText`, `bodyHTML`, and attachment metadata.

```json
{
  "id": "01HXYZ...",
  "from": "noreply@github.com",
  "to": "mytemp@localhost",
  "subject": "Verify your email address",
  "bodyText": "Thanks for signing up...",
  "bodyHTML": "<html>...",
  "isRead": false,
  "receivedAt": "2026-06-04T08:01:00Z",
  "attachments": [
    {
      "id": "01HABC...",
      "filename": "document.pdf",
      "contentType": "application/pdf",
      "size": 204800
    }
  ]
}
```

---

### Delete email

```
DELETE /api/v1/mailbox/{address}/emails/{emailId}
```

**Response:** `204 No Content`

---

### Mark email as read

```
PATCH /api/v1/mailbox/{address}/emails/{emailId}/read
```

**Response:** `200 OK`

---

### Download / preview attachment

```
GET /api/v1/mailbox/{address}/emails/{emailId}/attachments/{attachmentId}?inline=1
```

Returns the raw attachment file. By default `Content-Disposition` is `attachment; filename="<filename>"`. Passing `?inline=1` serves safe previewable MIME types (`image/*` except SVG, `application/pdf`, `text/plain`, `application/json`, `text/calendar`, `text/csv`, `text/markdown`) with `Content-Disposition: inline` under `Content-Security-Policy: sandbox; default-src 'none'`.

> **Note:** Attachment binary data is never included in the email JSON — only metadata. Always use this endpoint to download the file.

---

## Outbound Sending, Forwarding & Notifications

### Compose, reply, or forward from an alias

```
POST /api/v1/mailbox/{address}/send
```

Requires an authenticated user (or `X-API-Key`) and an enabled outbound SMTP relay (personal or server-wide). Supports multi-recipient `to`, `cc`, `bcc` lists, rich HTML + plain-text bodies, file attachments, saves a copy to the **Sent** folder with conversation thread linking, and optionally deletes `draftId`.

```json
{
  "to": ["recipient@example.com"],
  "cc": ["team@example.com"],
  "bcc": ["audit@example.com"],
  "subject": "Re: Order confirmation",
  "bodyText": "Thanks!",
  "bodyHtml": "<p><strong>Thanks!</strong></p>",
  "replyToEmailId": "01HXYZ...",
  "attachments": [
    { "filename": "invoice.pdf", "contentType": "application/pdf", "dataBase64": "..." }
  ],
  "draftId": "01HDRAFT..."
}
```

### Personal SMTP relay, drafts, contacts & notification channels

Authenticated users can also configure:
- `GET / POST /api/v1/drafts`, `PUT / DELETE /api/v1/drafts/{id}` (auto-saved compose, reply, and forward drafts with attachments)
- `GET /api/v1/contacts?q=...` (recent correspondent autocomplete derived from sent & received mail)
- `GET / PUT / DELETE /api/v1/settings/smtp` and `POST /api/v1/settings/smtp/test`
- `GET / POST / PATCH / DELETE /api/v1/forwarding`
- `GET / POST / PATCH / DELETE /api/v1/notifications/channels` + `POST /api/v1/notifications/channels/{id}/test` (`ntfy`, `telegram`, `discord`, `webhook`)
- `GET / POST /api/v1/privacy/blocked` + `DELETE /api/v1/privacy/blocked/{id}` (personal sender/domain blocklist)
- `GET / POST /api/v1/privacy/rules` + `PATCH / DELETE /api/v1/privacy/rules/{id}` (auto-archive, auto-star, auto-tag, keep forever, auto-delete TTL rules)
- `POST /api/v1/mailbox/{address}/emails/{emailId}/unsubscribe` (RFC 8058 One-Click POST / mailto / safe URL redirect)
- `GET / POST /api/v1/auth/app-passwords` + `DELETE /api/v1/auth/app-passwords/{id}` (per-user revocable IMAP / POP3 app passwords)

---

## Health Check

```
GET /api/v1/health
```

Always public — no API key required. Suitable for load balancer health checks.

```json
{
  "status": "ok",
  "version": "v1.0.0",
  "domain": "localhost",
  "uptime": "3h22m"
}
```

---

## WebSocket

```
GET /ws?address={mailbox-address}
```

Establishes a WebSocket connection for real-time email delivery to a specific mailbox. The server sends JSON frames:

### Message types

**`subscribed`** — connection confirmed

```json
{ "type": "subscribed", "address": "mytemp@localhost" }
```

**`new_email`** — email arrived

```json
{
  "type": "new_email",
  "email": { "id": "...", "from": "...", "subject": "...", ... }
}
```

**`email_delete`** — email deleted by another client

```json
{ "type": "email_delete", "emailId": "01HXYZ..." }
```

**`email_update`** — email flags (`isRead`, `isStarred`, `isArchived`) changed on another device

```json
{
  "type": "email_update",
  "emailIds": ["01HXYZ..."],
  "flags": { "isStarred": true }
}
```

**`heartbeat`** — keep-alive ping every 30 seconds

```json
{ "type": "heartbeat" }
```

---

## Prometheus Metrics

```
GET /metrics
```

Prometheus text format. Protected by `Authorization: Bearer <ADMIN_PASSWORD>` when `ADMIN_PASSWORD` is set; open otherwise.

```bash
curl -H "Authorization: Bearer $ADMIN_PASSWORD" http://localhost:8080/metrics
```

| Metric | Type | Description |
|--------|------|-------------|
| `veyldock_mailboxes_created_total` | Counter | Mailboxes created (by domain) |
| `veyldock_mailboxes_deleted_total` | Counter | Mailboxes deleted (by domain + reason) |
| `veyldock_emails_received_total` | Counter | Emails received via SMTP |
| `veyldock_ws_connections_active` | Gauge | Active WebSocket connections |
| `veyldock_smtp_connections_total` | Counter | SMTP connections accepted |
| `veyldock_http_requests_total` | Counter | HTTP requests by method, route, status |
| `veyldock_http_request_duration_seconds` | Histogram | HTTP request latency |

---

## Admin API

All protected admin endpoints require a valid admin session cookie (`veyldock_session`, set by `POST /admin/api/login`).

| Method | Endpoint | Description |
|--------|----------|-------------|
| `GET` | `/admin/api/setup-status` | Check whether initial setup is needed |
| `POST` | `/admin/api/setup` | Complete initial admin setup (with `setupToken`) |
| `POST` | `/admin/api/login` | Log in as admin — sets `veyldock_session` cookie |
| `POST` | `/admin/api/logout` | Clear session cookie |
| `GET` | `/admin/api/stats` | Server stats (total/active/expired mailboxes, emails, users, domains, DB size) |
| `GET` | `/admin/api/mailboxes` | Paginated mailbox list |
| `DELETE` | `/admin/api/mailboxes/{id}` | Delete a specific mailbox |
| `POST` | `/admin/api/purge-expired` | Purge all expired mailboxes |
| `POST` | `/admin/api/vacuum` | Compact SQLite database file (`VACUUM`) |
| `GET/POST/PATCH/DELETE` | `/admin/api/users` | Full user account CRUD (`user` / `admin`, quotas, allowed domains) |
| `GET/POST/DELETE` | `/admin/api/invites` | List, create (`email`, `role`, `maxUses`, `expiresInHours`), and revoke invite links |
| `GET/POST/PATCH/DELETE` | `/admin/api/domains` | Runtime custom domain CRUD (incl. `catchAllUserId` routing), DNS check (`/verify`), & DKIM (`POST/PATCH .../dkim`) |
| `GET/PUT` | `/admin/api/smtp-relay` | Configure global outbound `relay` or `direct_mx` delivery (`POST /admin/api/smtp-relay/test` to verify) |
| `GET/POST/DELETE` | `/admin/api/outbound-queue` | Inspect persistent outbound queue, `POST .../retry` failed/pending jobs, or delete jobs |
| `GET/PATCH` | `/admin/api/settings` | Toggle `accessMode` (`public` / `private`), `signupMode` (`disabled` / `invite` / `open`), and `allowPermanent` |
| `GET/PUT` | `/admin/api/spam` | Configure SMTP per-IP rate limits, DNSBL/RBL mode & servers, and Rspamd URL/threshold |
| `GET/POST` | `/admin/api/storage/s3` | View masked S3 config & test bucket connectivity (`POST /admin/api/storage/s3/test`) |
| `GET/PUT/POST/DELETE` | `/admin/api/backups` | Configure schedule (`/backups/settings`), trigger snapshot (`POST /backups`), list, download (`/{file}/download`), or delete |
| `GET` | `/admin/api/config` | Sanitised runtime config (no secrets) |

---

## Error Format

All errors return a JSON body:

```json
{
  "error": "human-readable message"
}
```

## Rate Limiting

Mailbox creation is rate-limited to **20 per IP per hour** using a fixed-window counter. Exceeding this returns `429 Too Many Requests`.
