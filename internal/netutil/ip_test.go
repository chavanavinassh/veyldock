package netutil

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestIPResolver_UntrustedHeadersIgnored(t *testing.T) {
	r := NewIPResolver(nil)
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "203.0.113.50:43210"
	req.Header.Set("X-Forwarded-For", "198.51.100.1")
	req.Header.Set("X-Real-IP", "198.51.100.2")
	req.Header.Set("X-Forwarded-Proto", "https")

	if got := r.ClientIP(req); got != "203.0.113.50" {
		t.Errorf("ClientIP = %q, want 203.0.113.50 (untrusted headers must be ignored)", got)
	}
	if r.IsHTTPS(req) {
		t.Error("IsHTTPS should be false from untrusted proxy")
	}
}

func TestIPResolver_TrustedProxyWalksXFF(t *testing.T) {
	r := NewIPResolver([]string{"127.0.0.1/32", "172.16.0.0/12"})
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "172.18.0.5:8080"
	req.Header.Set("X-Forwarded-For", "1.1.1.1, 198.51.100.9, 127.0.0.1")
	req.Header.Set("X-Forwarded-Proto", "https")

	if got := r.ClientIP(req); got != "198.51.100.9" {
		t.Errorf("ClientIP = %q, want 198.51.100.9", got)
	}
	if !r.IsHTTPS(req) {
		t.Error("IsHTTPS should be true from trusted proxy")
	}
}

func TestIsOriginAllowed(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "https://mail.example.com/ws", nil)
	req.Host = "mail.example.com"
	req.Header.Set("Origin", "https://mail.example.com")
	if !IsOriginAllowed(req, nil) {
		t.Error("same-origin should be allowed")
	}

	req.Header.Set("Origin", "https://evil.example")
	if IsOriginAllowed(req, nil) {
		t.Error("cross-origin should be blocked when not in allowlist")
	}
	if !IsOriginAllowed(req, []string{"https://evil.example"}) {
		t.Error("explicitly allowlisted origin should be permitted")
	}
}
