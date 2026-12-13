// Package auth implements unified session authentication, password hashing,
// role-based access control, and setup token management for VeylDock.
package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/netutil"
	"github.com/dml-labs/veyldock/internal/storage"
)

const (
	SessionCookieName = "veyldock_session"
	SessionTTL        = 7 * 24 * time.Hour
	AdminSessionTTL   = 24 * time.Hour
	EnvAdminID        = "__env_admin__"
)

// SessionUser represents the authenticated principal for an HTTP/WS request.
type SessionUser struct {
	ID             string
	Username       string
	DisplayName    string
	Email          string
	Role           string
	MaxMailboxes   int
	AllowedDomains []string
	IsEnvAdmin     bool
}

// CanUseDomain reports whether the authenticated user is allowed to use dom.
func (u *SessionUser) CanUseDomain(dom string) bool {
	if u == nil || u.IsEnvAdmin || len(u.AllowedDomains) == 0 {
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

type sessionTokenPayload struct {
	UID  string `json:"uid"`
	Role string `json:"role"`
	Ver  int    `json:"ver"`
	Env  bool   `json:"env,omitempty"`
	Exp  int64  `json:"exp"`
}

// Manager coordinates user authentication, HMAC-signed cookies, and runtime access mode.
type Manager struct {
	cfg        *config.Config
	users      domain.UserRepository
	settings   *storage.SettingsStore
	ipResolver *netutil.IPResolver
	secret     []byte

	envHashMu sync.RWMutex
	envHash   []byte
	envVer    string

	setupMu    sync.Mutex
	setupToken string
}

// NewManager initializes the auth manager, migrates any legacy single-admin hash
// into the users table, and prepares the setup token if no admin exists yet.
func NewManager(
	ctx context.Context,
	cfg *config.Config,
	users domain.UserRepository,
	settings *storage.SettingsStore,
	ipResolver *netutil.IPResolver,
) (*Manager, error) {
	secretStr, err := settings.EnsureSessionSecret(ctx, cfg.SessionSecret)
	if err != nil {
		return nil, err
	}

	m := &Manager{
		cfg:        cfg,
		users:      users,
		settings:   settings,
		ipResolver: ipResolver,
		secret:     []byte(secretStr),
	}

	// Seed initial access_mode & signup_mode settings if configured via env and not yet saved.
	if _, ok, _ := settings.Get(ctx, storage.KeyAccessMode); !ok {
		initial := cfg.AccessMode
		if initial == "" {
			initial = "public"
		}
		_ = settings.Set(ctx, storage.KeyAccessMode, initial)
	}
	if _, ok, _ := settings.Get(ctx, storage.KeyAllowPermanent); !ok {
		_ = settings.Set(ctx, storage.KeyAllowPermanent, "true")
	}
	if _, ok, _ := settings.Get(ctx, storage.KeySignupMode); !ok {
		initialSignup := cfg.SignupMode
		if initialSignup == "" {
			initialSignup = domain.SignupModeDisabled
		}
		_ = settings.Set(ctx, storage.KeySignupMode, initialSignup)
	}

	if cfg.AdminPassword != "" {
		var hash []byte
		if isBcryptHash(cfg.AdminPassword) {
			hash = []byte(cfg.AdminPassword)
		} else {
			h, err := bcrypt.GenerateFromPassword([]byte(cfg.AdminPassword), bcrypt.DefaultCost)
			if err != nil {
				return nil, fmt.Errorf("hash ADMIN_PASSWORD: %w", err)
			}
			hash = h
		}
		sum := sha256.Sum256(hash)
		m.envHash = hash
		m.envVer = hex.EncodeToString(sum[:8])
	} else {
		// Migrate legacy single-admin password hash from settings table if present.
		adminCount, _ := users.CountActiveAdmins(ctx)
		if adminCount == 0 {
			if legacyHash, ok, _ := settings.Get(ctx, storage.KeyAdminPasswordHash); ok && legacyHash != "" {
				_ = users.Create(ctx, &domain.User{
					ID:           uuid.NewString(),
					Username:     "admin",
					DisplayName:  "Administrator",
					PasswordHash: legacyHash,
					Role:         domain.RoleAdmin,
					IsActive:     true,
					MaxMailboxes: 0,
					TokenVersion: 1,
				})
			}
		}
	}

	// Generate or load setup token when no admin is configured yet.
	if m.NeedsSetup(ctx) {
		tok := strings.TrimSpace(cfg.AdminSetupToken)
		if tok == "" {
			tok = generateSetupToken()
		}
		m.setupToken = tok
	}

	return m, nil
}

// SetupToken returns the one-time setup token (empty if setup is already complete).
func (m *Manager) SetupToken() string {
	m.setupMu.Lock()
	defer m.setupMu.Unlock()
	return m.setupToken
}

// NeedsSetup reports whether no active admin exists (neither ADMIN_PASSWORD env nor DB admin).
func (m *Manager) NeedsSetup(ctx context.Context) bool {
	if m.cfg.AdminPassword != "" {
		return false
	}
	n, err := m.users.CountActiveAdmins(ctx)
	if err != nil {
		return true
	}
	return n == 0
}

// EnvAdminOverride reports whether ADMIN_PASSWORD env var manages the super-admin.
func (m *Manager) EnvAdminOverride() bool {
	return m.cfg.AdminPassword != ""
}

// AccessMode returns the live access mode ("public" or "private").
func (m *Manager) AccessMode(ctx context.Context) string {
	if v, ok, _ := m.settings.Get(ctx, storage.KeyAccessMode); ok {
		if v == "private" || v == "public" {
			return v
		}
	}
	if m.cfg.AccessMode == "private" {
		return "private"
	}
	return "public"
}

// SetAccessMode persists the runtime access mode ("public" or "private").
func (m *Manager) SetAccessMode(ctx context.Context, mode string) error {
	if mode != "public" && mode != "private" {
		return errors.New("access mode must be 'public' or 'private'")
	}
	return m.settings.Set(ctx, storage.KeyAccessMode, mode)
}

// AllowPermanent returns whether logged-in users can create permanent (non-expiring) mailboxes.
func (m *Manager) AllowPermanent(ctx context.Context) bool {
	if v, ok, _ := m.settings.Get(ctx, storage.KeyAllowPermanent); ok {
		return v == "true"
	}
	return true
}

// SetAllowPermanent persists whether logged-in users can create permanent mailboxes.
func (m *Manager) SetAllowPermanent(ctx context.Context, allow bool) error {
	v := "false"
	if allow {
		v = "true"
	}
	return m.settings.Set(ctx, storage.KeyAllowPermanent, v)
}

// SignupMode returns the live self-registration mode ("disabled", "invite", or "open").
func (m *Manager) SignupMode(ctx context.Context) string {
	if v, ok, _ := m.settings.Get(ctx, storage.KeySignupMode); ok {
		switch v {
		case domain.SignupModeDisabled, domain.SignupModeInvite, domain.SignupModeOpen:
			return v
		}
	}
	if m.cfg.SignupMode == domain.SignupModeInvite || m.cfg.SignupMode == domain.SignupModeOpen {
		return m.cfg.SignupMode
	}
	return domain.SignupModeDisabled
}

// SetSignupMode persists the runtime self-registration policy ("disabled", "invite", or "open").
func (m *Manager) SetSignupMode(ctx context.Context, mode string) error {
	switch mode {
	case domain.SignupModeDisabled, domain.SignupModeInvite, domain.SignupModeOpen:
		return m.settings.Set(ctx, storage.KeySignupMode, mode)
	default:
		return errors.New("signup mode must be 'disabled', 'invite', or 'open'")
	}
}

// IssueSessionForUserID loads a user by ID, verifies they are active, and issues a session cookie.
func (m *Manager) IssueSessionForUserID(w http.ResponseWriter, r *http.Request, userID string) (*SessionUser, error) {
	u, err := m.users.FindByID(r.Context(), userID)
	if err != nil || u == nil {
		return nil, errors.New("user not found")
	}
	if !u.IsActive {
		return nil, errors.New("account is disabled — contact an administrator")
	}
	_ = m.users.UpdateLastLogin(r.Context(), u.ID, time.Now().UTC())
	su := toSessionUser(u)
	if err := m.IssueSessionCookie(w, r, su); err != nil {
		return nil, err
	}
	return su, nil
}

// Secret returns a copy of the active HMAC / encryption secret bytes.
func (m *Manager) Secret() []byte {
	return append([]byte(nil), m.secret...)
}

// CompleteSetup validates the setup token and creates the initial admin user.
func (m *Manager) CompleteSetup(ctx context.Context, setupToken, username, password string) (*domain.User, error) {
	if m.EnvAdminOverride() {
		return nil, errors.New("admin password is managed via ADMIN_PASSWORD environment variable")
	}

	m.setupMu.Lock()
	defer m.setupMu.Unlock()

	if !m.NeedsSetup(ctx) {
		return nil, errors.New("admin account is already configured")
	}
	if m.setupToken != "" && !hmac.Equal([]byte(strings.TrimSpace(setupToken)), []byte(m.setupToken)) {
		return nil, errors.New("invalid setup token")
	}

	username = strings.ToLower(strings.TrimSpace(username))
	if username == "" {
		username = "admin"
	}
	if err := domain.ValidateUsername(username); err != nil {
		return nil, err
	}
	if len(password) < 8 {
		return nil, errors.New("password must be at least 8 characters")
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, err
	}

	u := &domain.User{
		ID:           uuid.NewString(),
		Username:     username,
		DisplayName:  "Administrator",
		PasswordHash: string(hash),
		Role:         domain.RoleAdmin,
		IsActive:     true,
		MaxMailboxes: 0,
		TokenVersion: 1,
	}
	if err := m.users.Create(ctx, u); err != nil {
		return nil, err
	}
	m.setupToken = ""
	return u, nil
}

// Authenticate verifies username + password against DB users or the ADMIN_PASSWORD env override.
func (m *Manager) Authenticate(ctx context.Context, username, password string) (*SessionUser, error) {
	username = strings.ToLower(strings.TrimSpace(username))
	if password == "" {
		return nil, errors.New("password cannot be empty")
	}

	// Check env-managed admin if username is empty or "admin".
	if m.cfg.AdminPassword != "" && (username == "" || username == "admin") {
		m.envHashMu.RLock()
		hash := m.envHash
		m.envHashMu.RUnlock()
		if len(hash) > 0 && bcrypt.CompareHashAndPassword(hash, []byte(password)) == nil {
			return &SessionUser{
				ID:          EnvAdminID,
				Username:    "admin",
				DisplayName: "Administrator",
				Role:        domain.RoleAdmin,
				IsEnvAdmin:  true,
			}, nil
		}
	}

	if username == "" {
		// Backward-compatible admin login without username: try "admin" first,
		// or check active admin if only one exists.
		if u, _ := m.users.FindByUsername(ctx, "admin"); u != nil && u.IsActive && u.Role == domain.RoleAdmin {
			if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) == nil {
				_ = m.users.UpdateLastLogin(ctx, u.ID, time.Now().UTC())
				return toSessionUser(u), nil
			}
			return nil, errors.New("invalid credentials")
		}
		admins, _, err := m.users.List(ctx, "", domain.RoleAdmin, 10, 0)
		if err == nil {
			for _, u := range admins {
				if u.IsActive && bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)) == nil {
					_ = m.users.UpdateLastLogin(ctx, u.ID, time.Now().UTC())
					return toSessionUser(u), nil
				}
			}
		}
		return nil, errors.New("invalid credentials")
	}

	u, err := m.users.FindByUsername(ctx, username)
	if err != nil || u == nil {
		return nil, errors.New("invalid credentials")
	}
	if !u.IsActive {
		return nil, errors.New("account is disabled — contact an administrator")
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(password)); err != nil {
		return nil, errors.New("invalid credentials")
	}
	_ = m.users.UpdateLastLogin(ctx, u.ID, time.Now().UTC())
	return toSessionUser(u), nil
}

