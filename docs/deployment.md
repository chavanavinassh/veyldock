# Deployment Guide

This guide covers every supported platform: Linux (all major distros), macOS (Intel & Apple Silicon), Windows 10/11, Android (Termux), Docker, Podman, Docker Compose, and Nginx reverse proxy.

---

## Linux

Supports all major distributions: **Ubuntu, Debian, Fedora, Arch, Mint, Pop!_OS, Manjaro**, and any other distro with glibc 2.17+.

> **One-line installer** — detects your distro, downloads the right binary, and optionally installs a systemd service:
> ```bash
> curl -fsSL https://raw.githubusercontent.com/dml-labs/veyldock/main/install.sh | bash
> ```

### Manual install + systemd

#### 1. Download & install

```bash
# Replace linux_amd64 with your platform (linux_amd64, linux_arm64, linux_arm)
curl -L https://github.com/dml-labs/veyldock/releases/latest/download/veyldock_linux_amd64.tar.gz \
  | tar -xz -C /usr/local/bin
chmod +x /usr/local/bin/veyldock
```

> **Architecture reference**
> | CPU | Slug |
> |-----|------|
> | x86-64 (most desktops/VPS) | `linux_amd64` |
> | ARM 64-bit (Raspberry Pi 4/5, Oracle ARM) | `linux_arm64` |
> | ARM 32-bit (Raspberry Pi 2/3) | `linux_arm` |

#### 2. Create data directory

```bash
sudo mkdir -p /var/lib/veyldock
sudo useradd --system --no-create-home --shell /sbin/nologin veyldock
sudo chown veyldock:veyldock /var/lib/veyldock
```

#### 3. Create environment file

```bash
sudo tee /etc/veyldock.env << 'EOF'
PORT=8080
SMTP_PORT=2525
VEYLDOCK_DOMAIN=mail.example.com
DATABASE_PATH=/var/lib/veyldock/veyldock.db
MAILBOX_TTL=24h
ADMIN_PASSWORD=changeme_use_openssl_rand_hex_32
LOG_LEVEL=info
EOF
sudo chmod 600 /etc/veyldock.env
```

#### 4. Create systemd service

```ini
# /etc/systemd/system/veyldock.service
[Unit]
Description=VeylDock — self-hosted disposable email
After=network.target
Wants=network.target

[Service]
Type=simple
User=veyldock
Group=veyldock
ExecStart=/usr/local/bin/veyldock
EnvironmentFile=/etc/veyldock.env
Restart=always
RestartSec=5
# Harden the service
NoNewPrivileges=true
PrivateTmp=true
ProtectHome=true
ProtectSystem=strict
ReadWritePaths=/var/lib/veyldock

[Install]
WantedBy=multi-user.target
```

#### 5. Enable & start

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now veyldock
sudo systemctl status veyldock
```

#### 6. Port forwarding (port 25 → 2525)

Standard SMTP uses port 25. Redirect it to VeylDock's unprivileged port:

```bash
sudo iptables -t nat -A PREROUTING -p tcp --dport 25 -j REDIRECT --to-port 2525
# Persist:
sudo apt install iptables-persistent && sudo netfilter-persistent save
```

---

## Podman

Podman is a rootless drop-in alternative to Docker. All `docker` commands work with `podman`:

```bash
podman run -d \
  --name veyldock \
  -p 8080:8080 \
  -p 2525:2525 \
  -e VEYLDOCK_DOMAIN=mail.example.com \
  -v veyldock_data:/data \
  ghcr.io/dml-labs/veyldock:latest
```

### Podman Compose

```bash
# Same docker-compose.yml works with podman-compose
podman-compose up -d
```

### Systemd socket activation (rootless, auto-start)

```bash
podman generate systemd --name veyldock --new --files
mkdir -p ~/.config/systemd/user
cp container-veyldock.service ~/.config/systemd/user/
systemctl --user daemon-reload
systemctl --user enable --now container-veyldock
loginctl enable-linger $USER
```

---

## macOS

Supports **Intel (x86-64)** and **Apple Silicon (M1/M2/M3/M4)** — no Rosetta required.

```bash
# Apple Silicon
curl -L https://github.com/dml-labs/veyldock/releases/latest/download/veyldock_darwin_arm64.tar.gz \
  | tar -xz -C /usr/local/bin

# Intel Mac
curl -L https://github.com/dml-labs/veyldock/releases/latest/download/veyldock_darwin_amd64.tar.gz \
  | tar -xz -C /usr/local/bin

