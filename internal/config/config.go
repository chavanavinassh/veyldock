// Package config handles all application configuration loaded from
// environment variables, optional .env files, and an optional veyldock.yaml.
package config

import (
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/joho/godotenv"
	"gopkg.in/yaml.v3"
)

// DefaultReservedNames is the default set of local-parts blocked for public creation.
var DefaultReservedNames = []string{
	"admin", "administrator", "postmaster", "abuse", "hostmaster",
	"webmaster", "root", "security", "support", "noreply",
	"no-reply", "mailer-daemon", "info", "contact",
}

// Config holds the complete runtime configuration for VeylDock.
type Config struct {
	// HTTP server
	HTTPPort       int
	TrustedProxies []string
	AllowedOrigins []string

	// SMTP server
	SMTPPort     int
	SMTPDomain   string   // primary/default domain
	SMTPDomains  []string // all env-configured domains (always includes SMTPDomain)
	SMTPMaxSize  int64    // total raw message size cap (SMTP protocol level)
	SMTPHeloHost string   // EHLO hostname advertised for outbound Direct MX & Submission

	// SMTP TLS / STARTTLS
	SMTPStartTLS bool
	TLSCertFile  string
	TLSKeyFile   string

	// Optional IMAP / POP3 / SMTP Submission Mail Client Bridge
	IMAPEnabled        bool
	IMAPPort           int
	POP3Enabled        bool
	POP3Port           int
	SubmissionEnabled  bool
	SubmissionPort     int
	SubmissionsEnabled bool
	SubmissionsPort    int
	MailBridgeTLS      bool

	// MIME / attachment limits (parser level, enforced after SMTP accept)
	MaxAttachmentSizeMB  int // per-attachment cap; 0 = use SMTPMaxSize as fallback
	MaxTotalAttachmentMB int // total accumulated attachment cap; 0 = unlimited
	MaxBodyKB            int // plain-text + HTML body cap (KB); 0 = unlimited

	// Database
	DatabaseDriver string // "", "auto", "sqlite", "postgres", "mysql"
	DatabaseURL    string // optional connection URI / DSN (overrides DatabasePath when set)
	DatabasePath   string // SQLite path or fallback DSN

	// Mailbox lifecycle & quotas
	MailboxTTL          time.Duration
	MaxEmailsPerMailbox int
	ReservedNames       []string

	// Access & User management
	AccessMode       string // initial access mode if not yet saved in DB ("public" or "private")
	SignupMode       string // initial signup policy ("disabled", "invite", "open")
	PublicBaseURL    string // optional canonical base URL for password reset & invite links (e.g. https://mail.example.com)
	DefaultUserQuota int    // default max active mailboxes for newly created users (0 = unlimited)
	SessionSecret    string // HMAC key for session cookies; persisted in DB if unset
	AdminSetupToken  string // optional pre-set bootstrap token for first-run admin setup

	// S3 / Object Storage (optional attachment offloading + backups)
	S3Enabled   bool
	S3Endpoint  string
	S3Region    string
	S3Bucket    string
	S3AccessKey string
	S3SecretKey string
	S3Prefix    string
	S3PathStyle bool

	// Inbound Spam & Abuse Protection
	SMTPRateLimitPerMin int      // max inbound SMTP messages per IP per minute (0 = unlimited)
	SpamRBLServers      []string // DNSBL hostnames (e.g. zen.spamhaus.org)
	SpamRBLMode         string   // "off" | "tag" | "reject"
	RspamdURL           string   // optional Rspamd controller base URL (e.g. http://rspamd:11333)
	RspamdPassword      string
	RspamdRejectScore   float64 // score >= threshold rejects (default 15.0)

	// Scheduled Backups
	BackupDir      string
	BackupSchedule string // "off" | "hourly" | "daily" | "weekly"
	BackupKeepLast int
	BackupUploadS3 bool

	// Cache (Redis/Upstash — optional)
	RedisURL string

	// Logging
	LogLevel slog.Level

	// App metadata
	AppVersion string

	// Admin panel — password is stored as a bcrypt hash in the DB (users/settings).
	// ADMIN_PASSWORD env var overrides the DB hash (for Docker/CI deployments).
	// When neither is set, the browser first-run wizard handles initial setup.
	AdminPassword string // ADMIN_PASSWORD env var only; never loaded from veyldock.yaml

	// API key (optional) — if set, X-API-Key header is required on /api/v1/* endpoints.
	APIKey string // API_KEY env var; empty = no authentication required
}