// IssueSessionCookie signs and attaches an HttpOnly session cookie for su.
func (m *Manager) IssueSessionCookie(w http.ResponseWriter, r *http.Request, su *SessionUser) error {
	ttl := SessionTTL
	if su.Role == domain.RoleAdmin {
		ttl = AdminSessionTTL
	}
	ver := 1
	if su.IsEnvAdmin {
		// Tie env-admin session version to current env password hash prefix.
		ver = hashStringCode(m.envVer)
	} else if su.ID != "" {
		if dbUser, err := m.users.FindByID(r.Context(), su.ID); err == nil && dbUser != nil {
			ver = dbUser.TokenVersion
		}
	}

	payload := sessionTokenPayload{
		UID:  su.ID,
		Role: su.Role,
		Ver:  ver,
		Env:  su.IsEnvAdmin,
		Exp:  time.Now().Add(ttl).Unix(),
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	encoded := base64.RawURLEncoding.EncodeToString(raw)
	sig := m.sign(encoded)

	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    encoded + "." + sig,
		Path:     "/",
		HttpOnly: true,
		Secure:   m.ipResolver.IsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(ttl.Seconds()),
	})
	return nil
}

// ClearSessionCookie expires the session cookie.
func (m *Manager) ClearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     SessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   m.ipResolver.IsHTTPS(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// ResolveRequest verifies the session cookie on r and returns the live SessionUser.
func (m *Manager) ResolveRequest(r *http.Request) (*SessionUser, bool) {
	c, err := r.Cookie(SessionCookieName)
	if err != nil || c.Value == "" {
		return nil, false
	}
	parts := strings.SplitN(c.Value, ".", 2)
	if len(parts) != 2 {
		return nil, false
	}
	expected := m.sign(parts[0])
	if !hmac.Equal([]byte(expected), []byte(parts[1])) {
		return nil, false
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return nil, false
	}
	var p sessionTokenPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, false
	}
	if time.Now().Unix() > p.Exp {
		return nil, false
	}

	if p.Env {
		if m.cfg.AdminPassword == "" || p.Ver != hashStringCode(m.envVer) {
			return nil, false
		}
		return &SessionUser{
			ID:          EnvAdminID,
			Username:    "admin",
			DisplayName: "Administrator",
			Role:        domain.RoleAdmin,
			IsEnvAdmin:  true,
		}, true
	}

	u, err := m.users.FindByID(r.Context(), p.UID)
	if err != nil || u == nil || !u.IsActive || u.TokenVersion != p.Ver {
		return nil, false
	}
	return toSessionUser(u), true
}

