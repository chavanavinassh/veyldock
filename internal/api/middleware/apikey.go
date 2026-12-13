// Package middleware provides shared HTTP middleware for VeylDock's REST API.
package middleware

import (
	"context"
	"net/http"
	"strings"

	"github.com/dml-labs/veyldock/internal/auth"
)

type ctxKey string

const (
	ctxSessionUser ctxKey = "veyldock_session_user"
	ctxHasAPIKey   ctxKey = "veyldock_has_api_key"
)

// SessionUserFromContext returns the authenticated SessionUser (if logged in).
func SessionUserFromContext(ctx context.Context) (*auth.SessionUser, bool) {
	u, ok := ctx.Value(ctxSessionUser).(*auth.SessionUser)
	return u, ok && u != nil
}

// HasAPIKeyFromContext reports whether the request presented a valid global API_KEY.
func HasAPIKeyFromContext(ctx context.Context) bool {
	v, _ := ctx.Value(ctxHasAPIKey).(bool)
	return v
}

// ResolveAuth attaches the authenticated session user and API key status to r.Context()
// for all /api/v1/* endpoints, and enforces API_KEY / private access mode rules.
func ResolveAuth(authMgr *auth.Manager, apiKey string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			su, hasSession := authMgr.ResolveRequest(r)
			hasKey := apiKey != "" && authMgr.HasValidAPIKey(r)

			ctx := r.Context()
			if hasSession {
				ctx = context.WithValue(ctx, ctxSessionUser, su)
			}
			if hasKey {
				ctx = context.WithValue(ctx, ctxHasAPIKey, true)
			}
			r = r.WithContext(ctx)

			// Public informational & pre-auth endpoints remain reachable without prior auth.
			switch r.URL.Path {
			case "/api/v1/health", "/api/v1/config",
				"/api/v1/auth/me", "/api/v1/auth/login", "/api/v1/auth/login/mfa", "/api/v1/auth/logout",
				"/api/v1/auth/passkey/login/begin", "/api/v1/auth/passkey/login/finish",
				"/api/v1/auth/register", "/api/v1/auth/forgot-password", "/api/v1/auth/reset-password":
				next.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(r.URL.Path, "/api/v1/auth/invite/") {
				next.ServeHTTP(w, r)
				return
			}

			// If API_KEY is configured, require either a valid X-API-Key OR an active logged-in session.
			if apiKey != "" && !hasKey && !hasSession {
				writeAuthError(w, http.StatusUnauthorized, "missing or invalid X-API-Key", "api_key_required")
				return
			}

			// In private mode, require an authenticated user session or valid API key.
			if authMgr.AccessMode(ctx) == "private" && !hasSession && !hasKey {
				writeAuthError(w, http.StatusUnauthorized, "authentication required", "auth_required")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// APIKeyAuth is kept for backward compatibility in tests or simple API-key-only setups.
func APIKeyAuth(apiKey string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if apiKey == "" {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/health" || r.URL.Path == "/api/v1/config" {
				next.ServeHTTP(w, r)
				return
			}
			key := r.Header.Get("X-API-Key")
			if key == "" {
				key = r.URL.Query().Get("api_key")
			}
			if key != apiKey {
				writeAuthError(w, http.StatusUnauthorized, "missing or invalid X-API-Key", "api_key_required")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func writeAuthError(w http.ResponseWriter, status int, msg, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(`{"error":"` + msg + `","code":"` + code + `"}`))
}