// MaxAttachmentBytes returns the per-attachment byte limit.
// Falls back to SMTPMaxSize when not explicitly configured.
func (c *Config) MaxAttachmentBytes() int64 {
	if c.MaxAttachmentSizeMB > 0 {
		return int64(c.MaxAttachmentSizeMB) * 1024 * 1024
	}
	return c.SMTPMaxSize
}

// MaxTotalAttachmentBytes returns the total-attachment byte limit, or 0 for unlimited.
func (c *Config) MaxTotalAttachmentBytes() int64 {
	if c.MaxTotalAttachmentMB > 0 {
		return int64(c.MaxTotalAttachmentMB) * 1024 * 1024
	}
	return 0
}

// MaxBodyBytes returns the body byte limit, or 0 for unlimited.
func (c *Config) MaxBodyBytes() int64 {
	if c.MaxBodyKB > 0 {
		return int64(c.MaxBodyKB) * 1024
	}
	return 0
}

// fileConfig is the YAML schema for veyldock.yaml.
// Any field set here acts as a fallback when the corresponding env var is absent.
// Environment variables always take priority over the file.
type fileConfig struct {
	Domain               string   `yaml:"domain"`
	Domains              []string `yaml:"domains"`
	HTTPPort             int      `yaml:"http_port"`
	SMTPPort             int      `yaml:"smtp_port"`
	SMTPHeloHost         string   `yaml:"smtp_helo_host"`
	IMAPEnabled          *bool    `yaml:"imap_enabled"`
	IMAPPort             int      `yaml:"imap_port"`
	POP3Enabled          *bool    `yaml:"pop3_enabled"`
	POP3Port             int      `yaml:"pop3_port"`
	SubmissionEnabled    *bool    `yaml:"submission_enabled"`
	SubmissionPort       int      `yaml:"submission_port"`
	SubmissionsEnabled   *bool    `yaml:"submissions_enabled"`
	SubmissionsPort      int      `yaml:"submissions_port"`
	MailBridgeTLS        *bool    `yaml:"mailbridge_tls"`
	SMTPMaxSizeMB        int      `yaml:"smtp_max_size_mb"`
	SMTPStartTLS         *bool    `yaml:"smtp_starttls"`
	TLSCertFile          string   `yaml:"tls_cert_file"`
	TLSKeyFile           string   `yaml:"tls_key_file"`
	MaxAttachmentSizeMB  int      `yaml:"max_attachment_size_mb"`
	MaxTotalAttachmentMB int      `yaml:"max_total_attachment_mb"`
	MaxBodyKB            int      `yaml:"max_body_kb"`
	DatabaseDriver       string   `yaml:"database_driver"`
	DatabaseURL          string   `yaml:"database_url"`
	DatabasePath         string   `yaml:"database_path"`
	MailboxTTL           string   `yaml:"mailbox_ttl"`
	MaxEmailsPerMailbox  int      `yaml:"max_emails_per_mailbox"`
	ReservedNames        []string `yaml:"reserved_names"`
	AccessMode           string   `yaml:"access_mode"`
	SignupMode           string   `yaml:"signup_mode"`
	PublicBaseURL        string   `yaml:"public_base_url"`
	DefaultUserQuota     int      `yaml:"default_user_quota"`
	SessionSecret        string   `yaml:"session_secret"`
	S3Enabled            *bool    `yaml:"s3_enabled"`
	S3Endpoint           string   `yaml:"s3_endpoint"`
	S3Region             string   `yaml:"s3_region"`
	S3Bucket             string   `yaml:"s3_bucket"`
	S3AccessKey          string   `yaml:"s3_access_key"`
	S3SecretKey          string   `yaml:"s3_secret_key"`
	S3Prefix             string   `yaml:"s3_prefix"`
	S3PathStyle          *bool    `yaml:"s3_path_style"`
	SMTPRateLimitPerMin  int      `yaml:"smtp_rate_limit_per_min"`
	SpamRBLServers       []string `yaml:"spam_rbl_servers"`
	SpamRBLMode          string   `yaml:"spam_rbl_mode"`
	RspamdURL            string   `yaml:"rspamd_url"`
	RspamdPassword       string   `yaml:"rspamd_password"`
	BackupDir            string   `yaml:"backup_dir"`
	BackupSchedule       string   `yaml:"backup_schedule"`
	BackupKeepLast       int      `yaml:"backup_keep_last"`
	BackupUploadS3       *bool    `yaml:"backup_upload_s3"`
	TrustedProxies       []string `yaml:"trusted_proxies"`
	AllowedOrigins       []string `yaml:"allowed_origins"`
	RedisURL             string   `yaml:"redis_url"`
	LogLevel             string   `yaml:"log_level"`
	APIKey               string   `yaml:"api_key"`
}

