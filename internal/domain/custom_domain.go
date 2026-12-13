package domain

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// CustomDomain represents an email domain accepted by the SMTP server
// and available for mailbox creation.
type CustomDomain struct {
	ID               string     `json:"id"`
	Domain           string     `json:"domain"`
	IsEnabled        bool       `json:"isEnabled"`
	IsDefault        bool       `json:"isDefault"`
	CatchAll         bool       `json:"catchAll"`
	CatchAllUserID   string     `json:"catchAllUserId,omitempty"`
	CatchAllUsername string     `json:"catchAllUsername,omitempty"`
	Source           string     `json:"source"` // "env" or "db"
	Notes          string     `json:"notes,omitempty"`
	CreatedAt      time.Time  `json:"createdAt"`
	DKIMEnabled    bool       `json:"dkimEnabled"`
	DKIMSelector   string     `json:"dkimSelector"`
	DKIMPrivateKey string     `json:"-"`
	DKIMPublicKey  string     `json:"dkimPublicKey,omitempty"`
	DKIMTXTRecord  string     `json:"dkimTxtRecord,omitempty"`
	DKIMHasKey     bool       `json:"dkimHasKey"`
	DKIMCreatedAt  *time.Time `json:"dkimCreatedAt,omitempty"`
}

var domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9\-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9\-]{0,61}[a-z0-9])?)+$`)

// ErrInvalidDomain is returned when a domain hostname is malformed.
var ErrInvalidDomain = errors.New("invalid domain")

// ValidateDomain verifies that d is a valid hostname (or "localhost").
func ValidateDomain(d string) error {
	d = strings.ToLower(strings.TrimSpace(d))
	d = strings.TrimSuffix(d, ".")
	if d == "" {
		return fmt.Errorf("%w: domain cannot be empty", ErrInvalidDomain)
	}
	if d == "localhost" {
		return nil
	}
	if len(d) > 253 {
		return fmt.Errorf("%w: domain exceeds 253 characters", ErrInvalidDomain)
	}
	if !domainRe.MatchString(d) {
		return fmt.Errorf("%w: must be a valid domain name (e.g. mail.example.com)", ErrInvalidDomain)
	}
	return nil
}