// HasValidAPIKey checks whether r carries the configured global X-API-Key header or ?api_key query param.
func (m *Manager) HasValidAPIKey(r *http.Request) bool {
	if m.cfg.APIKey == "" {
		return false
	}
	key := r.Header.Get("X-API-Key")
	if key == "" {
		key = r.URL.Query().Get("api_key")
	}
	return key != "" && hmac.Equal([]byte(key), []byte(m.cfg.APIKey))
}

func (m *Manager) sign(data string) string {
	mac := hmac.New(sha256.New, m.secret)
	mac.Write([]byte(data))
	return hex.EncodeToString(mac.Sum(nil))
}

func toSessionUser(u *domain.User) *SessionUser {
	return &SessionUser{
		ID:             u.ID,
		Username:       u.Username,
		DisplayName:    u.DisplayName,
		Email:          u.Email,
		Role:           u.Role,
		MaxMailboxes:   u.MaxMailboxes,
		AllowedDomains: u.AllowedDomains,
	}
}

func isBcryptHash(s string) bool {
	return strings.HasPrefix(s, "$2a$") ||
		strings.HasPrefix(s, "$2b$") ||
		strings.HasPrefix(s, "$2y$")
}

func hashStringCode(s string) int {
	h := 0
	for i := 0; i < len(s); i++ {
		h = h*31 + int(s[i])
	}
	if h <= 0 {
		h = -h + 1
	}
	return h
}

func generateSetupToken() string {
	const alphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return fmt.Sprintf("MT-%d", time.Now().UnixNano())
	}
	var sb strings.Builder
	for i, b := range buf {
		if i > 0 && i%4 == 0 {
			sb.WriteByte('-')
		}
		sb.WriteByte(alphabet[int(b)%len(alphabet)])
	}
	return sb.String()
}

// PrintSetupBanner writes the first-run setup token clearly to stderr so operators
// running Docker or systemd can immediately find it in container/service logs.
func (m *Manager) PrintSetupBanner() {
	tok := m.SetupToken()
	if tok == "" {
		return
	}
	fmt.Fprintf(os.Stderr, "\n"+
		"╔══════════════════════════════════════════════════════════════╗\n"+
		"║  VeylDock First-Run Admin Setup Required                     ║\n"+
		"║  Open /admin/setup and enter token: %-24s ║\n"+
		"╚══════════════════════════════════════════════════════════════╝\n\n", tok)
}
