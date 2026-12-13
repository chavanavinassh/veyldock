# SMTP Setup

VeylDock includes a built-in SMTP server that listens for inbound email. This guide explains how to configure it for production use so real email reaches your mailboxes.

---

## How It Works

1. A sender's mail server does a DNS MX lookup for your domain.
2. The MX record points to your VeylDock server's IP.
3. The sender connects to port 25 (standard SMTP) on your server.
4. A firewall rule or `iptables` redirect forwards port 25 → your `SMTP_PORT` (default `2525`).
5. VeylDock accepts the message, parses MIME, and pushes it to the matching mailbox via WebSocket.

---

## Prerequisites

| Item | Requirement |
|------|-------------|
| Domain | Any domain you control (e.g. `mail.example.com`) |
| DNS MX record | `mail.example.com. 300 IN MX 10 mail.example.com.` |
| DNS A record | `mail.example.com. 300 IN A <your-server-ip>` |
| Port 25 | Open inbound in your firewall / security group |
| `VEYLDOCK_DOMAIN` | Set to match your MX domain exactly |

---

## DNS Configuration

### MX Record

```
Type:     MX
Name:     mail          (for mail.example.com)
Value:    mail.example.com.
Priority: 10
TTL:      300
```

### A Record

```
Type:  A
Name:  mail
Value: <your-server-ip>
TTL:   300
```

Test propagation:

```bash
dig MX mail.example.com
dig A  mail.example.com
```

---

## Port Forwarding (Linux)

Standard SMTP uses port 25. Most systems require root to bind to ports below 1024. Instead, run VeylDock unprivileged on port 2525 and redirect port 25 with `iptables`:

```bash
# Redirect inbound TCP 25 → 2525
sudo iptables -t nat -A PREROUTING -p tcp --dport 25 -j REDIRECT --to-port 2525

# Persist across reboots (Debian/Ubuntu)
sudo apt install iptables-persistent
sudo netfilter-persistent save
```

Verify:

```bash
# From another machine or MX check tool
telnet mail.example.com 25
```

---

## Environment Variables

```bash
SMTP_PORT=2525
VEYLDOCK_DOMAIN=mail.example.com
SMTP_MAX_SIZE_MB=25      # reject messages larger than this (MiB)
SMTP_STARTTLS=false      # set true to advertise STARTTLS
```

---

## STARTTLS

VeylDock advertises STARTTLS on the SMTP server when `SMTP_STARTTLS=true`. Two modes are supported:

### Auto-generated self-signed cert (dev / testing)

```bash
SMTP_STARTTLS=true ./veyldock
```

An ephemeral ECDSA-P256 certificate is generated in memory at startup. It will not be trusted by external servers but is useful for local testing.

### Production certificate

```bash
SMTP_STARTTLS=true \
  TLS_CERT_FILE=/etc/letsencrypt/live/mail.example.com/fullchain.pem \
  TLS_KEY_FILE=/etc/letsencrypt/live/mail.example.com/privkey.pem \
  ./veyldock
```

#### Getting a certificate with Certbot

```bash
sudo apt install certbot
sudo certbot certonly --standalone -d mail.example.com

# Auto-renew hook to reload VeylDock
echo "0 0 * * * root certbot renew --quiet && systemctl reload veyldock" \
  | sudo tee /etc/cron.d/veyldock-certbot
```

---

## Testing SMTP Locally

```bash
# 1. Start VeylDock
./veyldock

# 2. Create a mailbox
./veyldock new --local-part test

# 3. Send a test email via CLI
./veyldock send test@localhost --subject "Hello!"

# 4. Or send via Python (useful in CI)
python3 -c "
import smtplib, email.mime.text
msg = email.mime.text.MIMEText('Hello VeylDock!')
msg['Subject'] = 'Test'
msg['From']    = 'sender@example.com'
msg['To']      = 'test@localhost'
smtplib.SMTP('localhost', 2525).send_message(msg)
"
```

---

## Testing STARTTLS

```bash
# Using openssl s_client
openssl s_client -connect mail.example.com:25 -starttls smtp

# Using swaks
swaks --to test@mail.example.com --server mail.example.com --tls
```

---