// loadYAML reads veyldock.yaml (or the path in VEYLDOCK_CONFIG) and sets
// environment variables for any keys that are not already set. This makes
// env vars always win over the file while keeping the file as a convenient
// alternative to a long list of exports.
func loadYAML() {
	path := os.Getenv("VEYLDOCK_CONFIG")
	if path == "" {
		path = "veyldock.yaml"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return // file absent or unreadable — silently skip
	}
	var fc fileConfig
	if err := yaml.Unmarshal(data, &fc); err != nil {
		return // invalid YAML — silently skip
	}
	setIfAbsent("VEYLDOCK_DOMAIN", fc.Domain)
	if len(fc.Domains) > 0 {
		setIfAbsent("VEYLDOCK_DOMAINS", strings.Join(fc.Domains, ","))
	}
	setIfAbsentInt("PORT", fc.HTTPPort)
	setIfAbsentInt("SMTP_PORT", fc.SMTPPort)
	setIfAbsent("SMTP_HELO_HOST", fc.SMTPHeloHost)
	if fc.IMAPEnabled != nil {
		if *fc.IMAPEnabled {
			setIfAbsent("IMAP_ENABLED", "true")
		} else {
			setIfAbsent("IMAP_ENABLED", "false")
		}
	}
	setIfAbsentInt("IMAP_PORT", fc.IMAPPort)
	if fc.POP3Enabled != nil {
		if *fc.POP3Enabled {
			setIfAbsent("POP3_ENABLED", "true")
		} else {
			setIfAbsent("POP3_ENABLED", "false")
		}
	}
	setIfAbsentInt("POP3_PORT", fc.POP3Port)
	if fc.SubmissionEnabled != nil {
		if *fc.SubmissionEnabled {
			setIfAbsent("SUBMISSION_ENABLED", "true")
		} else {
			setIfAbsent("SUBMISSION_ENABLED", "false")
		}
	}
	setIfAbsentInt("SUBMISSION_PORT", fc.SubmissionPort)
	if fc.SubmissionsEnabled != nil {
		if *fc.SubmissionsEnabled {
			setIfAbsent("SUBMISSIONS_ENABLED", "true")
		} else {
			setIfAbsent("SUBMISSIONS_ENABLED", "false")
		}
	}
	setIfAbsentInt("SUBMISSIONS_PORT", fc.SubmissionsPort)
	if fc.MailBridgeTLS != nil {
		if *fc.MailBridgeTLS {
			setIfAbsent("MAILBRIDGE_TLS", "true")
		} else {
			setIfAbsent("MAILBRIDGE_TLS", "false")
		}
	}
	setIfAbsentInt("SMTP_MAX_SIZE_MB", fc.SMTPMaxSizeMB)
	if fc.SMTPStartTLS != nil {
		if *fc.SMTPStartTLS {
			setIfAbsent("SMTP_STARTTLS", "true")
		} else {
			setIfAbsent("SMTP_STARTTLS", "false")
		}
	}
	setIfAbsent("TLS_CERT_FILE", fc.TLSCertFile)
	setIfAbsent("TLS_KEY_FILE", fc.TLSKeyFile)
	setIfAbsentInt("MAX_ATTACHMENT_SIZE_MB", fc.MaxAttachmentSizeMB)
	setIfAbsentInt("MAX_TOTAL_ATTACHMENT_MB", fc.MaxTotalAttachmentMB)
	setIfAbsentInt("MAX_BODY_KB", fc.MaxBodyKB)
	setIfAbsent("DATABASE_DRIVER", fc.DatabaseDriver)
	setIfAbsent("DATABASE_URL", fc.DatabaseURL)
	setIfAbsent("DATABASE_PATH", fc.DatabasePath)
	setIfAbsent("MAILBOX_TTL", fc.MailboxTTL)
	setIfAbsentInt("MAX_EMAILS_PER_MAILBOX", fc.MaxEmailsPerMailbox)
	if len(fc.ReservedNames) > 0 {
		setIfAbsent("RESERVED_NAMES", strings.Join(fc.ReservedNames, ","))
	}
	setIfAbsent("ACCESS_MODE", fc.AccessMode)
	setIfAbsent("SIGNUP_MODE", fc.SignupMode)
	setIfAbsent("PUBLIC_BASE_URL", fc.PublicBaseURL)
	setIfAbsentInt("DEFAULT_USER_QUOTA", fc.DefaultUserQuota)
	setIfAbsent("SESSION_SECRET", fc.SessionSecret)
	if fc.S3Enabled != nil {
		if *fc.S3Enabled {
			setIfAbsent("S3_ENABLED", "true")
		} else {
			setIfAbsent("S3_ENABLED", "false")
		}
	}
	setIfAbsent("S3_ENDPOINT", fc.S3Endpoint)
	setIfAbsent("S3_REGION", fc.S3Region)
	setIfAbsent("S3_BUCKET", fc.S3Bucket)
	setIfAbsent("S3_ACCESS_KEY", fc.S3AccessKey)
	setIfAbsent("S3_SECRET_KEY", fc.S3SecretKey)
	setIfAbsent("S3_PREFIX", fc.S3Prefix)
	if fc.S3PathStyle != nil {
		if *fc.S3PathStyle {
			setIfAbsent("S3_PATH_STYLE", "true")
		} else {
			setIfAbsent("S3_PATH_STYLE", "false")
		}
	}
	setIfAbsentInt("SMTP_RATE_LIMIT_PER_MIN", fc.SMTPRateLimitPerMin)
	if len(fc.SpamRBLServers) > 0 {
		setIfAbsent("SPAM_RBL_SERVERS", strings.Join(fc.SpamRBLServers, ","))
	}
	setIfAbsent("SPAM_RBL_MODE", fc.SpamRBLMode)
	setIfAbsent("RSPAMD_URL", fc.RspamdURL)
	setIfAbsent("RSPAMD_PASSWORD", fc.RspamdPassword)
	setIfAbsent("BACKUP_DIR", fc.BackupDir)
	setIfAbsent("BACKUP_SCHEDULE", fc.BackupSchedule)
	setIfAbsentInt("BACKUP_KEEP_LAST", fc.BackupKeepLast)
	if fc.BackupUploadS3 != nil {
		if *fc.BackupUploadS3 {
			setIfAbsent("BACKUP_UPLOAD_S3", "true")
		} else {
			setIfAbsent("BACKUP_UPLOAD_S3", "false")
		}
	}
	if len(fc.TrustedProxies) > 0 {
		setIfAbsent("TRUSTED_PROXIES", strings.Join(fc.TrustedProxies, ","))
	}
	if len(fc.AllowedOrigins) > 0 {
		setIfAbsent("ALLOWED_ORIGINS", strings.Join(fc.AllowedOrigins, ","))
	}
	setIfAbsent("REDIS_URL", fc.RedisURL)
	setIfAbsent("LOG_LEVEL", fc.LogLevel)
	setIfAbsent("API_KEY", fc.APIKey)
}

