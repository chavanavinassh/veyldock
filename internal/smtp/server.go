package smtp

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	gosmtp "github.com/emersion/go-smtp"

	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/metrics"
	"github.com/dml-labs/veyldock/internal/outbound"
	"github.com/dml-labs/veyldock/internal/service"
	"github.com/dml-labs/veyldock/internal/spam"
	"github.com/dml-labs/veyldock/internal/ws"
)

// Backend implements gosmtp.Backend — one instance per running server.
type Backend struct {
	domains             *service.DomainService
	mailboxes           domain.MailboxRepository
	emails              domain.EmailRepository
	hub                 *ws.Hub
	outbound            *outbound.Service
	privacy             *service.PrivacyService
	spamFilter          *spam.Filter
	ctx                 context.Context
	defaultTTL          time.Duration
	maxEmailsPerMailbox int
	startTLS            bool

	// MIME-level limits (populated from config).
	maxAttachmentBytes      int64
	maxTotalAttachmentBytes int64
	maxBodyBytes            int64
}

// NewSession creates a fresh session for each incoming SMTP connection.
func (b *Backend) NewSession(conn *gosmtp.Conn) (gosmtp.Session, error) {
	tlsLabel := "plain"
	if b.startTLS {
		tlsLabel = "starttls"
	}
	metrics.SMTPConnections.WithLabelValues(tlsLabel).Inc()
	var remoteAddr, heloHost string
	if conn != nil {
		heloHost = conn.Hostname()
		if nc := conn.Conn(); nc != nil && nc.RemoteAddr() != nil {
			remoteAddr = nc.RemoteAddr().String()
		}
	}
	return &session{
		backend:    b,
		remoteAddr: remoteAddr,
		heloHost:   heloHost,
	}, nil
}

// Server wraps the go-smtp server with VeylDock configuration.
type Server struct {
	inner   *gosmtp.Server
	backend *Backend
}

// SetOutbound attaches an optional outbound service to handle auto-forwarding
// and mobile/webhook alerts when incoming mail is saved.
func (s *Server) SetOutbound(svc *outbound.Service) {
	if s.backend != nil {
		s.backend.outbound = svc
	}
}

// SetPrivacy attaches the personal sender blocklist and email-rule evaluator.
func (s *Server) SetPrivacy(p *service.PrivacyService) {
	if s.backend != nil {
		s.backend.privacy = p
	}
}

// SetSpamFilter attaches the inbound rate-limit, RBL, and Rspamd spam filter.
func (s *Server) SetSpamFilter(f *spam.Filter) {
	if s.backend != nil {
		s.backend.spamFilter = f
	}
}

// NewServer builds and configures the SMTP server.
// When cfg.SMTPStartTLS is true, STARTTLS is advertised. A self-signed
// certificate is generated automatically unless cfg.TLSCertFile/TLSKeyFile
// are provided.
func NewServer(
	cfg *config.Config,
	domains *service.DomainService,
	mailboxes domain.MailboxRepository,
	emails domain.EmailRepository,
	hub *ws.Hub,
) *Server {
	backend := &Backend{
		domains:                 domains,
		mailboxes:               mailboxes,
		emails:                  emails,
		hub:                     hub,
		ctx:                     context.Background(),
		defaultTTL:              cfg.MailboxTTL,
		maxEmailsPerMailbox:     cfg.MaxEmailsPerMailbox,
		startTLS:                cfg.SMTPStartTLS,
		maxAttachmentBytes:      cfg.MaxAttachmentBytes(),
		maxTotalAttachmentBytes: cfg.MaxTotalAttachmentBytes(),
		maxBodyBytes:            cfg.MaxBodyBytes(),
	}

	s := gosmtp.NewServer(backend)
	s.Addr = fmt.Sprintf(":%d", cfg.SMTPPort)
	s.Domain = domains.DefaultDomain()
	s.WriteTimeout = 30 * time.Second
	s.ReadTimeout = 30 * time.Second
	s.MaxMessageBytes = cfg.SMTPMaxSize
	s.MaxRecipients = 50

	// STARTTLS — load or generate TLS config when enabled.
	if cfg.SMTPStartTLS {
		tlsCfg, err := LoadTLSConfig(cfg.TLSCertFile, cfg.TLSKeyFile, domains.DefaultDomain())
		if err != nil {
			slog.Warn("smtp: STARTTLS requested but TLS setup failed — falling back to plain",
				"error", err,
			)
			s.AllowInsecureAuth = true
			backend.startTLS = false
		} else {
			s.TLSConfig = tlsCfg
			s.AllowInsecureAuth = false
			certMode := "self-signed"
			if cfg.TLSCertFile != "" {
				certMode = cfg.TLSCertFile
			}
			slog.Info("smtp: STARTTLS enabled", "cert", certMode)
		}
	} else {
		s.AllowInsecureAuth = true
	}

	slog.Info("smtp: server configured",
		"domains", domains.EnabledNames(),
		"addr", s.Addr,
		"maxMsgMB", cfg.SMTPMaxSize/(1024*1024),
		"maxAttachMB", cfg.MaxAttachmentSizeMB,
		"maxTotalAttachMB", cfg.MaxTotalAttachmentMB,
		"maxEmailsPerMailbox", cfg.MaxEmailsPerMailbox,
		"starttls", cfg.SMTPStartTLS,
	)

	return &Server{inner: s, backend: backend}
}

// ListenAndServe starts the SMTP server (blocks).
func (s *Server) ListenAndServe() error {
	return s.inner.ListenAndServe()
}

// Close shuts down the SMTP server.
func (s *Server) Close() error {
	return s.inner.Close()
}
