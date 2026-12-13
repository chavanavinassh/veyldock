package handler

import (
	"encoding/json"
	"net/http"

	"github.com/dml-labs/veyldock/internal/api/middleware"
	"github.com/dml-labs/veyldock/internal/auth"
	"github.com/dml-labs/veyldock/internal/backup"
	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/objstore"
	"github.com/dml-labs/veyldock/internal/outbound"
	"github.com/dml-labs/veyldock/internal/service"
	"github.com/dml-labs/veyldock/internal/storage"
)

// configResponse is the sanitised view of the runtime config — no secrets.
type configResponse struct {
	Version              string   `json:"version"`
	HTTPPort             int      `json:"httpPort"`
	SMTPPort             int      `json:"smtpPort"`
	SMTPDomain           string   `json:"smtpDomain"`
	Domains              []string `json:"domains"`
	SMTPMaxSizeMB        int64    `json:"smtpMaxSizeMB"`
	SMTPStartTLS         bool     `json:"smtpStartTLS"`
	MaxAttachmentSizeMB  int      `json:"maxAttachmentSizeMB"`
	MaxTotalAttachmentMB int      `json:"maxTotalAttachmentMB"`
	MaxBodyKB            int      `json:"maxBodyKB"`
	MaxEmailsPerMailbox  int      `json:"maxEmailsPerMailbox"`
	DatabaseDriver       string   `json:"dbDriver"`
	DatabasePath         string   `json:"databasePath"`
	MailboxTTL           string   `json:"mailboxTTL"`
	LogLevel             string   `json:"logLevel"`
	AccessMode           string   `json:"accessMode"`
	SignupMode           string   `json:"signupMode"`
	AllowPermanent       bool     `json:"allowPermanent"`
	AdminEnabled         bool     `json:"adminEnabled"`
	APIKeyEnabled        bool     `json:"apiKeyEnabled"`
	RedisEnabled         bool     `json:"redisEnabled"`
	S3Enabled            bool     `json:"s3Enabled"`
	BackupEnabled        bool     `json:"backupEnabled"`
	OutboundEnabled      bool     `json:"outboundEnabled"`
	IMAPEnabled          bool     `json:"imapEnabled"`
	IMAPPort             int      `json:"imapPort"`
	POP3Enabled          bool     `json:"pop3Enabled"`
	POP3Port             int      `json:"pop3Port"`
	SubmissionEnabled    bool     `json:"submissionEnabled"`
	SubmissionPort       int      `json:"submissionPort"`
	SubmissionsEnabled   bool     `json:"submissionsEnabled"`
	SubmissionsPort      int      `json:"submissionsPort"`
	MailBridgeTLS        bool     `json:"mailBridgeTls"`
}

// Config returns an HTTP handler that serves a live sanitised view of the runtime
// configuration (reflecting runtime domain & access-mode changes).
func Config(cfg *config.Config, domainSvc *service.DomainService, authMgr *auth.Manager, outSvc *outbound.Service, s3 *objstore.Client, backupMgr *backup.Manager) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		domains := domainSvc.EnabledNames()
		defaultDomain := domainSvc.DefaultDomain()

		su, hasUser := middleware.SessionUserFromContext(r.Context())
		outboundEnabled := false
		if outSvc != nil {
			if hasUser {
				relay, _, _ := outSvc.ResolveRelay(r.Context(), su.ID)
				outboundEnabled = relay != nil
			} else if middleware.HasAPIKeyFromContext(r.Context()) {
				relay, _, _ := outSvc.ResolveRelay(r.Context(), "")
				outboundEnabled = relay != nil
			}
		}

		// If an authenticated user is restricted to specific domains, filter choices for their UI.
		if hasUser && len(su.AllowedDomains) > 0 {
			filtered := make([]string, 0, len(domains))
			for _, d := range domains {
				if su.CanUseDomain(d) {
					filtered = append(filtered, d)
				}
			}
			if len(filtered) > 0 {
				domains = filtered
				defaultDomain = filtered[0]
			}
		}

		dsn := cfg.EffectiveDatabaseDSN()
		dbDialect, _ := storage.DetectDialect(cfg.DatabaseDriver, dsn)
		if dbDialect == "" {
			dbDialect = storage.DialectSQLite
		}

		resp := configResponse{
			Version:              AppVersion,
			HTTPPort:             cfg.HTTPPort,
			SMTPPort:             cfg.SMTPPort,
			SMTPDomain:           defaultDomain,
			Domains:              domains,
			SMTPMaxSizeMB:        cfg.SMTPMaxSize / (1024 * 1024),
			SMTPStartTLS:         cfg.SMTPStartTLS,
			MaxAttachmentSizeMB:  cfg.MaxAttachmentSizeMB,
			MaxTotalAttachmentMB: cfg.MaxTotalAttachmentMB,
			MaxBodyKB:            cfg.MaxBodyKB,
			MaxEmailsPerMailbox:  cfg.MaxEmailsPerMailbox,
			DatabaseDriver:       string(dbDialect),
			DatabasePath:         storage.RedactDSN(dsn),
			MailboxTTL:           cfg.MailboxTTL.String(),
			LogLevel:             cfg.LogLevel.String(),
			AccessMode:           authMgr.AccessMode(r.Context()),
			SignupMode:           authMgr.SignupMode(r.Context()),
			AllowPermanent:       authMgr.AllowPermanent(r.Context()),
			AdminEnabled:         !authMgr.NeedsSetup(r.Context()),
			APIKeyEnabled:        cfg.APIKey != "",
			RedisEnabled:         cfg.RedisURL != "",
			S3Enabled:            s3 != nil && s3.Enabled(),
			BackupEnabled:        backupMgr != nil && backupMgr.GetSettings().Schedule != "off",
			OutboundEnabled:      outboundEnabled,
			IMAPEnabled:          cfg.IMAPEnabled,
			IMAPPort:             cfg.IMAPPort,
			POP3Enabled:          cfg.POP3Enabled,
			POP3Port:             cfg.POP3Port,
			SubmissionEnabled:    cfg.SubmissionEnabled,
			SubmissionPort:       cfg.SubmissionPort,
			SubmissionsEnabled:   cfg.SubmissionsEnabled,
			SubmissionsPort:      cfg.SubmissionsPort,
			MailBridgeTLS:        cfg.MailBridgeTLS,
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(resp)
	}
}
