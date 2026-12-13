package domain

import "time"

// SMTPRelay stores encrypted outbound SMTP relay credentials for either the
// server-wide admin relay (OwnerKey = "global") or a user account ("user:<id>").
type SMTPRelay struct {
	ID          string    `json:"id"`
	OwnerKey    string    `json:"-"`
	UserID      string    `json:"userId,omitempty"`
	Host        string    `json:"host"`
	Port        int       `json:"port"`
	Username    string    `json:"username"`
	Password    string    `json:"-"` // plaintext kept in memory / decrypted; never serialized
	HasPassword bool      `json:"hasPassword"`
	Encryption   string    `json:"encryption"`   // "starttls" | "tls" | "none"
	DeliveryMode string    `json:"deliveryMode"` // "relay" | "direct_mx"
	FromAddress  string    `json:"fromAddress"`  // optional verified sender override
	FromName     string    `json:"fromName"`
	Enabled      bool      `json:"enabled"`
	AllowUsers   bool      `json:"allowUsers"` // global relay: allow signed-in users to send
	UpdatedAt    time.Time `json:"updatedAt"`
}

// Delivery mode constants for outbound mail routing.
const (
	DeliveryModeRelay    = "relay"
	DeliveryModeDirectMX = "direct_mx"
)

// OutboundJob statuses for the persistent retry & bounce queue.
const (
	JobStatusPending    = "pending"
	JobStatusProcessing = "processing"
	JobStatusSent       = "sent"
	JobStatusFailed     = "failed"
)

// OutboundJob kinds supported by the persistent worker.
const (
	JobKindEmail      = "email"
	JobKindSubmission = "submission"
	JobKindForward    = "forward"
	JobKindAlert      = "alert"
)

// OutboundJob stores a durable delivery/alert/forwarding job across restarts.
type OutboundJob struct {
	ID            string    `json:"id"`
	Kind          string    `json:"kind"`
	UserID        string    `json:"userId,omitempty"`
	MailboxID     string    `json:"mailboxId,omitempty"`
	FromAddr      string    `json:"fromAddress"`
	EnvelopeFrom  string    `json:"envelopeFrom"`
	Recipients    []string  `json:"recipients"`
	Subject       string    `json:"subject"`
	RawMIME       string    `json:"-"` // raw RFC 5322 bytes for email/forward/submission
	PayloadJSON   string    `json:"-"` // alert metadata payload for webhook/ntfy/telegram/discord
	RelayOwnerKey string    `json:"relayOwnerKey,omitempty"`
	DeliveryMode  string    `json:"deliveryMode"` // "relay" | "direct_mx"
	ChannelID     string    `json:"channelId,omitempty"`
	EmailID       string    `json:"emailId,omitempty"`
	Status        string    `json:"status"` // "pending" | "processing" | "sent" | "failed"
	Attempts      int       `json:"attempts"`
	MaxAttempts   int       `json:"maxAttempts"`
	LastError     string    `json:"lastError,omitempty"`
	NextRunAt     time.Time `json:"nextRunAt"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
}

// OutboundQueueStats summarizes persistent delivery queue counts.
type OutboundQueueStats struct {
	Pending    int64 `json:"pending"`
	Processing int64 `json:"processing"`
	Sent       int64 `json:"sent"`
	Failed     int64 `json:"failed"`
}

// ForwardingRule defines an automatic forwarding rule triggered on incoming mail.
type ForwardingRule struct {
	ID            string    `json:"id"`
	UserID        string    `json:"userId"`
	MailboxID     string    `json:"mailboxId,omitempty"` // empty = all active aliases owned by user
	Name          string    `json:"name"`
	MatchFrom     string    `json:"matchFrom"`
	MatchSubject  string    `json:"matchSubject"`
	TargetAddress string    `json:"targetAddress"`
	Enabled       bool      `json:"enabled"`
	CreatedAt     time.Time `json:"createdAt"`
}

// NotificationChannel defines a user push/webhook alert destination
// (ntfy, telegram, discord, or generic webhook).
type NotificationChannel struct {
	ID        string    `json:"id"`
	UserID    string    `json:"userId"`
	MailboxID string    `json:"mailboxId,omitempty"` // empty = all active aliases
	Type      string    `json:"type"`                // "ntfy" | "telegram" | "discord" | "webhook"
	Name      string    `json:"name"`
	Config    string    `json:"-"` // decrypted JSON payload
	OTPOnly   bool      `json:"otpOnly"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
}

// ChannelConfig holds typed configuration for supported alert transports.
type ChannelConfig struct {
	ServerURL  string `json:"serverUrl,omitempty"`  // ntfy base URL (default https://ntfy.sh)
	Topic      string `json:"topic,omitempty"`      // ntfy topic
	Token      string `json:"token,omitempty"`      // ntfy Bearer token or webhook secret
	BotToken   string `json:"botToken,omitempty"`   // telegram bot token
	ChatID     string `json:"chatId,omitempty"`     // telegram chat id
	WebhookURL string `json:"webhookUrl,omitempty"` // discord or generic webhook URL
}
