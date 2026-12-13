// Package domain contains the core business entities and rules for VeylDock.
// These types are pure value objects — no framework or infrastructure concerns.
package domain

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Mailbox represents a temporary or persistent email inbox / personal alias.
type Mailbox struct {
	ID          string    `json:"id"`
	UserID      string    `json:"userId,omitempty"`
	Address     string    `json:"address"`
	LocalPart   string    `json:"localPart"`
	Domain      string    `json:"domain"`
	Label         string    `json:"label,omitempty"`
	Notes         string    `json:"notes,omitempty"`
	Signature     string    `json:"signature,omitempty"`
	IsPaused      bool      `json:"isPaused"`
	IsPermanent   bool      `json:"isPermanent"`
	AccessRole    string    `json:"accessRole,omitempty"`    // "owner" | "editor" | "viewer"
	OwnerUsername string    `json:"ownerUsername,omitempty"` // populated for shared mailboxes
	SharedCount   int       `json:"sharedCount,omitempty"`
	ExpiresAt     time.Time `json:"expiresAt"`
	CreatedAt     time.Time `json:"createdAt"`
}

// IsExpired reports whether the mailbox has passed its TTL.
// Permanent mailboxes never expire.
func (m *Mailbox) IsExpired() bool {
	if m.IsPermanent {
		return false
	}
	return time.Now().After(m.ExpiresAt)
}

// NewMailbox generates a fresh mailbox with a random human-readable local part.
func NewMailbox(domain string, ttl time.Duration) *Mailbox {
	return NewMailboxWithOptions(generateLocalPart(), domain, "", ttl, false)
}

// NewMailboxWithLocal creates a mailbox with the given local part.
// The caller is responsible for validating localPart with ValidateLocalPart first.
func NewMailboxWithLocal(localPart, domain string, ttl time.Duration) *Mailbox {
	return NewMailboxWithOptions(localPart, domain, "", ttl, false)
}

// NewMailboxWithOptions creates a mailbox with optional user ownership and permanence.
func NewMailboxWithOptions(localPart, domain, userID string, ttl time.Duration, permanent bool) *Mailbox {
	if localPart == "" {
		localPart = generateLocalPart()
	}
	local := strings.ToLower(strings.TrimSpace(localPart))
	dom := strings.ToLower(strings.TrimSpace(domain))
	now := time.Now().UTC()
	exp := now.Add(ttl)
	if permanent {
		exp = now.Add(100 * 365 * 24 * time.Hour)
	}
	return &Mailbox{
		ID:          uuid.NewString(),
		UserID:      userID,
		LocalPart:   local,
		Domain:      dom,
		Address:     local + "@" + dom,
		IsPermanent: permanent,
		ExpiresAt:   exp,
		CreatedAt:   now,
	}
}

// localPartRe matches valid local parts: 3–32 lowercase alphanumeric chars,
// hyphens, and dots. No leading/trailing or consecutive special chars.
var localPartRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9.\-]{1,30})[a-z0-9]$`)

// ErrInvalidLocalPart is returned when a custom local part fails validation.
var ErrInvalidLocalPart = errors.New("invalid local part")

// ValidateLocalPart checks that a custom local part is safe to use.
// Rules: 3–32 chars, lowercase alphanumeric + hyphens + dots,
// no leading/trailing dot/hyphen, no consecutive dot/hyphen.
func ValidateLocalPart(s string) error {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 3 || len(s) > 32 {
		return fmt.Errorf("%w: must be 3–32 characters", ErrInvalidLocalPart)
	}
	if !localPartRe.MatchString(s) {
		return fmt.Errorf("%w: only lowercase letters, numbers, hyphens and dots allowed (no leading/trailing special chars)", ErrInvalidLocalPart)
	}
	if strings.Contains(s, "..") || strings.Contains(s, "--") || strings.Contains(s, ".-") || strings.Contains(s, "-.") {
		return fmt.Errorf("%w: consecutive special characters not allowed", ErrInvalidLocalPart)
	}
	return nil
}

var adjectives = []string{
	"swift", "bold", "calm", "dark", "fast", "gray", "jade", "keen",
	"loud", "mute", "neon", "oval", "pink", "rare", "sage", "teal",
	"vast", "warm", "xeno", "zany", "blue", "cool", "deep", "epic",
}

var nouns = []string{
	"atom", "base", "byte", "cell", "core", "data", "edge", "flux",
	"gate", "hash", "icon", "key", "link", "mesh", "node", "peak",
	"root", "seed", "star", "tune", "unit", "void", "wave", "wire",
}

func cryptoIntn(max int) int {
	if max <= 1 {
		return 0
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max)))
	if err != nil {
		return 0
	}
	return int(n.Int64())
}

// generateLocalPart produces a cryptographically random, human-readable string like "swiftbyte48219".
func generateLocalPart() string {
	adj := adjectives[cryptoIntn(len(adjectives))]
	noun := nouns[cryptoIntn(len(nouns))]
	num := cryptoIntn(90000) + 10000
	return strings.ToLower(fmt.Sprintf("%s%s%d", adj, noun, num))
}