chmod +x /usr/local/bin/veyldock
veyldock
```

Open [http://localhost:8080](http://localhost:8080). Visit `/admin` to create your admin password on first run.

Or use the one-line installer (auto-detects Intel vs Apple Silicon):

```bash
curl -fsSL https://raw.githubusercontent.com/dml-labs/veyldock/main/install.sh | bash
```

### Run as a launchd service (auto-start on login)

```bash
mkdir -p ~/.veyldock
cat > ~/Library/LaunchAgents/com.dmllabs.veyldock.plist << 'EOF'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>             <string>com.dmllabs.veyldock</string>
  <key>ProgramArguments</key> <array><string>/usr/local/bin/veyldock</string></array>
  <key>EnvironmentVariables</key>
  <dict>
    <key>PORT</key>          <string>8080</string>
    <key>SMTP_PORT</key>     <string>2525</string>
    <key>DATABASE_PATH</key> <string>/Users/YOU/.veyldock/veyldock.db</string>
  </dict>
  <key>RunAtLoad</key> <true/>
  <key>KeepAlive</key> <true/>
  <key>StandardOutPath</key>   <string>/tmp/veyldock.log</string>
  <key>StandardErrorPath</key> <string>/tmp/veyldock.log</string>
</dict>
</plist>
EOF

launchctl load ~/Library/LaunchAgents/com.dmllabs.veyldock.plist
```

---

## Windows 10 / 11

VeylDock ships a native Windows binary — no WSL, no Cygwin required.

**PowerShell (run as Administrator):**

```powershell
# Download and extract
$ver = (Invoke-RestMethod "https://api.github.com/repos/dml-labs/veyldock/releases/latest").tag_name
$url = "https://github.com/dml-labs/veyldock/releases/download/$ver/veyldock_windows_amd64.zip"
Invoke-WebRequest -Uri $url -OutFile "$env:TEMP\veyldock.zip"
Expand-Archive -Path "$env:TEMP\veyldock.zip" -DestinationPath "C:\veyldock" -Force

# Run
cd C:\veyldock
.\veyldock.exe
```

Open [http://localhost:8080](http://localhost:8080). Visit `/admin` to create your admin password.

### Set environment variables (PowerShell)

```powershell
$env:PORT="8080"
$env:VEYLDOCK_DOMAIN="mail.example.com"
$env:DATABASE_PATH="C:\veyldock\data\veyldock.db"
.\veyldock.exe
```

### Run as a Windows Service (auto-start, Task Scheduler)

```powershell
New-Item -ItemType Directory -Force -Path "C:\veyldock\data"

$action   = New-ScheduledTaskAction -Execute "C:\veyldock\veyldock.exe"
$trigger  = New-ScheduledTaskTrigger -AtStartup
$settings = New-ScheduledTaskSettingsSet -RestartCount 3 -RestartInterval (New-TimeSpan -Minutes 1)
$principal = New-ScheduledTaskPrincipal -UserId "SYSTEM" -LogonType ServiceAccount -RunLevel Highest
Register-ScheduledTask -TaskName "VeylDock" `
  -Action $action -Trigger $trigger -Settings $settings -Principal $principal -Force
Start-ScheduledTask -TaskName "VeylDock"
```

### Windows Firewall

```powershell
New-NetFirewallRule -DisplayName "VeylDock HTTP" -Direction Inbound -Protocol TCP -LocalPort 8080 -Action Allow
New-NetFirewallRule -DisplayName "VeylDock SMTP" -Direction Inbound -Protocol TCP -LocalPort 2525 -Action Allow
```

---

## Android (Termux)

