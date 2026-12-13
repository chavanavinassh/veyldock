package admin

import (
	"fmt"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/dml-labs/veyldock/internal/netutil"
)

const (
	maxAttempts     = 5
	lockoutDuration = 15 * time.Minute
)

type ipEntry struct {
	attempts   int
	lockedAt   time.Time
	lastSeenAt time.Time
}

// Lockout tracks failed login attempts per IP and enforces temporary bans.
type Lockout struct {
	mu      sync.Mutex
	entries map[string]*ipEntry
}

func newLockout() *Lockout {
	l := &Lockout{entries: make(map[string]*ipEntry)}
	go l.cleanup()
	return l
}

// NewLockout constructs a Lockout instance for shared auth handlers.
func NewLockout() *Lockout {
	return newLockout()
}

// IsLocked returns true if the IP is currently locked, plus remaining duration.
func (l *Lockout) IsLocked(ip string) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	e, ok := l.entries[ip]
	if !ok || e.attempts < maxAttempts {
		return false, 0
	}
	remaining := lockoutDuration - time.Since(e.lockedAt)
	if remaining <= 0 {
		delete(l.entries, ip)
		return false, 0
	}
	return true, remaining
}

// Record marks a failed attempt for the IP.
func (l *Lockout) Record(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	e, ok := l.entries[ip]
	if !ok {
		e = &ipEntry{}
		l.entries[ip] = e
	}
	e.attempts++
	e.lastSeenAt = now
	if e.attempts >= maxAttempts {
		e.lockedAt = now
	}
}

// Reset clears the failed-attempt count on successful login.
func (l *Lockout) Reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, ip)
}

// Attempts returns the current failure count for an IP (for error messages).
func (l *Lockout) Attempts(ip string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if e, ok := l.entries[ip]; ok {
		return e.attempts
	}
	return 0
}

func (l *Lockout) cleanup() {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for range t.C {
		l.mu.Lock()
		now := time.Now()
		for ip, e := range l.entries {
			if e.attempts >= maxAttempts && now.Sub(e.lockedAt) >= lockoutDuration {
				delete(l.entries, ip)
			} else if !e.lastSeenAt.IsZero() && now.Sub(e.lastSeenAt) >= lockoutDuration {
				delete(l.entries, ip)
			}
		}
		l.mu.Unlock()
	}
}

// ClientIP extracts a stable IP from r using resolver when configured.
func ClientIP(r *http.Request, resolver *netutil.IPResolver) string {
	if resolver != nil {
		return resolver.ClientIP(r)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// LockoutError formats a human-readable lockout message.
func LockoutError(remaining time.Duration) string {
	mins := int(remaining.Minutes()) + 1
	return fmt.Sprintf("Too many failed attempts. Try again in %d minute(s).", mins)
}

// MaxAttempts returns the configured failure threshold before lockout.
func MaxAttempts() int { return maxAttempts }

// LockoutWindow returns the duration of an IP lockout.
func LockoutWindow() time.Duration { return lockoutDuration }
