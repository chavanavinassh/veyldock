package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const (
	RoleAdmin = "admin"
	RoleUser  = "user"
)

// User represents a VeylDock account created during setup or via the Admin panel.
type User struct {
	ID             string    `json:"id"`
	Username       string    `json:"username"`
	DisplayName    string    `json:"displayName"`
	Email          string    `json:"email,omitempty"`
	PasswordHash   string    `json:"-"`
	Role           string    `json:"role"`
	IsActive       bool      `json:"isActive"`
	MaxMailboxes   int       `json:"maxMailboxes"` // 0 = unlimited
	AllowedDomains []string  `json:"allowedDomains"`
	TokenVersion   int       `json:"-"`
	CreatedAt      time.Time `json:"createdAt"`
	UpdatedAt      time.Time `json:"updatedAt"`
	LastLoginAt    string    `json:"lastLoginAt,omitempty"`
}

// AppPassword represents a revocable per-user credential for IMAP / POP3 mail clients.
type AppPassword struct {
	ID          string     `json:"id"`
	UserID      string     `json:"-"`
	Name        string     `json:"name"`
	TokenPrefix string     `json:"tokenPrefix"`
	TokenHash   string     `json:"-"`
	CreatedAt   time.Time  `json:"createdAt"`
	LastUsedAt  *time.Time `json:"lastUsedAt,omitempty"`
}

var usernameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9._\-]{1,30})[a-z0-9]$`)

// ErrInvalidUsername is returned when a username fails format rules.
var ErrInvalidUsername = errors.New("invalid username")

// ValidateUsername ensures a username is safe, lowercase, and 3–32 characters.
func ValidateUsername(s string) error {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 3 || len(s) > 32 {
		return fmt.Errorf("%w: must be 3–32 characters", ErrInvalidUsername)
	}
	if !usernameRe.MatchString(s) {
		return fmt.Errorf("%w: only lowercase letters, numbers, dots, underscores, and hyphens allowed", ErrInvalidUsername)
	}
	if strings.Contains(s, "..") || strings.Contains(s, "--") {
		return fmt.Errorf("%w: consecutive dots or hyphens are not allowed", ErrInvalidUsername)
	}
	return nil
}

// CanUseDomain reports whether the user is allowed to create mailboxes on domain.
func (u *User) CanUseDomain(dom string) bool {
	if u == nil || len(u.AllowedDomains) == 0 {
		return true
	}
	dom = strings.ToLower(strings.TrimSpace(dom))
	for _, allowed := range u.AllowedDomains {
		if strings.EqualFold(allowed, dom) {
			return true
		}
	}
	return false
}