Run VeylDock on your Android phone or tablet via [Termux](https://termux.dev/).

```bash
pkg update && pkg install curl tar
curl -fsSL https://raw.githubusercontent.com/dml-labs/veyldock/main/install.sh | bash
veyldock
```

Open `http://localhost:8080` in your mobile browser.

> **Note:** Termux runs at user level — port 2525 works, port 25 does not (Android blocks ports < 1024). For production SMTP you need a VPS.

---

## Docker

```bash
docker run -d \
  --name veyldock \
  --restart unless-stopped \
  -p 8080:8080 \
  -p 25:2525 \
  -e VEYLDOCK_DOMAIN=mail.example.com \
  -e ACCESS_MODE=private \
  -e ADMIN_PASSWORD=$(openssl rand -hex 32) \
  -e DATABASE_PATH=/data/veyldock.db \
  -v veyldock_data:/data \
  ghcr.io/dml-labs/veyldock:latest
```

---

## Docker Compose (with Optional Automatic HTTPS via Caddy)

```bash
cp .env.example .env
# Edit VEYLDOCK_DOMAIN=mail.yourdomain.com (and optional ACCESS_MODE=private)
docker compose up -d

# Or deploy with automatic Let's Encrypt HTTPS + port 25 SMTP:
docker compose -f docker-compose.yml -f compose.caddy.yml up -d
```

To complete first-run setup when `ADMIN_PASSWORD` is left empty, check the one-time setup token in container logs:

```bash
docker compose logs veyldock | grep -i token
```

Then click **Setup Admin** directly on the site (or visit `/admin/setup`) to create your administrator login, set your primary mail domain, and choose your **Access Mode** (`private` vs `public`) and **Registration Policy** (`disabled`, `invite`, or `open`). Afterwards, reach the dashboard anytime via **Admin Login** (`/admin/login`) or the portal switcher on `/login`.

For PostgreSQL or MySQL/MariaDB instead of SQLite:

```bash
docker compose -f docker-compose.yml -f compose.postgres.yml up -d
# or
docker compose -f docker-compose.yml -f compose.mysql.yml up -d
```

---

## Nginx Reverse Proxy

Drop this config into `/etc/nginx/sites-available/veyldock` and symlink it. Works with Certbot / Cloudflare for TLS.

```nginx
upstream veyldock {
    server 127.0.0.1:8080;
    keepalive 32;
}

server {
    listen 80;
    listen [::]:80;
    server_name mail.example.com;

    # ACME challenge for Certbot
    location /.well-known/acme-challenge/ {
        root /var/www/certbot;
    }

    location / {
        return 301 https://$host$request_uri;
    }
}

server {
    listen 443 ssl http2;
    listen [::]:443 ssl http2;
    server_name mail.example.com;

    ssl_certificate     /etc/letsencrypt/live/mail.example.com/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/mail.example.com/privkey.pem;
    ssl_session_cache   shared:SSL:10m;
    ssl_session_timeout 10m;
    ssl_protocols       TLSv1.2 TLSv1.3;
    ssl_ciphers         HIGH:!aNULL:!MD5;

    client_max_body_size 30M;
    proxy_buffering off;

    # WebSocket — must be proxied with upgrade headers
    location /ws {
        proxy_pass         http://veyldock;
        proxy_http_version 1.1;
        proxy_set_header   Upgrade $http_upgrade;
        proxy_set_header   Connection "upgrade";
        proxy_set_header   Host $host;
        proxy_read_timeout 86400;
    }

    # API + SPA frontend
    location / {
        proxy_pass         http://veyldock;
        proxy_http_version 1.1;
        proxy_set_header   Host $host;
        proxy_set_header   X-Real-IP $remote_addr;
        proxy_set_header   X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header   X-Forwarded-Proto $scheme;
        proxy_read_timeout 60s;
    }
}
```

Enable the site:

```bash
sudo ln -s /etc/nginx/sites-available/veyldock /etc/nginx/sites-enabled/
sudo nginx -t && sudo systemctl reload nginx
```

### Certbot (Let's Encrypt)

```bash
sudo apt install certbot python3-certbot-nginx
sudo certbot --nginx -d mail.example.com
```

---

## Fly.io

```bash
fly launch --name veyldock --region iad
fly secrets set ADMIN_PASSWORD=$(openssl rand -hex 32)
fly secrets set VEYLDOCK_DOMAIN=veyldock.fly.dev
fly volumes create veyldock_data --size 1
fly deploy
```

`fly.toml`:
```toml
[build]

[[services]]
  internal_port = 8080
  protocol = "tcp"

  [[services.ports]]
    handlers = ["http"]
    port = 80
    force_https = true

  [[services.ports]]
    handlers = ["tls", "http"]
    port = 443

[mounts]
  source = "veyldock_data"
  destination = "/data"
```

---

## Building from Source

```bash
git clone https://github.com/dml-labs/veyldock
cd veyldock

# 1. Build the React frontend (output embedded into the binary)
cd web && pnpm install --ignore-workspace && pnpm build && cd ..

# 2. Build the Go binary
go build -buildvcs=false -ldflags="-s -w" -o bin/veyldock ./cmd/veyldock

# 3. Run
./bin/veyldock
```

Requirements: Go 1.25+, Node.js 22+, pnpm 10+

---

## Updating

### Binary

```bash
curl -L https://github.com/dml-labs/veyldock/releases/latest/download/veyldock_linux_amd64.tar.gz \
  | tar -xz -C /usr/local/bin
sudo systemctl restart veyldock
```

### Docker

```bash
docker pull ghcr.io/dml-labs/veyldock:latest
docker compose up -d --force-recreate
```

---

## Health Check Endpoint

```bash
curl http://localhost:8080/api/v1/health
# {"status":"ok","version":"v1.0.0","domain":"localhost","uptime":"3h22m"}
```

Use this for load balancer health checks and uptime monitoring.
