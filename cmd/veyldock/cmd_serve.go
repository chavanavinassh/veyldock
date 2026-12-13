package main

import (
	"context"
	"crypto/tls"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	veyldock "github.com/dml-labs/veyldock"
	"github.com/dml-labs/veyldock/internal/api"
	"github.com/dml-labs/veyldock/internal/api/handler"
	"github.com/dml-labs/veyldock/internal/auth"
	"github.com/dml-labs/veyldock/internal/backup"
	"github.com/dml-labs/veyldock/internal/cache"
	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/logbuf"
	"github.com/dml-labs/veyldock/internal/mailbridge"
	"github.com/dml-labs/veyldock/internal/metrics"
	"github.com/dml-labs/veyldock/internal/netutil"
	"github.com/dml-labs/veyldock/internal/objstore"
	"github.com/dml-labs/veyldock/internal/outbound"
	"github.com/dml-labs/veyldock/internal/service"
	"github.com/dml-labs/veyldock/internal/smtp"
	"github.com/dml-labs/veyldock/internal/spam"
	"github.com/dml-labs/veyldock/internal/storage"
	"github.com/dml-labs/veyldock/internal/ws"
	"github.com/joho/godotenv"
)

func runServe(args []string) {
	handler.AppVersion = version

	fs := flag.NewFlagSet("serve", flag.ExitOnError)

	var debugFlag bool
	var verboseFlag bool
	var configFile string
	fs.BoolVar(&debugFlag, "debug", false, "Enable debug-level logging (overrides LOG_LEVEL)")
	fs.BoolVar(&verboseFlag, "verbose", false, "Enable verbose/debug logging (alias for --debug)")
	fs.StringVar(&configFile, "config", "", "Path to a .env config file (default: .env in CWD)")

	fs.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: veyldock serve [flags]")
		fmt.Fprintln(os.Stderr, "\nFlags:")
		fs.PrintDefaults()
		fmt.Fprintln(os.Stderr, "\nEnvironment variables:")
		fmt.Fprintln(os.Stderr, "  PORT              HTTP port (default 8080)")
		fmt.Fprintln(os.Stderr, "  SMTP_PORT         SMTP port (default 2525)")
		fmt.Fprintln(os.Stderr, "  VEYLDOCK_DOMAIN    Primary email domain (default localhost)")
		fmt.Fprintln(os.Stderr, "  VEYLDOCK_DOMAINS   Comma-separated additional email domains")
		fmt.Fprintln(os.Stderr, "  ACCESS_MODE       public | private (default public)")
		fmt.Fprintln(os.Stderr, "  DATABASE_DRIVER   auto | sqlite | postgres | mysql (default auto)")
		fmt.Fprintln(os.Stderr, "  DATABASE_URL      PostgreSQL/MySQL DSN URI (overrides DATABASE_PATH)")
		fmt.Fprintln(os.Stderr, "  DATABASE_PATH     SQLite path or fallback DSN (default ./data/veyldock.db)")
		fmt.Fprintln(os.Stderr, "  MAILBOX_TTL       Mailbox lifetime (default 24h)")
		fmt.Fprintln(os.Stderr, "  SMTP_STARTTLS     Enable STARTTLS: true/false (default false)")
		fmt.Fprintln(os.Stderr, "  TLS_CERT_FILE     PEM cert for STARTTLS (auto-generated if unset)")
		fmt.Fprintln(os.Stderr, "  TLS_KEY_FILE      PEM key for STARTTLS")
		fmt.Fprintln(os.Stderr, "  TRUSTED_PROXIES   Comma-separated proxy IPs/CIDRs")
		fmt.Fprintln(os.Stderr, "  REDIS_URL         Optional Redis cache URL")
		fmt.Fprintln(os.Stderr, "  LOG_LEVEL         debug|info|warn|error (default info)")
		fmt.Fprintln(os.Stderr, "  ADMIN_PASSWORD    Override DB-managed admin password (Docker/CI deployments)")
		fmt.Fprintln(os.Stderr, "\nSee: https://github.com/dml-labs/veyldock/blob/main/docs/configuration.md")
	}
	_ = fs.Parse(args)

	if configFile != "" {
		if err := os.Setenv("GODOTENV_PATH", configFile); err == nil {
			_ = loadEnvFile(configFile)
		}
	}
	if debugFlag || verboseFlag {
		_ = os.Setenv("LOG_LEVEL", "debug")
	}

	cfg := config.Load()

	ring := logbuf.New(500)
	logger := slog.New(logbuf.NewHandler(ring, slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{
		Level: cfg.LogLevel,
	})))
	slog.SetDefault(logger)

	ctx := context.Background()

	// Database (SQLite, PostgreSQL, or MySQL)
	dsn := cfg.EffectiveDatabaseDSN()
	db, err := storage.OpenWithOptions(storage.OpenOptions{
		Driver: cfg.DatabaseDriver,
		DSN:    dsn,
	})
	if err != nil {
		slog.Error("failed to open database", "error", err)
		os.Exit(1)
	}
	defer db.Close()
	slog.Info("database ready", "driver", string(db.Dialect()), "target", storage.RedactDSN(dsn))

	// Optional Redis cache wrapped around mailbox repository
	redisCache := cache.New(cfg.RedisURL)
	if redisCache.Enabled() {
		defer redisCache.Close()
		slog.Info("redis cache enabled")
	}
	mailboxRepo := cache.WrapMailboxRepo(db.Mailboxes, redisCache)

	// Trusted proxy IP resolver
	ipResolver := netutil.NewIPResolver(cfg.TrustedProxies)

	// Domain service (syncs env domains + DB domains)
	domainSvc, err := service.NewDomainService(ctx, cfg, db.Domains)
	if err != nil {
		slog.Error("failed to initialize domains", "error", err)
		os.Exit(1)
	}

	// Auth & user session manager
	authMgr, err := auth.NewManager(ctx, cfg, db.Users, db.Settings, ipResolver)
	if err != nil {
		slog.Error("failed to initialize auth", "error", err)
		os.Exit(1)
	}
	db.SetSealSecret(authMgr.Secret())

	outboundSvc := outbound.NewService(db.Relays, db.Forwarding, db.Notifications, db.Emails, domainSvc)
	outboundSvc.SetQueue(db.Queue, mailboxRepo, cfg.SMTPHeloHost)
	privacySvc := service.NewPrivacyService(db.Privacy)

	// Optional S3 attachment offloading (S3 / MinIO / Cloudflare R2)
	s3Client := objstore.New(objstore.Config{
		Enabled:   cfg.S3Enabled,
		Endpoint:  cfg.S3Endpoint,
		Region:    cfg.S3Region,
		Bucket:    cfg.S3Bucket,
		AccessKey: cfg.S3AccessKey,
		SecretKey: cfg.S3SecretKey,
		Prefix:    cfg.S3Prefix,
		PathStyle: cfg.S3PathStyle,
	})
	if s3Client.Enabled() {
		db.SetAttachmentObjectStore(s3Client)
		slog.Info("objstore: S3 attachment offloading enabled", "bucket", cfg.S3Bucket, "prefix", cfg.S3Prefix)
	}

	// Inbound SMTP abuse & spam filtering (rate limits, RBL, optional Rspamd)
	spamFilter := spam.NewFilter(ctx, cfg, db.Settings)

	workerCtx, stopWorker := context.WithCancel(context.Background())
	defer stopWorker()
	outboundSvc.StartWorker(workerCtx)

	// Automated database backup scheduler
	backupMgr := backup.NewManager(ctx, cfg, db, s3Client)
	backupMgr.StartScheduler(workerCtx)

	slog.Info("VeylDock starting",
		"version", cfg.AppVersion,
		"domains", domainSvc.EnabledNames(),
		"access_mode", authMgr.AccessMode(ctx),
		"http_port", cfg.HTTPPort,
		"smtp_port", cfg.SMTPPort,
	)

	if authMgr.NeedsSetup(ctx) {
		slog.Warn("first-run admin setup required", "setup_url", fmt.Sprintf("http://localhost:%d/admin/setup", cfg.HTTPPort))
		authMgr.PrintSetupBanner()
	}

	// WebSocket hub
	hub := ws.NewHub()
	outboundSvc.SetHub(hub)

	// SMTP server
	smtpSrv := smtp.NewServer(cfg, domainSvc, mailboxRepo, db.Emails, hub)
	smtpSrv.SetOutbound(outboundSvc)
	smtpSrv.SetPrivacy(privacySvc)
	smtpSrv.SetSpamFilter(spamFilter)
	go func() {
		slog.Info("smtp: listening", "port", cfg.SMTPPort)
		if err := smtpSrv.ListenAndServe(); err != nil {
			slog.Error("smtp server stopped", "error", err)
		}
	}()

	// Optional IMAP / POP3 / Authenticated SMTP Submission bridge servers
	var (
		imapSrv        *mailbridge.IMAPServer
		pop3Srv        *mailbridge.POP3Server
		submissionSrv  *mailbridge.SubmissionServer
		submissionsSrv *mailbridge.SubmissionServer
	)
	if cfg.IMAPEnabled || cfg.POP3Enabled || cfg.SubmissionEnabled || cfg.SubmissionsEnabled {
		var bridgeTLS *tls.Config
		if cfg.MailBridgeTLS || cfg.SubmissionEnabled || cfg.SubmissionsEnabled {
			if tcfg, tlsErr := smtp.LoadTLSConfig(cfg.TLSCertFile, cfg.TLSKeyFile, domainSvc.DefaultDomain()); tlsErr != nil {
				slog.Warn("mailbridge: TLS requested but setup failed — serving plain only", "error", tlsErr)
			} else {
				bridgeTLS = tcfg
			}
		}
		mbBackend := &mailbridge.Backend{
			Users:        db.Users,
			Mailboxes:    mailboxRepo,
			Emails:       db.Emails,
			AppPasswords: db.AppPasswords,
			TLSConfig:    bridgeTLS,
			Domain:       domainSvc.DefaultDomain(),
		}
		if cfg.IMAPEnabled {
			imapAddr := fmt.Sprintf(":%d", cfg.IMAPPort)
			imapSrv = mailbridge.NewIMAPServer(imapAddr, mbBackend)
			go func() {
				slog.Info("imap: listening", "addr", imapAddr, "starttls", bridgeTLS != nil)
				if err := imapSrv.ListenAndServe(); err != nil {
					slog.Error("imap server stopped", "error", err)
				}
			}()
		}
		if cfg.POP3Enabled {
			pop3Addr := fmt.Sprintf(":%d", cfg.POP3Port)
			pop3Srv = mailbridge.NewPOP3Server(pop3Addr, mbBackend)
			go func() {
				slog.Info("pop3: listening", "addr", pop3Addr, "stls", bridgeTLS != nil)
				if err := pop3Srv.ListenAndServe(); err != nil {
					slog.Error("pop3 server stopped", "error", err)
				}
			}()
		}
		if cfg.SubmissionEnabled {
			subAddr := fmt.Sprintf(":%d", cfg.SubmissionPort)
			submissionSrv = mailbridge.NewSubmissionServer(subAddr, mbBackend, outboundSvc, domainSvc, cfg.SMTPMaxSize, false)
			go func() {
				slog.Info("submission: listening", "addr", subAddr, "starttls", bridgeTLS != nil)
				if err := submissionSrv.ListenAndServe(); err != nil {
					slog.Error("submission server stopped", "error", err)
				}
			}()
		}
		if cfg.SubmissionsEnabled && bridgeTLS != nil {
			subsAddr := fmt.Sprintf(":%d", cfg.SubmissionsPort)
			submissionsSrv = mailbridge.NewSubmissionServer(subsAddr, mbBackend, outboundSvc, domainSvc, cfg.SMTPMaxSize, true)
			go func() {
				slog.Info("submissions: listening", "addr", subsAddr, "tls", true)
				if err := submissionsSrv.ListenAndServe(); err != nil {
					slog.Error("submissions server stopped", "error", err)
				}
			}()
		}
	}

	// Expired mailbox & auto-expiring email cleanup
	go cleanupLoop(mailboxRepo, db.Emails)

	// HTTP server with embedded frontend
	router := api.NewRouter(
		cfg, db, mailboxRepo, db.Emails, db.Users, domainSvc, authMgr, hub, veyldock.WebFS, ring, ipResolver, outboundSvc, s3Client, spamFilter, backupMgr,
	)
	addr := fmt.Sprintf(":%d", cfg.HTTPPort)
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      5 * time.Minute,
		IdleTimeout:       60 * time.Second,
	}

	go func() {
		slog.Info("http: listening", "addr", addr)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			slog.Error("http server stopped", "error", err)
			os.Exit(1)
		}
	}()

	// Graceful shutdown
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	slog.Info("shutting down...")
	shutCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	stopWorker()
	if err := httpSrv.Shutdown(shutCtx); err != nil {
		slog.Error("http shutdown error", "error", err)
	}
	if submissionSrv != nil {
		_ = submissionSrv.Close()
	}
	if submissionsSrv != nil {
		_ = submissionsSrv.Close()
	}
	if imapSrv != nil {
		_ = imapSrv.Close()
	}
	if pop3Srv != nil {
		_ = pop3Srv.Close()
	}
	_ = smtpSrv.Close()
	slog.Info("VeylDock stopped")
}

