// Package admin implements the VeylDock admin panel: RBAC admin middleware,
// brute-force lockout, user/domain management, and REST handlers.
package admin

import (
	"net/http"

	"github.com/dml-labs/veyldock/internal/domain"
)

// HasValidAdminSession reports whether r carries a valid authenticated admin session cookie.
func (h *Handler) HasValidAdminSession(r *http.Request) bool {
	su, ok := h.authMgr.ResolveRequest(r)
	return ok && su.Role == domain.RoleAdmin
}

// RequireAuth is HTTP middleware that validates an admin session cookie.
// Returns 503 (needs_setup) when no admin exists; 401 when unauthenticated;
// 403 when authenticated as a non-admin user.
func (h *Handler) RequireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.NeedsSetup(r) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"Admin setup not complete.","code":"needs_setup"}`))
			return
		}
		su, ok := h.authMgr.ResolveRequest(r)
		if !ok {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"Not signed in. Please log in to access the admin panel.","code":"no_session"}`))
			return
		}
		if su.Role != domain.RoleAdmin {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"Administrator privileges required.","code":"forbidden"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}
