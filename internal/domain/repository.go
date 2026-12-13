package domain

import (
	"context"
	"time"
)

// MailboxRepository defines persistence operations for mailboxes.
type MailboxRepository interface {
	Create(ctx context.Context, m *Mailbox) error
	FindByAddress(ctx context.Context, address string) (*Mailbox, error)
	FindByID(ctx context.Context, id string) (*Mailbox, error)
	Delete(ctx context.Context, id string) error
	DeleteExpired(ctx context.Context) (int64, error)
	ExtendExpiry(ctx context.Context, id string, expiresAt time.Time, permanent bool) error
	UpdateAlias(ctx context.Context, id, label, notes string, paused bool, signature string) error

	// Shared team mailbox collaborators
	AddMember(ctx context.Context, m *MailboxMember) error
	RemoveMember(ctx context.Context, mailboxID, userID string) error
	ListMembers(ctx context.Context, mailboxID string) ([]*MailboxMember, error)
	GetMemberRole(ctx context.Context, mailboxID, userID string) (string, error)

	// User-scoped operations
	ListByUser(ctx context.Context, userID string, limit, offset int) ([]*Mailbox, error)
	CountByUser(ctx context.Context, userID string) (int64, error)
	CountActiveByUser(ctx context.Context, userID string) (int64, error)

	// Admin operations
	ListAll(ctx context.Context, limit, offset int) ([]*Mailbox, error)
	CountAll(ctx context.Context) (int64, error)
	CountActive(ctx context.Context) (int64, error)
	CountExpired(ctx context.Context) (int64, error)
	CountByDomain(ctx context.Context) (map[string]int64, error)
}

// EmailRepository defines persistence operations for emails and attachments.
type EmailRepository interface {
	Save(ctx context.Context, e *Email) error
	ListByMailbox(ctx context.Context, mailboxID string, limit, offset int) ([]*Email, error)
	ListByUser(ctx context.Context, userID string, limit, offset int) ([]*Email, error)
	SearchByUser(ctx context.Context, userID string, filter EmailSearchFilter) ([]*Email, int64, error)
	FindByID(ctx context.Context, id string) (*Email, error)
	MarkRead(ctx context.Context, id string) error
	UpdateFlags(ctx context.Context, mailboxID string, ids []string, patch EmailFlagsPatch) (int64, error)
	Delete(ctx context.Context, id string) error
	DeleteMany(ctx context.Context, mailboxID string, ids []string) (int64, error)
	DeleteAutoExpired(ctx context.Context) (int64, error)
	DeleteOldTrashed(ctx context.Context, maxAge time.Duration) (int64, error)
	EmptyTrashByUser(ctx context.Context, userID string) (int64, error)
	UpdateEmailTag(ctx context.Context, mailboxID string, ids []string, tag string, add bool) (int64, error)
	ListByIDsForUser(ctx context.Context, userID string, ids []string) ([]*Email, error)
	ListContactsByUser(ctx context.Context, userID, query string, limit int) ([]ContactSuggestion, error)
	CountByMailbox(ctx context.Context, mailboxID string) (int64, error)
	CountByUser(ctx context.Context, userID string) (int64, error)

	// Admin operations
	CountAll(ctx context.Context) (int64, error)

	// Attachments
	SaveAttachment(ctx context.Context, emailID string, input *AttachmentInput) (*Attachment, error)
	GetAttachment(ctx context.Context, attachmentID string) (*AttachmentData, error)
	ListAttachmentsDataByEmail(ctx context.Context, emailID string) ([]*AttachmentData, error)
}

// AppPasswordRepository persists per-user application passwords for IMAP / POP3 clients.
type AppPasswordRepository interface {
	Create(ctx context.Context, userID, name string) (*AppPassword, string, error)
	ListByUser(ctx context.Context, userID string) ([]*AppPassword, error)
	Delete(ctx context.Context, userID, id string) error
	Verify(ctx context.Context, userID, rawToken string) (*AppPassword, error)
}

// UserRepository defines persistence operations for user accounts.
type UserRepository interface {
	Create(ctx context.Context, u *User) error
	FindByID(ctx context.Context, id string) (*User, error)
	FindByUsername(ctx context.Context, username string) (*User, error)
	FindByEmail(ctx context.Context, email string) (*User, error)
	List(ctx context.Context, search, role string, limit, offset int) ([]*User, int64, error)
	Update(ctx context.Context, u *User) error
	UpdatePassword(ctx context.Context, id, passwordHash string) error
	UpdateLastLogin(ctx context.Context, id string, at time.Time) error
	Delete(ctx context.Context, id string) error
	CountAll(ctx context.Context) (int64, error)
	CountActiveAdmins(ctx context.Context) (int64, error)
}

// DomainRepository defines persistence operations for custom email domains.
type DomainRepository interface {
	Upsert(ctx context.Context, d *CustomDomain) error
	FindByName(ctx context.Context, name string) (*CustomDomain, error)
	List(ctx context.Context) ([]*CustomDomain, error)
	ListEnabled(ctx context.Context) ([]*CustomDomain, error)
	SetDefault(ctx context.Context, name string) error
	Update(ctx context.Context, name string, enabled, catchAll bool, notes string) error
	SetCatchAllUser(ctx context.Context, name, userID string) error
	UpdateDKIM(ctx context.Context, name, selector, privateKeyPEM, publicKeyB64 string, enabled bool, createdAt time.Time) error
	SetDKIMEnabled(ctx context.Context, name string, enabled bool) error
	Delete(ctx context.Context, name string) error
}

