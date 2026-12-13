# ─── Stage 1: Build React frontend ──────────────────────────────────────────
FROM node:22-alpine AS frontend-builder

RUN corepack enable && corepack prepare pnpm@10 --activate

WORKDIR /app/web
COPY web/package.json web/pnpm-lock.yaml* web/pnpm.yaml* web/.npmrc* ./
RUN pnpm install --frozen-lockfile 2>/dev/null || pnpm install

COPY web/ ./
RUN pnpm run build


# ─── Stage 2: Build Go binary ────────────────────────────────────────────────
FROM golang:1.25-alpine AS go-builder

# SQLite (modernc.org/sqlite) is pure Go — no CGO needed.
ENV CGO_ENABLED=0 GOOS=linux

WORKDIR /app
COPY go.mod go.sum ./
RUN go mod download || true

COPY . .
COPY --from=frontend-builder /app/web/dist ./web/dist

RUN if ! go mod verify >/dev/null 2>&1; then go mod tidy; fi && \
    mkdir -p /tmp/data && \
    go build \
      -buildvcs=false \
      -ldflags="-s -w -X main.version=${APP_VERSION:-v1.0.0}" \
      -o bin/veyldock \
      ./cmd/veyldock


# ─── Stage 3: Minimal runtime image ─────────────────────────────────────────
FROM gcr.io/distroless/static:nonroot

WORKDIR /app
COPY --from=go-builder /app/bin/veyldock /app/veyldock
COPY --from=go-builder --chown=65532:65532 /tmp/data /data

# Persistent data directory
VOLUME ["/data"]

# HTTP
EXPOSE 8080
# SMTP
EXPOSE 2525
# Optional IMAP / POP3 / SMTP Submission bridge
EXPOSE 1143 1110 587 465

LABEL org.opencontainers.image.title="VeylDock"
LABEL org.opencontainers.image.description="Self-hosted multi-domain & multi-user email service"
LABEL org.opencontainers.image.url="https://github.com/dml-labs/veyldock"
LABEL org.opencontainers.image.source="https://github.com/dml-labs/veyldock"
LABEL org.opencontainers.image.licenses="Apache-2.0"
LABEL org.opencontainers.image.vendor="DML Labs"

ENV PORT=8080 \
    SMTP_PORT=2525 \
    SUBMISSION_PORT=587 \
    SUBMISSIONS_PORT=465 \
    IMAP_PORT=1143 \
    POP3_PORT=1110 \
    DATABASE_DRIVER="" \
    DATABASE_URL="" \
    DATABASE_PATH=/data/veyldock.db \
    VEYLDOCK_DOMAIN=localhost \
    ACCESS_MODE=public \
    LOG_LEVEL=info \
    APP_VERSION=v1.0.0

HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 \
  CMD ["/app/veyldock", "healthcheck"]

ENTRYPOINT ["/app/veyldock"]
