package domain

import "time"

// SignupMode controls how new accounts can be registered without an administrator.
const (
	SignupModeDisabled = "disabled" // Admin creates users manually
	SignupModeInvite   = "invite"   // Invite links only
	SignupModeOpen     = "open"     // Open self-registration + invite links
)

// InviteToken represents a single-use or multi-use invitation link created by Admin.
type InviteToken struct {
	ID             string     `json:"id"`
	TokenPrefix    string     `json:"tokenPrefix"`
	TokenHash      string     `json:"-"`
	Email          string     `json:"email,omitempty"` // optional email/domain constraint
	Role           string     `json:"role"`
	MaxMailboxes   int        `json:"maxMailboxes"`
	AllowedDomains []string   `json:"allowedDomains"`
	MaxUses        int        `json:"maxUses"` // 0 = unlimited uses until expiry
	UsesCount      int        `json:"usesCount"`
	CreatedBy      string     `json:"createdBy,omitempty"`
	ExpiresAt      time.Time  `json:"expiresAt"`
	CreatedAt      time.Time  `json:"createdAt"`
	LastUsedAt     *time.Time `json:"lastUsedAt,omitempty"`
}

// IsValid reports whether the invite token has not expired or exhausted max uses.
func (inv *InviteToken) IsValid() bool {
	if inv == nil {
		return false
	}
	if time.Now().UTC().After(inv.ExpiresAt) {
		return false
	}
	if inv.MaxUses > 0 && inv.UsesCount >= inv.MaxUses {
		return false
	}
	return true
}

// PasswordResetToken represents a one-time email password reset token.
type PasswordResetToken struct {
	ID        string     `json:"id"`
	UserID    string     `json:"userId"`
	TokenHash string     `json:"-"`
	ExpiresAt time.Time  `json:"expiresAt"`
	UsedAt    *time.Time `json:"usedAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

// UserTOTP holds TOTP two-factor authentication secrets and hashed recovery codes.
type UserTOTP struct {
	UserID         string     `json:"userId"`
	Secret         string     `json:"-"`
	Enabled        bool       `json:"enabled"`
	RecoveryHashes []string   `json:"-"`
	RecoveryCount  int        `json:"recoveryCount"`
	CreatedAt      time.Time  `json:"createdAt"`
	VerifiedAt     *time.Time `json:"verifiedAt,omitempty"`
}

// WebAuthnCredential holds a registered passkey / FIDO2 public key for a user.
type WebAuthnCredential struct {
	ID           string     `json:"id"`
	UserID       string     `json:"userId"`
	Name         string     `json:"name"`
	CredentialID string     `json:"credentialId"` // base64url encoded
	Algorithm    int        `json:"algorithm"`    // -7 (ES256) or -257 (RS256)
	PublicKeyPEM string     `json:"-"`
	SignCount    uint32     `json:"signCount"`
	Transports   []string   `json:"transports,omitempty"`
	CreatedAt    time.Time  `json:"createdAt"`
	LastUsedAt   *time.Time `json:"lastUsedAt,omitempty"`
}

// MailboxMember represents a shared collaborator on a team/family mailbox.
type MailboxMember struct {
	MailboxID   string    `json:"mailboxId"`
	UserID      string    `json:"userId"`
	Username    string    `json:"username"`
	DisplayName string    `json:"displayName,omitempty"`
	Role        string    `json:"role"` // "editor" | "viewer"
	AddedAt     time.Time `json:"addedAt"`
}
