// Package ratelimit provides a simple per-IP fixed-window rate limiter
// with no external dependencies.
package ratelimit

import (
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/dml-labs/veyldock/internal/metrics"
	"github.com/dml-labs/veyldock/internal/netutil"
)

type bucket struct {
	count   int
	resetAt time.Time
}

// IPLimiter is a per-IP fixed-window rate limiter.
type IPLimiter struct {
	mu       sync.Mutex
	buckets  map[string]*bucket
	limit    int
	window   time.Duration
	resolver *netutil.IPResolver
}

// New creates a limiter allowing up to limit requests per window per IP.
func New(limit int, window time.Duration) *IPLimiter {
	return NewWithResolver(limit, window, nil)
}

// NewWithResolver creates a limiter that resolves client IPs using resolver.
func NewWithResolver(limit int, window time.Duration, resolver *netutil.IPResolver) *IPLimiter {
	l := &IPLimiter{
		buckets:  make(map[string]*bucket),
		limit:    limit,
		window:   window,
		resolver: resolver,
	}
	go l.cleanup()
	return l
}

// Allow returns true if the IP is within its rate limit.
func (l *IPLimiter) Allow(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b, ok := l.buckets[ip]
	if !ok || now.After(b.resetAt) {
		l.buckets[ip] = &bucket{count: 1, resetAt: now.Add(l.window)}
		return true
	}
	if b.count >= l.limit {
		return false
	}
	b.count++
	return true
}

// Middleware returns an http.Handler middleware that rate-limits by real IP.
func (l *IPLimiter) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := l.clientIP(r)
		if !l.Allow(ip) {
			metrics.RateLimitHits.WithLabelValues(ip).Inc()
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Retry-After", "3600")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":"rate limit exceeded — too many mailboxes created from this IP"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (l *IPLimiter) clientIP(r *http.Request) string {
	if l.resolver != nil {
		return l.resolver.ClientIP(r)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// cleanup periodically removes expired buckets to prevent memory growth.
func (l *IPLimiter) cleanup() {
	t := time.NewTicker(10 * time.Minute)
	defer t.Stop()
	for range t.C {
		l.mu.Lock()
		now := time.Now()
		for ip, b := range l.buckets {
			if now.After(b.resetAt) {
				delete(l.buckets, ip)
			}
		}
		l.mu.Unlock()
	}
}