// RelayRepository persists encrypted outbound SMTP relay configurations.
type RelayRepository interface {
	GetGlobal(ctx context.Context) (*SMTPRelay, error)
	GetForUser(ctx context.Context, userID string) (*SMTPRelay, error)
	Upsert(ctx context.Context, relay *SMTPRelay) error
	Delete(ctx context.Context, ownerKey string) error
}

// ForwardingRepository persists per-user automatic email forwarding rules.
type ForwardingRepository interface {
	Create(ctx context.Context, rule *ForwardingRule) error
	FindByID(ctx context.Context, id string) (*ForwardingRule, error)
	ListByUser(ctx context.Context, userID string) ([]*ForwardingRule, error)
	ListActiveForMailbox(ctx context.Context, userID, mailboxID string) ([]*ForwardingRule, error)
	Update(ctx context.Context, rule *ForwardingRule) error
	Delete(ctx context.Context, id string) error
}

// NotificationRepository persists per-user mobile/webhook alert channels.
type NotificationRepository interface {
	Create(ctx context.Context, ch *NotificationChannel) error
	FindByID(ctx context.Context, id string) (*NotificationChannel, error)
	ListByUser(ctx context.Context, userID string) ([]*NotificationChannel, error)
	ListActiveForMailbox(ctx context.Context, userID, mailboxID string) ([]*NotificationChannel, error)
	Update(ctx context.Context, ch *NotificationChannel) error
	Delete(ctx context.Context, id string) error
}

// DraftRepository persists server-synced compose, reply, and forward drafts.
type DraftRepository interface {
	Save(ctx context.Context, d *Draft) error
	FindByID(ctx context.Context, id string) (*Draft, error)
	ListByUser(ctx context.Context, userID string, limit, offset int) ([]*Draft, error)
	CountByUser(ctx context.Context, userID string) (int64, error)
	Delete(ctx context.Context, userID, id string) error
}

// PrivacyRepository persists personal sender blocklists and automated email rules.
type PrivacyRepository interface {
	CreateBlocked(ctx context.Context, b *BlockedSender) error
	FindBlockedByID(ctx context.Context, id string) (*BlockedSender, error)
	ListBlockedByUser(ctx context.Context, userID string) ([]*BlockedSender, error)
	ListActiveBlockedForMailbox(ctx context.Context, userID, mailboxID string) ([]*BlockedSender, error)
	DeleteBlocked(ctx context.Context, id string) error

	CreateRule(ctx context.Context, r *EmailRule) error
	FindRuleByID(ctx context.Context, id string) (*EmailRule, error)
	ListRulesByUser(ctx context.Context, userID string) ([]*EmailRule, error)
	ListActiveRulesForMailbox(ctx context.Context, userID, mailboxID string) ([]*EmailRule, error)
	UpdateRule(ctx context.Context, r *EmailRule) error
	DeleteRule(ctx context.Context, id string) error
}

// QueueRepository persists durable outbound email, forwarding, and webhook jobs.
type QueueRepository interface {
	Enqueue(ctx context.Context, job *OutboundJob) error
	ClaimDue(ctx context.Context, now time.Time, limit int) ([]*OutboundJob, error)
	MarkSent(ctx context.Context, id string) error
	MarkRetry(ctx context.Context, id, errMsg string, attempts int, nextRunAt time.Time) error
	MarkFailed(ctx context.Context, id, errMsg string, attempts int) error
	RetryNow(ctx context.Context, id string) error
	Delete(ctx context.Context, id string) error
	List(ctx context.Context, status string, limit, offset int) ([]*OutboundJob, int64, error)
	Stats(ctx context.Context) (*OutboundQueueStats, error)
	PruneCompleted(ctx context.Context, olderThan time.Duration) (int64, error)
}

// InviteRepository persists administrator-generated invitation links.
type InviteRepository interface {
	Create(ctx context.Context, inv *InviteToken) error
	FindByTokenHash(ctx context.Context, hash string) (*InviteToken, error)
	List(ctx context.Context) ([]*InviteToken, error)
	IncrementUse(ctx context.Context, id string) error
	Delete(ctx context.Context, id string) error
}

// ResetRepository persists email password reset tokens.
type ResetRepository interface {
	Create(ctx context.Context, tok *PasswordResetToken) error
	FindByTokenHash(ctx context.Context, hash string) (*PasswordResetToken, error)
	MarkUsed(ctx context.Context, id string) error
	DeleteExpired(ctx context.Context) error
}

// TwoFARepository persists per-user TOTP 2FA configuration and WebAuthn Passkeys.
type TwoFARepository interface {
	GetTOTP(ctx context.Context, userID string) (*UserTOTP, error)
	SaveTOTP(ctx context.Context, totp *UserTOTP) error
	DeleteTOTP(ctx context.Context, userID string) error
	UpdateRecoveryHashes(ctx context.Context, userID string, hashes []string) error

	AddPasskey(ctx context.Context, cred *WebAuthnCredential) error
	ListPasskeys(ctx context.Context, userID string) ([]*WebAuthnCredential, error)
	FindPasskeyByCredentialID(ctx context.Context, credID string) (*WebAuthnCredential, error)
	UpdatePasskeyCounter(ctx context.Context, id string, signCount uint32, usedAt time.Time) error
	DeletePasskey(ctx context.Context, userID, id string) error
}
