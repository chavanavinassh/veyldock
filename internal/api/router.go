// Package api wires up the HTTP router for VeylDock's REST API and
// WebSocket endpoint. The embedded React SPA is served as a catch-all.
package api

import (
	"context"
	"embed"
	"io/fs"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimiddleware "github.com/go-chi/chi/v5/middleware"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/dml-labs/veyldock/internal/api/admin"
	"github.com/dml-labs/veyldock/internal/api/handler"
	"github.com/dml-labs/veyldock/internal/api/middleware"
	"github.com/dml-labs/veyldock/internal/auth"
	"github.com/dml-labs/veyldock/internal/backup"
	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/logbuf"
	"github.com/dml-labs/veyldock/internal/metrics"
	"github.com/dml-labs/veyldock/internal/netutil"
	"github.com/dml-labs/veyldock/internal/objstore"
	"github.com/dml-labs/veyldock/internal/outbound"
	"github.com/dml-labs/veyldock/internal/ratelimit"
	"github.com/dml-labs/veyldock/internal/service"
	"github.com/dml-labs/veyldock/internal/spam"
	"github.com/dml-labs/veyldock/internal/storage"
	"github.com/dml-labs/veyldock/internal/ws"
)

// NewRouter builds and returns the main HTTP mux.
func NewRouter(
	cfg *config.Config,
	db *storage.DB,
	mailboxes domain.MailboxRepository,
	emails domain.EmailRepository,
	users domain.UserRepository,
	domains *service.DomainService,
	authMgr *auth.Manager,
	hub *ws.Hub,
	webFS embed.FS,
	ring *logbuf.RingBuffer,
	ipResolver *netutil.IPResolver,
	outSvc *outbound.Service,
	s3Client *objstore.Client,
	spamFilter *spam.Filter,
	backupMgr *backup.Manager,
) http.Handler {
	r := chi.NewRouter()

	r.Use(chimiddleware.RequestID)
	r.Use(requestLogger(ipResolver))
	r.Use(chimiddleware.Recoverer)
	r.Use(securityHeadersMiddleware)
	r.Use(corsMiddleware(cfg.AllowedOrigins))

	lockout := admin.NewLockout()
	adm := admin.NewHandler(cfg, db, mailboxes, emails, users, domains, authMgr, ring, lockout, ipResolver)
	adm.SetOutbound(outSvc)
	adm.SetInfrastructure(s3Client, spamFilter, backupMgr)

	// Prometheus metrics endpoint.
	metricsHandler := promhttp.Handler()
	r.Get("/metrics", func(w http.ResponseWriter, req *http.Request) {
		if !adm.NeedsSetup(req) {
			authHeader := req.Header.Get("Authorization")
			tokenOK := cfg.AdminPassword != "" && authHeader == "Bearer "+cfg.AdminPassword
			if !tokenOK && !adm.HasValidAdminSession(req) {
				w.Header().Set("WWW-Authenticate", `Bearer realm="VeylDock metrics"`)
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
		}
		metricsHandler.ServeHTTP(w, req)
	})

	// WebSocket endpoint — validates Origin, enforces private/API_KEY mode, and verifies per-mailbox ownership.
	r.Get("/ws", func(w http.ResponseWriter, req *http.Request) {
		su, hasSession := authMgr.ResolveRequest(req)
		hasKey := cfg.APIKey != "" && authMgr.HasValidAPIKey(req)

		if cfg.APIKey != "" && !hasKey && !hasSession {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if authMgr.AccessMode(req.Context()) == "private" && !hasSession && !hasKey {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		ws.ServeWS(hub, w, req, ws.ServeOptions{
			AllowedOrigins: cfg.AllowedOrigins,
			Authorize: func(ctx context.Context, mailboxAddr string) bool {
				if hasKey {
					return true
				}
				mb, err := mailboxes.FindByAddress(ctx, mailboxAddr)
				if err != nil || mb == nil || mb.IsExpired() {
					return false
				}
				if mb.UserID == "" {
					return true
				}
				if !hasSession {
					return false
				}
				if su.Role == domain.RoleAdmin || su.ID == mb.UserID {
					return true
				}
				role, err := mailboxes.GetMemberRole(ctx, mb.ID, su.ID)
				return err == nil && role != ""
			},
		})
	})

	// Rate limiter: max 20 new mailboxes per IP per hour (using trusted-proxy-aware resolver).
	mailboxLimiter := ratelimit.NewWithResolver(20, time.Hour, ipResolver)

	// REST API v1
	authH := handler.NewAuthHandler(authMgr, users, lockout, ipResolver)
	authH.SetAppPasswords(db.AppPasswords)
	authH.SetSecurityServices(cfg, db.Invites, db.Resets, db.TwoFA, outSvc, domains)
	mbh := handler.NewMailboxHandler(cfg, mailboxes, emails, domains, authMgr)
	mbh.SetUsers(users)
	eh := handler.NewEmailHandler(mailboxes, emails, hub)
	oh := handler.NewOutboundHandler(cfg, mailboxes, emails, db.Relays, db.Forwarding, db.Notifications, db.Drafts, outSvc)
	ph := handler.NewPrivacyHandler(mailboxes, emails, db.Privacy, outSvc)

	r.Route("/api/v1", func(r chi.Router) {
		r.Use(chimiddleware.Compress(5))
		r.Use(middleware.ResolveAuth(authMgr, cfg.APIKey))

		r.Get("/health", handler.Health)
		r.Get("/config", handler.Config(cfg, domains, authMgr, outSvc, s3Client, backupMgr))

		// User authentication, 2FA (TOTP & Passkeys), invites & password reset
		r.Get("/auth/me", authH.Me)
		r.Post("/auth/login", authH.Login)
		r.Post("/auth/login/mfa", authH.VerifyMFA)
		r.Post("/auth/logout", authH.Logout)
		r.Patch("/auth/profile", authH.UpdateProfile)
		r.Post("/auth/password", authH.ChangePassword)
		r.Get("/auth/invite/{token}", authH.CheckInvite)
		r.Post("/auth/register", authH.Register)
		r.Post("/auth/forgot-password", authH.ForgotPassword)
		r.Post("/auth/reset-password", authH.ResetPassword)
		r.Get("/auth/security", authH.SecurityOverview)
		r.Post("/auth/2fa/totp/begin", authH.BeginTOTPSetup)
		r.Post("/auth/2fa/totp/enable", authH.EnableTOTP)
		r.Post("/auth/2fa/totp/disable", authH.DisableTOTP)
		r.Post("/auth/2fa/passkey/register/begin", authH.BeginPasskeyRegister)
		r.Post("/auth/2fa/passkey/register/finish", authH.FinishPasskeyRegister)
		r.Delete("/auth/2fa/passkey/{id}", authH.DeletePasskey)
		r.Post("/auth/passkey/login/begin", authH.BeginPasskeyLogin)
		r.Post("/auth/passkey/login/finish", authH.FinishPasskeyLogin)
		r.Get("/auth/app-passwords", authH.ListAppPasswords)
		r.Post("/auth/app-passwords", authH.CreateAppPassword)
		r.Delete("/auth/app-passwords/{id}", authH.DeleteAppPassword)

		// User-owned & shared team mailboxes + unified inbox
		r.Get("/mailboxes", mbh.ListMine)
		r.Get("/emails", eh.ListAllMine)
		r.Post("/emails/bulk", eh.BulkUser)
		r.Delete("/emails/trash", eh.EmptyTrash)

		r.With(mailboxLimiter.Middleware).Post("/mailbox", mbh.Create)
		r.Get("/mailbox/{address}", mbh.Get)
		r.Patch("/mailbox/{address}", mbh.Update)
		r.Patch("/mailbox/{address}/extend", mbh.Extend)
		r.Delete("/mailbox/{address}", mbh.Delete)
		r.Get("/mailbox/{address}/members", mbh.ListMembers)
		r.Post("/mailbox/{address}/members", mbh.AddMember)
		r.Delete("/mailbox/{address}/members/{userId}", mbh.RemoveMember)

		r.Get("/mailbox/{address}/emails", eh.List)
		r.Post("/mailbox/{address}/emails/bulk", eh.BulkMailbox)
		r.Get("/mailbox/{address}/emails/{id}", eh.Get)
		r.Patch("/mailbox/{address}/emails/{id}", eh.UpdateFlags)
		r.Delete("/mailbox/{address}/emails/{id}", eh.Delete)
		r.Patch("/mailbox/{address}/emails/{id}/read", eh.MarkRead)
		r.Get("/mailbox/{address}/emails/{id}/attachments/{attachmentId}", eh.GetAttachment)
		r.Post("/mailbox/{address}/emails/{id}/unsubscribe", ph.UnsubscribeEmail)
		r.Post("/mailbox/{address}/send", oh.SendEmail)

		// Personal sender blocklist & auto-rules
		r.Get("/privacy/blocked", ph.ListBlocked)
		r.Post("/privacy/blocked", ph.AddBlocked)
		r.Delete("/privacy/blocked/{id}", ph.DeleteBlocked)
		r.Get("/privacy/rules", ph.ListRules)
		r.Post("/privacy/rules", ph.CreateRule)
		r.Patch("/privacy/rules/{id}", ph.UpdateRule)
		r.Delete("/privacy/rules/{id}", ph.DeleteRule)

		// Personal outbound SMTP relay, forwarding rules & mobile alerts
		r.Get("/settings/smtp", oh.GetPersonalRelay)
		r.Put("/settings/smtp", oh.UpsertPersonalRelay)
		r.Delete("/settings/smtp", oh.DeletePersonalRelay)
		r.Post("/settings/smtp/test", oh.TestPersonalRelay)

		r.Get("/forwarding", oh.ListForwarding)
		r.Post("/forwarding", oh.CreateForwarding)
		r.Patch("/forwarding/{id}", oh.UpdateForwarding)
		r.Delete("/forwarding/{id}", oh.DeleteForwarding)

		r.Get("/notifications/channels", oh.ListChannels)
		r.Post("/notifications/channels", oh.CreateChannel)
		r.Patch("/notifications/channels/{id}", oh.UpdateChannel)
		r.Delete("/notifications/channels/{id}", oh.DeleteChannel)
		r.Post("/notifications/channels/{id}/test", oh.TestChannel)

		// Server-synced compose drafts & recent contact autocomplete
		r.Get("/drafts", oh.ListDrafts)
		r.Post("/drafts", oh.CreateDraft)
		r.Put("/drafts/{id}", oh.UpdateDraft)
		r.Delete("/drafts/{id}", oh.DeleteDraft)
		r.Get("/contacts", oh.ListContacts)
	})

	// Admin panel API
	r.Route("/admin/api", func(r chi.Router) {
		r.Use(chimiddleware.Compress(5))
		// Public endpoints (no auth required)
		r.Get("/setup-status", adm.SetupStatus)
		r.Post("/setup", adm.Setup)
		r.Post("/login", adm.Login)
		r.Post("/logout", adm.Logout)

		// Protected endpoints (admin role required)
		r.Group(func(r chi.Router) {
			r.Use(adm.RequireAuth)
			r.Get("/stats", adm.Stats)
			r.Get("/mailboxes", adm.ListMailboxes)
			r.Get("/mailboxes/{id}/emails", adm.ListMailboxEmails)
			r.Delete("/mailboxes/{id}", adm.PurgeMailbox)
			r.Post("/purge-expired", adm.PurgeExpired)
			r.Post("/vacuum", adm.Vacuum)
			r.Get("/logs", adm.Logs)
			r.Get("/config", adm.GetConfig)
			r.Post("/change-password", adm.ChangePassword)

			// User management
			r.Get("/users", adm.ListUsers)
			r.Post("/users", adm.CreateUser)
			r.Patch("/users/{id}", adm.UpdateUser)
			r.Delete("/users/{id}", adm.DeleteUser)

			// Custom domain management
			r.Get("/domains", adm.ListDomains)
			r.Post("/domains", adm.CreateDomain)
			r.Patch("/domains/{domain}", adm.UpdateDomain)
			r.Delete("/domains/{domain}", adm.DeleteDomain)
			r.Post("/domains/{domain}/verify", adm.VerifyDomainDNS)
			r.Post("/domains/{domain}/dkim", adm.GenerateDomainDKIM)
			r.Patch("/domains/{domain}/dkim", adm.ToggleDomainDKIM)

			// Invites, runtime access settings & global outbound SMTP / queue
			r.Get("/invites", adm.ListInvites)
			r.Post("/invites", adm.CreateInvite)
			r.Delete("/invites/{id}", adm.DeleteInvite)

			r.Get("/settings", adm.GetSettings)
			r.Patch("/settings", adm.UpdateSettings)
			r.Get("/spam", adm.GetSpamSettings)
			r.Put("/spam", adm.UpdateSpamSettings)
			r.Get("/storage/s3", adm.GetS3Status)
			r.Post("/storage/s3/test", adm.TestS3Connection)
			r.Get("/backups", adm.GetBackups)
			r.Put("/backups/settings", adm.UpdateBackupSettings)
			r.Post("/backups", adm.CreateBackupNow)
			r.Get("/backups/{filename}/download", adm.DownloadBackup)
			r.Delete("/backups/{filename}", adm.DeleteBackup)

			r.Get("/smtp-relay", adm.GetSMTPRelay)
			r.Put("/smtp-relay", adm.UpsertSMTPRelay)
			r.Post("/smtp-relay/test", adm.TestSMTPRelay)
			r.Get("/outbound-queue", adm.ListOutboundQueue)
			r.Post("/outbound-queue/{id}/retry", adm.RetryOutboundJob)
			r.Delete("/outbound-queue/{id}", adm.DeleteOutboundJob)
		})
	})

	// SPA fallback — serve embedded React build (catches /login, /admin/* etc.)
	r.Handle("/*", chimiddleware.Compress(5)(spaHandler(webFS)))

	return r
}

func spaHandler(webFS embed.FS) http.Handler {
	dist, err := fs.Sub(webFS, "web/dist")
	if err != nil {
		slog.Warn("api: embedded frontend not found; serving empty page", "error", err)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "Frontend not built. Run: make frontend", http.StatusServiceUnavailable)
		})
	}
	fileServer := http.FileServer(http.FS(dist))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := strings.TrimPrefix(r.URL.Path, "/")
		if path == "" {
			path = "index.html"
		}
		f, err := dist.Open(path)
		if err != nil {
			w.Header().Set("Cache-Control", "no-cache")
			r2 := r.Clone(r.Context())
			r2.URL.Path = "/"
			fileServer.ServeHTTP(w, r2)
			return
		}
		_ = f.Close()
		if strings.HasPrefix(path, "assets/") {
			w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		} else if path == "index.html" || path == "sw.js" || path == "registerSW.js" || path == "manifest.webmanifest" {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		fileServer.ServeHTTP(w, r)
	})
}

func securityHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		w.Header().Set("Permissions-Policy", "camera=(), geolocation=(), microphone=()")
		if !strings.Contains(r.URL.Path, "/attachments/") {
			w.Header().Set("X-Frame-Options", "DENY")
		}
		next.ServeHTTP(w, r)
	})
}

func corsMiddleware(allowedOrigins []string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if len(allowedOrigins) == 0 {
				w.Header().Set("Access-Control-Allow-Origin", "*")
			} else if origin != "" && netutil.IsOriginAllowed(r, allowedOrigins) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Vary", "Origin")
			}
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Accept, Authorization, Content-Type, X-Request-ID, X-API-Key")
			if r.Method == http.MethodOptions {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func requestLogger(ipResolver *netutil.IPResolver) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ww := chimiddleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(ww, r)
			dur := time.Since(start)

			route := routeLabel(r.URL.Path)
			statusStr := strconv.Itoa(ww.Status())

			metrics.HTTPRequests.WithLabelValues(r.Method, route, statusStr).Inc()
			metrics.HTTPDuration.WithLabelValues(r.Method, route).Observe(dur.Seconds())

			clientIP := r.RemoteAddr
			if ipResolver != nil {
				clientIP = ipResolver.ClientIP(r)
			}

			slog.Info("http",
				"method", r.Method,
				"path", r.URL.Path,
				"status", ww.Status(),
				"latency", dur.String(),
				"ip", clientIP,
			)
		})
	}
}

func routeLabel(path string) string {
	path = strings.TrimRight(path, "/")
	parts := strings.Split(path, "/")
	for i, p := range parts {
		if strings.Contains(p, "@") {
			parts[i] = ":addr"
		} else if isUUID(p) {
			parts[i] = ":id"
		}
	}
	result := strings.Join(parts, "/")
	if result == "" {
		return "/"
	}
	return result
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