## Outbound Delivery, DKIM Signing & SMTP Submission

VeylDock supports complete bidirectional email protocols for custom domains and external clients:

1. **Outbound Delivery Modes (Admin → Settings):**
   - **External SMTP Relay:** Route outbound mail through Gmail, Resend, Brevo, Fastmail, or a Postfix smarthost.
   - **Direct MX Delivery (`:25`):** Send directly to recipient MX servers over port 25 with opportunistic STARTTLS, exponential backoff retries (`outbound_queue`), and automatic local bounce (DSN) notifications if permanent delivery fails. Requires open outbound port 25 and valid reverse DNS (`PTR`).
2. **Built-In DKIM Signing & SPF / DKIM / DMARC Verification:**
   - Generate a 2048-bit RSA DKIM keypair per domain in **Admin → Domains** and publish `<selector>._domainkey.<domain>` (`v=DKIM1; k=rsa; p=...`).
   - All outbound messages sent via Web Compose, Auto-Forwarding, or SMTP Submission from DKIM-enabled domains are automatically signed with `c=relaxed/relaxed` RSA-SHA256 `DKIM-Signature`.
   - Incoming messages on SMTP `:2525` undergo live SPF, DKIM, and DMARC checks, populating `Authentication-Results` and `Received-SPF` security badges in the reader.
3. **Authenticated SMTP Submission (`:587` / `:465`):**
   - Enable `SUBMISSION_ENABLED=true` (`587` STARTTLS) and/or `SUBMISSIONS_ENABLED=true` (`465` implicit TLS) alongside `IMAP_ENABLED=true` so Thunderbird, Apple Mail, and K-9/FairEmail can both receive and send using per-user **App Passwords**.

---

## Sub-Addressing (`+tag`), Catch-All User Routing & Spam Filtering

- **Sub-Addressing (`user+tag@domain.com`):** Incoming mail addressed with a `+tag` is routed to the base `user@domain.com` mailbox, automatically receives the normalized `tag`, sets `X-VeylDock-Subaddress`, and honors the base alias's Pause switch (`550 5.2.1 Mailbox is paused`).
- **Assigned Catch-All Owner:** In **Admin → Domains**, catch-all domains can be assigned to a specific user (`catchAllUserId`). Auto-provisioned addresses on that domain are owned permanently by that user instead of creating anonymous public mailboxes.
- **Abuse & Spam Protection:** Inbound SMTP supports per-IP message rate limits (`421` temporary defer), configurable DNSBL/RBL checks (`off` / `tag` / `reject`), and optional **Rspamd** (`/checkv2`) scoring (`X-Spam-Status`, `X-Spam-Flag: YES`, and `spam` auto-tag, or SMTP `554` rejection above threshold).

---

## Firewall Notes

| Port | Protocol | Direction | Purpose |
|------|----------|-----------|---------|
| 25   | TCP | Inbound / Outbound | Standard MX SMTP (inbound redirect → 2525; outbound Direct MX) |
| 2525 | TCP | Inbound (localhost) | VeylDock inbound MTA listener |
| 587  | TCP | Inbound | Authenticated SMTP Submission (`STARTTLS`) |
| 465  | TCP | Inbound | Authenticated SMTPS (`Implicit TLS`) |
| 1143 | TCP | Inbound | Optional IMAP4rev1 bridge |
| 1110 | TCP | Inbound | Optional POP3 bridge |
| 8080 | TCP | Inbound | HTTP / WebSocket / Admin |

If you use `ufw`:

```bash
sudo ufw allow 25/tcp
sudo ufw allow 8080/tcp
```

---

## Common Issues

| Symptom | Likely Cause | Fix |
|---------|-------------|-----|
| Email not delivered | MX record not propagated | Wait for TTL, check with `dig MX` |
| Connection refused on port 25 | Firewall blocking | Open port 25 in security group / `ufw` |
| `553 no such mailbox` | Domain mismatch | Ensure `VEYLDOCK_DOMAIN` matches MX target exactly |
| STARTTLS handshake fails | Self-signed cert | Expected for dev; use real cert in production |
| Oversized message rejected | `SMTP_MAX_SIZE_MB` too low | Increase `SMTP_MAX_SIZE_MB` |