func setIfAbsent(key, value string) {
	if value == "" {
		return
	}
	if _, ok := os.LookupEnv(key); !ok {
		_ = os.Setenv(key, value)
	}
}

func setIfAbsentInt(key string, value int) {
	if value == 0 {
		return
	}
	setIfAbsent(key, strconv.Itoa(value))
}

// Load reads configuration from (in priority order):
//  1. Environment variables already set in the process
//  2. .env file (via godotenv)
//  3. veyldock.yaml (via loadYAML)
//  4. Built-in defaults
func Load() *Config {
	// Priority: existing env vars > .env file > veyldock.yaml > defaults
	_ = godotenv.Load()
	loadYAML()

	primaryDomain := strings.ToLower(strings.TrimSpace(getStr("VEYLDOCK_DOMAIN", "")))
	extraDomains := parseCSV(os.Getenv("VEYLDOCK_DOMAINS"), true)

	var domains []string
	seen := make(map[string]bool)
	if primaryDomain != "" {
		domains = append(domains, primaryDomain)
		seen[primaryDomain] = true
	}
	for _, d := range extraDomains {
		if !seen[d] {
			domains = append(domains, d)
			seen[d] = true
		}
	}
	if len(domains) == 0 {
		domains = []string{"localhost"}
	}

	reserved := DefaultReservedNames
	if rawRes, ok := os.LookupEnv("RESERVED_NAMES"); ok {
		if strings.TrimSpace(rawRes) == "" {
			reserved = nil
		} else {
			reserved = parseCSV(rawRes, true)
		}
	}

	accessMode := strings.ToLower(strings.TrimSpace(getStr("ACCESS_MODE", "")))
	if accessMode != "public" && accessMode != "private" {
		accessMode = ""
	}

	smtpStartTLS := getBool("SMTP_STARTTLS", false)
	bridgeTLS := smtpStartTLS
	if _, hasBridgeTLS := os.LookupEnv("MAILBRIDGE_TLS"); hasBridgeTLS {
		bridgeTLS = getBool("MAILBRIDGE_TLS", smtpStartTLS)
	}

	return &Config{
		HTTPPort:             getInt("PORT", 8080),
		TrustedProxies:       parseCSV(os.Getenv("TRUSTED_PROXIES"), false),
		AllowedOrigins:       parseCSV(os.Getenv("ALLOWED_ORIGINS"), false),
		SMTPPort:             getInt("SMTP_PORT", 2525),
		SMTPDomain:           domains[0],
		SMTPDomains:          domains,
		SMTPMaxSize:          int64(getInt("SMTP_MAX_SIZE_MB", 25)) * 1024 * 1024,
		SMTPHeloHost:         strings.ToLower(strings.TrimSpace(getStr("SMTP_HELO_HOST", domains[0]))),
		SMTPStartTLS:         smtpStartTLS,
		TLSCertFile:          getStr("TLS_CERT_FILE", ""),
		TLSKeyFile:           getStr("TLS_KEY_FILE", ""),
		IMAPEnabled:          getBool("IMAP_ENABLED", false),
		IMAPPort:             getInt("IMAP_PORT", 1143),
		POP3Enabled:          getBool("POP3_ENABLED", false),
		POP3Port:             getInt("POP3_PORT", 1110),
		SubmissionEnabled:    getBool("SUBMISSION_ENABLED", false),
		SubmissionPort:       getInt("SUBMISSION_PORT", 587),
		SubmissionsEnabled:   getBool("SUBMISSIONS_ENABLED", false),
		SubmissionsPort:      getInt("SUBMISSIONS_PORT", 465),
		MailBridgeTLS:        bridgeTLS,
		MaxAttachmentSizeMB:  getInt("MAX_ATTACHMENT_SIZE_MB", 25),
		MaxTotalAttachmentMB: getInt("MAX_TOTAL_ATTACHMENT_MB", 50),
		MaxBodyKB:            getInt("MAX_BODY_KB", 512),
		DatabaseDriver:       strings.ToLower(strings.TrimSpace(getStr("DATABASE_DRIVER", ""))),
		DatabaseURL:          getStr("DATABASE_URL", ""),
		DatabasePath:         getStr("DATABASE_PATH", "./data/veyldock.db"),
		MailboxTTL:           getDuration("MAILBOX_TTL", 24*time.Hour),
		MaxEmailsPerMailbox:  getInt("MAX_EMAILS_PER_MAILBOX", 200),
		ReservedNames:        reserved,
		AccessMode:           accessMode,
		SignupMode:           normalizeSignupMode(getStr("SIGNUP_MODE", "disabled")),
		PublicBaseURL:        strings.TrimRight(strings.TrimSpace(getStr("PUBLIC_BASE_URL", "")), "/"),
		DefaultUserQuota:     getInt("DEFAULT_USER_QUOTA", 10),
		SessionSecret:        getStr("SESSION_SECRET", ""),
		AdminSetupToken:      getStr("ADMIN_SETUP_TOKEN", ""),
		S3Enabled:            getBool("S3_ENABLED", false),
		S3Endpoint:           strings.TrimRight(strings.TrimSpace(getStr("S3_ENDPOINT", "")), "/"),
		S3Region:             getStr("S3_REGION", "us-east-1"),
		S3Bucket:             strings.TrimSpace(getStr("S3_BUCKET", "")),
		S3AccessKey:          strings.TrimSpace(getStr("S3_ACCESS_KEY", "")),
		S3SecretKey:          getStr("S3_SECRET_KEY", ""),
		S3Prefix:             strings.Trim(strings.TrimSpace(getStr("S3_PREFIX", "attachments")), "/"),
		S3PathStyle:          getBool("S3_PATH_STYLE", true),
		SMTPRateLimitPerMin:  getInt("SMTP_RATE_LIMIT_PER_MIN", 60),
		SpamRBLServers:       parseCSV(os.Getenv("SPAM_RBL_SERVERS"), true),
		SpamRBLMode:          normalizeRBLMode(getStr("SPAM_RBL_MODE", "off")),
		RspamdURL:            strings.TrimRight(strings.TrimSpace(getStr("RSPAMD_URL", "")), "/"),
		RspamdPassword:       getStr("RSPAMD_PASSWORD", ""),
		RspamdRejectScore:    getFloat("RSPAMD_REJECT_SCORE", 15.0),
		BackupDir:            getStr("BACKUP_DIR", "./data/backups"),
		BackupSchedule:       normalizeBackupSchedule(getStr("BACKUP_SCHEDULE", "off")),
		BackupKeepLast:       getInt("BACKUP_KEEP_LAST", 7),
		BackupUploadS3:       getBool("BACKUP_UPLOAD_S3", false),
		RedisURL:             getStr("REDIS_URL", ""),
		LogLevel:             getLogLevel("LOG_LEVEL", slog.LevelInfo),
		AppVersion:           getStr("APP_VERSION", "dev"),
		AdminPassword:        getStr("ADMIN_PASSWORD", ""),
		APIKey:               getStr("API_KEY", ""),
	}
}

