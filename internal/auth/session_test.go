package auth

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/netutil"
	"github.com/dml-labs/veyldock/internal/storage"
)

func openAuthTestEnv(t *testing.T, cfgMod func(*config.Config)) (*Manager, *storage.DB) {
	t.Helper()
	db, err := storage.Open(":memory:")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	cfg := &config.Config{
		HTTPPort:         8080,
		SMTPDomain:       "localhost",
		SMTPDomains:      []string{"localhost"},
		DefaultUserQuota: 10,
	}
	if cfgMod != nil {
		cfgMod(cfg)
	}
	mgr, err := NewManager(context.Background(), cfg, db.Users, db.Settings, netutil.NewIPResolver(nil))
	if err != nil {
		t.Fatalf("NewManager: %v", err)
	}
	return mgr, db
}

func TestManager_SetupAndLoginFlow(t *testing.T) {
	mgr, db := openAuthTestEnv(t, func(c *config.Config) {
		c.AdminSetupToken = "TEST-TOKEN-1234"
	})
	ctx := context.Background()

	if !mgr.NeedsSetup(ctx) {
		t.Fatal("expected NeedsSetup=true initially")
	}

	if _, err := mgr.CompleteSetup(ctx, "WRONG", "admin", "password123"); err == nil {
		t.Fatal("expected invalid setup token error")
	}

	u, err := mgr.CompleteSetup(ctx, "TEST-TOKEN-1234", "admin", "password123")
	if err != nil {
		t.Fatalf("CompleteSetup: %v", err)
	}
	if u.Role != domain.RoleAdmin {
		t.Errorf("role = %q, want admin", u.Role)
	}
	if mgr.NeedsSetup(ctx) {
		t.Error("expected NeedsSetup=false after setup")
	}

	su, err := mgr.Authenticate(ctx, "admin", "password123")
	if err != nil {
		t.Fatalf("Authenticate: %v", err)
	}
	if su.Username != "admin" || su.Role != domain.RoleAdmin {
		t.Errorf("unexpected session user: %+v", su)
	}

	// Cookie round-trip & token_version revocation on password update
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", nil)
	if err := mgr.IssueSessionCookie(rec, req, su); err != nil {
		t.Fatalf("IssueSessionCookie: %v", err)
	}

	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/auth/me", nil)
	for _, c := range rec.Result().Cookies() {
		req2.AddCookie(c)
	}
	resolved, ok := mgr.ResolveRequest(req2)
	if !ok || resolved.ID != u.ID {
		t.Fatalf("expected valid session, got ok=%v user=%+v", ok, resolved)
	}

	// Updating password increments token_version and invalidates old session cookie
	if err := db.Users.UpdatePassword(ctx, u.ID, "$2a$10$invalidatedhashvalueplaceholder"); err != nil {
		t.Fatalf("UpdatePassword: %v", err)
	}
	if _, ok := mgr.ResolveRequest(req2); ok {
		t.Error("expected old session cookie to be invalidated after password update")
	}
}