func loadEnvFile(path string) error {
	return godotenv.Overload(path)
}

func cleanupLoop(mailboxes domain.MailboxRepository, emails domain.EmailRepository) {
	t := time.NewTicker(1 * time.Minute)
	defer t.Stop()
	ticks := 0
	for range t.C {
		ticks++
		if emails != nil {
			if n, err := emails.DeleteAutoExpired(context.Background()); err != nil {
				slog.Error("cleanup: delete auto-expired emails", "error", err)
			} else if n > 0 {
				slog.Info("cleanup: auto-deleted expired emails", "count", n)
			}
		}
		if ticks%15 != 0 {
			continue
		}
		if emails != nil {
			if n, err := emails.DeleteOldTrashed(context.Background(), 30*24*time.Hour); err != nil {
				slog.Error("cleanup: purge old trash", "error", err)
			} else if n > 0 {
				slog.Info("cleanup: purged 30d+ trashed emails", "count", n)
			}
		}
		n, err := mailboxes.DeleteExpired(context.Background())
		if err != nil {
			slog.Error("cleanup: delete expired mailboxes", "error", err)
			continue
		}
		if n > 0 {
			metrics.MailboxesDeleted.WithLabelValues("all", "purge").Add(float64(n))
			slog.Info("cleanup: removed expired mailboxes", "count", n)
		}
	}
}