// EffectiveDatabaseDSN returns DatabaseURL when configured, otherwise DatabasePath.
func (c *Config) EffectiveDatabaseDSN() string {
	if c == nil {
		return "./data/veyldock.db"
	}
	if strings.TrimSpace(c.DatabaseURL) != "" {
		return strings.TrimSpace(c.DatabaseURL)
	}
	if strings.TrimSpace(c.DatabasePath) != "" {
		return strings.TrimSpace(c.DatabasePath)
	}
	return "./data/veyldock.db"
}

func parseCSV(raw string, lowercase bool) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool)
	for _, p := range parts {
		v := strings.TrimSpace(p)
		if lowercase {
			v = strings.ToLower(v)
		}
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

func getStr(key, fallback string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return fallback
}

func getInt(key string, fallback int) int {
	if v := os.Getenv(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}

func getBool(key string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "true", "1", "yes":
		return true
	case "false", "0", "no":
		return false
	}
	return fallback
}

func getDuration(key string, fallback time.Duration) time.Duration {
	if v := os.Getenv(key); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			return d
		}
	}
	return fallback
}

func getLogLevel(key string, fallback slog.Level) slog.Level {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "debug":
		return slog.LevelDebug
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return fallback
	}
}

func getFloat(key string, fallback float64) float64 {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil {
			return f
		}
	}
	return fallback
}

func normalizeSignupMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "invite":
		return "invite"
	case "open":
		return "open"
	default:
		return "disabled"
	}
}

func normalizeRBLMode(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "tag", "reject":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return "off"
	}
}

func normalizeBackupSchedule(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "hourly", "daily", "weekly":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return "off"
	}
}
