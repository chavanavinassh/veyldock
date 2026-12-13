package handler

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"golang.org/x/crypto/bcrypt"

	"github.com/dml-labs/veyldock/internal/api/admin"
	"github.com/dml-labs/veyldock/internal/api/middleware"
	"github.com/dml-labs/veyldock/internal/auth"
	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/netutil"
	"github.com/dml-labs/veyldock/internal/outbound"
	"github.com/dml-labs/veyldock/internal/service"
)

// AuthHandler serves user authentication, 2FA (TOTP & Passkeys), invites, self-registration, and password resets.
type AuthHandler struct {
	cfg          *config.Config
	authMgr      *auth.Manager
	users        domain.UserRepository
	appPasswords domain.AppPasswordRepository
	invites      domain.InviteRepository
	resets       domain.ResetRepository
	twofa        domain.TwoFARepository
	outbound     *outbound.Service
	domains      *service.DomainService
	lockout      *admin.Lockout
	ipResolver   *netutil.IPResolver
	challenges   *auth.PasskeyChallengeStore
}

// SetAppPasswords attaches the repository used for IMAP/POP3/Submission application passwords.
func (h *AuthHandler) SetAppPasswords(repo domain.AppPasswordRepository) {
	h.appPasswords = repo
}

// SetSecurityServices attaches repositories and services for 2FA, Passkeys, invites, and password resets.
func (h *AuthHandler) SetSecurityServices(
	cfg *config.Config,
	invites domain.InviteRepository,
	resets domain.ResetRepository,
	twofa domain.TwoFARepository,
	outSvc *outbound.Service,
	domains *service.DomainService,
) {
	h.cfg = cfg
	h.invites = invites
	h.resets = resets
	h.twofa = twofa
	h.outbound = outSvc
	h.domains = domains
}

// NewAuthHandler constructs an AuthHandler.
func NewAuthHandler(
	authMgr *auth.Manager,
	users domain.UserRepository,
	lockout *admin.Lockout,
	ipResolver *netutil.IPResolver,
) *AuthHandler {
	return &AuthHandler{
		authMgr:    authMgr,
		users:      users,
		lockout:    lockout,
		ipResolver: ipResolver,
		challenges: auth.NewPasskeyChallengeStore(),
	}
}

func userPayload(su *auth.SessionUser) map[string]any {
	return map[string]any{
		"id":             su.ID,
		"username":       su.Username,
		"displayName":    su.DisplayName,
		"email":          su.Email,
		"role":           su.Role,
		"maxMailboxes":   su.MaxMailboxes,
		"allowedDomains": su.AllowedDomains,
		"isEnvAdmin":     su.IsEnvAdmin,
	}
}

// Me handles GET /api/v1/auth/me
func (h *AuthHandler) Me(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	resp := map[string]any{
		"authenticated":  ok,
		"accessMode":     h.authMgr.AccessMode(r.Context()),
		"signupMode":     h.authMgr.SignupMode(r.Context()),
		"setupRequired":  h.authMgr.NeedsSetup(r.Context()),
		"allowPermanent": h.authMgr.AllowPermanent(r.Context()),
	}
	if ok {
		resp["user"] = userPayload(su)
	}
	writeJSON(w, http.StatusOK, resp)
}

// Login handles POST /api/v1/auth/login
func (h *AuthHandler) Login(w http.ResponseWriter, r *http.Request) {
	ip := admin.ClientIP(r, h.ipResolver)
	if locked, remaining := h.lockout.IsLocked(ip); locked {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": admin.LockoutError(remaining),
			"code":  "locked_out",
		})
		return
	}

	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.Username == "" || body.Password == "" {
		writeError(w, http.StatusBadRequest, "username and password are required")
		return
	}

	su, err := h.authMgr.Authenticate(r.Context(), body.Username, body.Password)
	if err != nil {
		h.lockout.Record(ip)
		attempts := h.lockout.Attempts(ip)
		remaining := admin.MaxAttempts() - attempts
		slog.Info("AUDIT user_login_failed", "audit", true, "event", "user_login_failed", "username", body.Username, "ip", ip, "attempts", attempts)
		if remaining <= 0 {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{
				"error": admin.LockoutError(admin.LockoutWindow()),
				"code":  "locked_out",
			})
			return
		}
		msg := err.Error()
		if remaining <= 2 {
			msg += " (" + strconv.Itoa(remaining) + " attempt(s) left)"
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{
			"error": msg,
			"code":  "invalid_credentials",
		})
		return
	}

	h.lockout.Reset(ip)

	// Enforce 2FA challenge if DB user enabled TOTP or registered Passkeys.
	if !su.IsEnvAdmin && h.twofa != nil {
		totpCfg, _ := h.twofa.GetTOTP(r.Context(), su.ID)
		pks, _ := h.twofa.ListPasskeys(r.Context(), su.ID)
		totpActive := totpCfg != nil && totpCfg.Enabled
		passkeyActive := len(pks) > 0
		if totpActive || passkeyActive {
			dbUser, _ := h.users.FindByID(r.Context(), su.ID)
			ver := 1
			if dbUser != nil {
				ver = dbUser.TokenVersion
			}
			mfaToken, mErr := h.authMgr.IssueMFAToken(su.ID, ver)
			if mErr != nil {
				writeError(w, http.StatusInternalServerError, "failed to create 2FA challenge")
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"status":   "mfa_required",
				"mfaToken": mfaToken,
				"methods": map[string]bool{
					"totp":    totpActive,
					"passkey": passkeyActive,
				},
			})
			return
		}
	}

	if err := h.authMgr.IssueSessionCookie(w, r, su); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create session")
		return
	}
	slog.Info("AUDIT user_login_success", "audit", true, "event", "user_login_success", "username", su.Username, "role", su.Role, "ip", ip)

	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"user":   userPayload(su),
	})
}

// VerifyMFA handles POST /api/v1/auth/mfa/verify for completing TOTP or recovery code 2FA.
func (h *AuthHandler) VerifyMFA(w http.ResponseWriter, r *http.Request) {
	if h.twofa == nil {
		writeError(w, http.StatusServiceUnavailable, "2FA store unavailable")
		return
	}
	var body struct {
		MFAToken string `json:"mfaToken"`
		Code     string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	uid, tokenVer, err := h.authMgr.VerifyMFAToken(body.MFAToken)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	dbUser, err := h.users.FindByID(r.Context(), uid)
	if err != nil || dbUser == nil || !dbUser.IsActive || dbUser.TokenVersion != tokenVer {
		writeError(w, http.StatusUnauthorized, "invalid MFA session")
		return
	}
	totpCfg, _ := h.twofa.GetTOTP(r.Context(), uid)
	if totpCfg == nil || !totpCfg.Enabled {
		writeError(w, http.StatusBadRequest, "TOTP 2FA is not enabled for this user")
		return
	}

	ok := auth.VerifyTOTPCode(totpCfg.Secret, body.Code, time.Now().UTC())
	if !ok {
		matched, remaining := auth.ConsumeRecoveryCode(body.Code, totpCfg.RecoveryHashes)
		if !matched {
			writeError(w, http.StatusUnauthorized, "invalid authentication or recovery code")
			return
		}
		_ = h.twofa.UpdateRecoveryHashes(r.Context(), uid, remaining)
	}

	su, err := h.authMgr.IssueSessionForUserID(w, r, uid)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	slog.Info("AUDIT user_mfa_verified", "audit", true, "event", "user_mfa_verified", "username", su.Username, "ip", admin.ClientIP(r, h.ipResolver))
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"user":   userPayload(su),
	})
}

// Logout handles POST /api/v1/auth/logout
func (h *AuthHandler) Logout(w http.ResponseWriter, r *http.Request) {
	if su, ok := middleware.SessionUserFromContext(r.Context()); ok {
		slog.Info("AUDIT user_logout", "audit", true, "event", "user_logout", "username", su.Username, "ip", admin.ClientIP(r, h.ipResolver))
	}
	h.authMgr.ClearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// UpdateProfile handles PATCH /api/v1/auth/profile to update displayName & recovery email.
func (h *AuthHandler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	var body struct {
		DisplayName *string `json:"displayName"`
		Email       *string `json:"email"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	u, err := h.users.FindByID(r.Context(), su.ID)
	if err != nil || u == nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if body.DisplayName != nil {
		u.DisplayName = trimRunes(*body.DisplayName, 80)
	}
	if body.Email != nil {
		em := strings.ToLower(strings.TrimSpace(*body.Email))
		if em != "" {
			if _, pErr := mail.ParseAddress(em); pErr != nil {
				writeError(w, http.StatusBadRequest, "invalid recovery email address")
				return
			}
		}
		u.Email = em
	}
	if err := h.users.Update(r.Context(), u); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save profile")
		return
	}
	su.DisplayName = u.DisplayName
	su.Email = u.Email
	writeJSON(w, http.StatusOK, map[string]any{"user": userPayload(su)})
}

// ChangePassword handles POST /api/v1/auth/password for the signed-in user.
func (h *AuthHandler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "not signed in")
		return
	}
	if su.IsEnvAdmin {
		writeError(w, http.StatusForbidden, "env-managed admin password must be changed via ADMIN_PASSWORD env var")
		return
	}

	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
		ConfirmPassword string `json:"confirmPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if len(body.NewPassword) < 8 {
		writeError(w, http.StatusBadRequest, "new password must be at least 8 characters")
		return
	}
	if body.ConfirmPassword != "" && body.NewPassword != body.ConfirmPassword {
		writeError(w, http.StatusBadRequest, "passwords do not match")
		return
	}

	u, err := h.users.FindByID(r.Context(), su.ID)
	if err != nil || u == nil {
		writeError(w, http.StatusNotFound, "user not found")
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(body.CurrentPassword)); err != nil {
		writeError(w, http.StatusUnauthorized, "current password is incorrect")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(body.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}
	if err := h.users.UpdatePassword(r.Context(), u.ID, string(hash)); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update password")
		return
	}
	_ = h.authMgr.IssueSessionCookie(w, r, su)
	slog.Info("AUDIT user_password_changed", "audit", true, "event", "user_password_changed", "username", u.Username, "ip", admin.ClientIP(r, h.ipResolver))
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ── Self-Registration & Invite Links ──────────────────────────────────────────

// CheckInvite handles GET /api/v1/auth/invite/{token}
func (h *AuthHandler) CheckInvite(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(urlParam(r, "token"))
	if token == "" || h.invites == nil {
		writeError(w, http.StatusNotFound, "invite token not found")
		return
	}
	inv, err := h.invites.FindByTokenHash(r.Context(), auth.HashSecretToken(token))
	if err != nil || inv == nil || !inv.IsValid() {
		writeError(w, http.StatusNotFound, "invite link is invalid or expired")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"valid":          true,
		"email":          inv.Email,
		"role":           inv.Role,
		"maxMailboxes":   inv.MaxMailboxes,
		"allowedDomains": inv.AllowedDomains,
		"expiresAt":      inv.ExpiresAt,
	})
}

// Register handles POST /api/v1/auth/register (invite token or open self-registration).
func (h *AuthHandler) Register(w http.ResponseWriter, r *http.Request) {
	signupMode := h.authMgr.SignupMode(r.Context())
	if signupMode == domain.SignupModeDisabled {
		writeError(w, http.StatusForbidden, "self-registration is currently disabled; ask your administrator for an account")
		return
	}

	var body struct {
		Username    string `json:"username"`
		DisplayName string `json:"displayName"`
		Email       string `json:"email"`
		Password    string `json:"password"`
		InviteToken string `json:"inviteToken"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	var inv *domain.InviteToken
	tok := strings.TrimSpace(body.InviteToken)
	if tok != "" {
		if h.invites == nil {
			writeError(w, http.StatusBadRequest, "invites unavailable")
			return
		}
		var err error
		inv, err = h.invites.FindByTokenHash(r.Context(), auth.HashSecretToken(tok))
		if err != nil || inv == nil || !inv.IsValid() {
			writeError(w, http.StatusBadRequest, "invite link is invalid or has expired")
			return
		}
	} else if signupMode == domain.SignupModeInvite {
		writeError(w, http.StatusForbidden, "an invite link is required to create an account")
		return
	}

	username := strings.ToLower(strings.TrimSpace(body.Username))
	if err := domain.ValidateUsername(username); err != nil {
		writeError(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if len(body.Password) < 8 {
		writeError(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}
	emailAddr := strings.ToLower(strings.TrimSpace(body.Email))
	if emailAddr != "" {
		if _, err := mail.ParseAddress(emailAddr); err != nil {
			writeError(w, http.StatusBadRequest, "invalid recovery email address")
			return
		}
	}
	if inv != nil && inv.Email != "" && !strings.EqualFold(inv.Email, emailAddr) {
		writeError(w, http.StatusForbidden, "this invite is restricted to "+inv.Email)
		return
	}
	if existing, _ := h.users.FindByUsername(r.Context(), username); existing != nil {
		writeError(w, http.StatusConflict, "username is already taken")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(body.Password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}

	role := domain.RoleUser
	quota := 10
	if h.cfg != nil {
		quota = h.cfg.DefaultUserQuota
	}
	var allowedDomains []string
	if inv != nil {
		if inv.Role == domain.RoleAdmin || inv.Role == domain.RoleUser {
			role = inv.Role
		}
		quota = inv.MaxMailboxes
		allowedDomains = inv.AllowedDomains
	}

	u := &domain.User{
		ID:             uuid.NewString(),
		Username:       username,
		DisplayName:    coalesceNonEmptyStr(trimRunes(body.DisplayName, 80), username),
		Email:          emailAddr,
		PasswordHash:   string(hash),
		Role:           role,
		IsActive:       true,
		MaxMailboxes:   quota,
		AllowedDomains: allowedDomains,
		TokenVersion:   1,
	}
	if err := h.users.Create(r.Context(), u); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create user account")
		return
	}
	if inv != nil && h.invites != nil {
		_ = h.invites.IncrementUse(r.Context(), inv.ID)
	}

	su, err := h.authMgr.IssueSessionForUserID(w, r, u.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "account created, failed to sign in")
		return
	}
	slog.Info("AUDIT user_registered", "audit", true, "event", "user_registered", "username", u.Username, "invited", inv != nil, "ip", admin.ClientIP(r, h.ipResolver))
	writeJSON(w, http.StatusCreated, map[string]any{
		"status": "ok",
		"user":   userPayload(su),
	})
}

// ── Email Password Reset ──────────────────────────────────────────────────────

// ForgotPassword handles POST /api/v1/auth/forgot-password.
func (h *AuthHandler) ForgotPassword(w http.ResponseWriter, r *http.Request) {
	if h.resets == nil {
		writeError(w, http.StatusServiceUnavailable, "password reset store unavailable")
		return
	}
	var body struct {
		Identifier string `json:"identifier"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Identifier) == "" {
		writeError(w, http.StatusBadRequest, "username or email is required")
		return
	}

	ident := strings.ToLower(strings.TrimSpace(body.Identifier))
	_ = h.resets.DeleteExpired(r.Context())

	var user *domain.User
	if strings.Contains(ident, "@") {
		user, _ = h.users.FindByEmail(r.Context(), ident)
	}
	if user == nil {
		user, _ = h.users.FindByUsername(r.Context(), ident)
	}

	// Always return generic 200 to prevent username/email enumeration.
	if user != nil && user.IsActive && strings.TrimSpace(user.Email) != "" && h.outbound != nil {
		rawTok, _, tokHash, err := auth.GenerateURLToken("vdr_")
		if err == nil {
			_ = h.resets.Create(r.Context(), &domain.PasswordResetToken{
				UserID:    user.ID,
				TokenHash: tokHash,
				ExpiresAt: time.Now().UTC().Add(1 * time.Hour),
			})
			resetLink := h.buildPublicURL(r, "/login?reset="+rawTok)
			fromDomain := "veyldock.local"
			if h.domains != nil {
				fromDomain = h.domains.DefaultDomain()
			}
			relay, mode, _, _ := h.outbound.ResolveDelivery(r.Context(), "")
			if relay != nil {
				fromAddr := coalesceNonEmptyStr(relay.FromAddress, "noreply@"+fromDomain)
				msg := outbound.Message{
					FromAddr: fromAddr,
					FromName: "VeylDock Security",
					To:       user.Email,
					Subject:  "Reset your VeylDock password",
					TextBody: fmt.Sprintf("Hello %s,\n\nA password reset was requested for your VeylDock account (%s).\n\nOpen this link within 1 hour to choose a new password:\n%s\n\nIf you did not request this, you can safely ignore this email.\n", user.Username, user.Username, resetLink),
				}
				if prep, pErr := outbound.PrepareMessage(msg, relay.FromAddress, "VeylDock Security", nil); pErr == nil {
					if mode == domain.DeliveryModeDirectMX {
						_ = outbound.SendDirectMX(r.Context(), fromDomain, prep.EnvelopeFrom, prep.Recipients, prep.RawMIME)
					} else {
						_ = outbound.SendRawViaRelay(r.Context(), relay, prep.EnvelopeFrom, prep.Recipients, prep.RawMIME)
					}
				}
			}
		}
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"message": "If a matching account with a recovery email exists and outbound delivery is enabled, a reset link has been sent.",
	})
}

// ResetPassword handles POST /api/v1/auth/reset-password.
func (h *AuthHandler) ResetPassword(w http.ResponseWriter, r *http.Request) {
	if h.resets == nil {
		writeError(w, http.StatusServiceUnavailable, "password reset unavailable")
		return
	}
	var body struct {
		Token       string `json:"token"`
		NewPassword string `json:"newPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(body.Token) == "" {
		writeError(w, http.StatusBadRequest, "reset token is required")
		return
	}
	if len(body.NewPassword) < 8 {
		writeError(w, http.StatusBadRequest, "password must be at least 8 characters")
		return
	}

	tok, err := h.resets.FindByTokenHash(r.Context(), auth.HashSecretToken(body.Token))
	if err != nil || tok == nil || tok.UsedAt != nil || time.Now().UTC().After(tok.ExpiresAt) {
		writeError(w, http.StatusBadRequest, "reset token is invalid or has expired")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(body.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash password")
		return
	}
	if err := h.users.UpdatePassword(r.Context(), tok.UserID, string(hash)); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update password")
		return
	}
	_ = h.resets.MarkUsed(r.Context(), tok.ID)
	slog.Info("AUDIT user_password_reset", "audit", true, "event", "user_password_reset", "user_id", tok.UserID, "ip", admin.ClientIP(r, h.ipResolver))
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ── Two-Factor Authentication (TOTP + WebAuthn Passkeys) ─────────────────────

// SecurityOverview handles GET /api/v1/auth/security
func (h *AuthHandler) SecurityOverview(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	totpEnabled := false
	recoveryCount := 0
	passkeys := []*domain.WebAuthnCredential{}
	if h.twofa != nil {
		if t, _ := h.twofa.GetTOTP(r.Context(), su.ID); t != nil && t.Enabled {
			totpEnabled = true
			recoveryCount = len(t.RecoveryHashes)
		}
		if list, err := h.twofa.ListPasskeys(r.Context(), su.ID); err == nil && list != nil {
			passkeys = list
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"totpEnabled":   totpEnabled,
		"recoveryCount": recoveryCount,
		"passkeys":      passkeys,
	})
}

// BeginTOTPSetup handles POST /api/v1/auth/2fa/totp/setup
func (h *AuthHandler) BeginTOTPSetup(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin || h.twofa == nil {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	secret, err := auth.GenerateTOTPSecret()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate TOTP secret")
		return
	}
	if err := h.twofa.SaveTOTP(r.Context(), &domain.UserTOTP{
		UserID:  su.ID,
		Secret:  secret,
		Enabled: false,
	}); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save TOTP secret")
		return
	}
	issuer := "VeylDock"
	if h.domains != nil && h.domains.DefaultDomain() != "" && h.domains.DefaultDomain() != "localhost" {
		issuer = "VeylDock (" + h.domains.DefaultDomain() + ")"
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"secret":     secret,
		"otpauthUrl": auth.BuildOtpAuthURI(issuer, su.Username, secret),
	})
}

// EnableTOTP handles POST /api/v1/auth/2fa/totp/enable
func (h *AuthHandler) EnableTOTP(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin || h.twofa == nil {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	totpCfg, err := h.twofa.GetTOTP(r.Context(), su.ID)
	if err != nil || totpCfg == nil || totpCfg.Secret == "" {
		writeError(w, http.StatusBadRequest, "start TOTP setup first")
		return
	}
	if !auth.VerifyTOTPCode(totpCfg.Secret, body.Code, time.Now().UTC()) {
		writeError(w, http.StatusBadRequest, "invalid 6-digit verification code")
		return
	}
	plainCodes, hashes, err := auth.GenerateRecoveryCodes(8)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate recovery codes")
		return
	}
	now := time.Now().UTC()
	totpCfg.Enabled = true
	totpCfg.RecoveryHashes = hashes
	totpCfg.VerifiedAt = &now
	if err := h.twofa.SaveTOTP(r.Context(), totpCfg); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to enable TOTP")
		return
	}
	slog.Info("AUDIT totp_enabled", "audit", true, "event", "totp_enabled", "username", su.Username)
	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "enabled",
		"recoveryCodes": plainCodes,
	})
}

// DisableTOTP handles POST /api/v1/auth/2fa/totp/disable
func (h *AuthHandler) DisableTOTP(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin || h.twofa == nil {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	u, _ := h.users.FindByID(r.Context(), su.ID)
	if u == nil || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(body.Password)) != nil {
		writeError(w, http.StatusUnauthorized, "password is incorrect")
		return
	}
	if err := h.twofa.DeleteTOTP(r.Context(), su.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to disable TOTP")
		return
	}
	slog.Info("AUDIT totp_disabled", "audit", true, "event", "totp_disabled", "username", su.Username)
	writeJSON(w, http.StatusOK, map[string]string{"status": "disabled"})
}

// BeginPasskeyRegister handles POST /api/v1/auth/passkeys/register/begin
func (h *AuthHandler) BeginPasskeyRegister(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin || h.twofa == nil {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	chalID, chalB64, err := h.challenges.CreateChallenge(su.ID, "register")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create WebAuthn challenge")
		return
	}
	existing, _ := h.twofa.ListPasskeys(r.Context(), su.ID)
	exclude := make([]string, 0, len(existing))
	for _, c := range existing {
		exclude = append(exclude, c.CredentialID)
	}
	rpID := resolveRPID(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"challengeId":        chalID,
		"challenge":          chalB64,
		"rpId":               rpID,
		"rpName":             "VeylDock",
		"userId":             su.ID,
		"username":           su.Username,
		"displayName":        coalesceNonEmptyStr(su.DisplayName, su.Username),
		"excludeCredentials": exclude,
	})
}

// FinishPasskeyRegister handles POST /api/v1/auth/passkeys/register/finish
func (h *AuthHandler) FinishPasskeyRegister(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin || h.twofa == nil {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	var body struct {
		Name              string   `json:"name"`
		ChallengeID       string   `json:"challengeId"`
		ClientDataJSON    string   `json:"clientDataJSON"`
		AttestationObject string   `json:"attestationObject"`
		Transports        []string `json:"transports"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	chal, boundUID, valid := h.challenges.ConsumeChallenge(body.ChallengeID, "register")
	if !valid || boundUID != su.ID {
		writeError(w, http.StatusBadRequest, "passkey registration challenge expired or invalid")
		return
	}
	rpID := resolveRPID(r)
	att, err := auth.VerifyPasskeyRegistration(chal, rpID, r.Host, body.ClientDataJSON, body.AttestationObject)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	name := trimRunes(body.Name, 60)
	if name == "" {
		name = "Passkey"
	}
	cred := &domain.WebAuthnCredential{
		ID:           uuid.NewString(),
		UserID:       su.ID,
		Name:         name,
		CredentialID: att.CredentialIDB64,
		Algorithm:    att.Algorithm,
		PublicKeyPEM: att.PublicKeyPEM,
		SignCount:    att.SignCount,
		Transports:   body.Transports,
	}
	if err := h.twofa.AddPasskey(r.Context(), cred); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to store passkey")
		return
	}
	slog.Info("AUDIT passkey_registered", "audit", true, "event", "passkey_registered", "username", su.Username, "name", cred.Name)
	writeJSON(w, http.StatusCreated, map[string]any{"passkey": cred})
}

// DeletePasskey handles DELETE /api/v1/auth/passkeys/{id}
func (h *AuthHandler) DeletePasskey(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin || h.twofa == nil {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "passkey id required")
		return
	}
	if err := h.twofa.DeletePasskey(r.Context(), su.ID, id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete passkey")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// BeginPasskeyLogin handles POST /api/v1/auth/passkeys/login/begin
func (h *AuthHandler) BeginPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	if h.twofa == nil {
		writeError(w, http.StatusServiceUnavailable, "passkeys unavailable")
		return
	}
	var body struct {
		Username string `json:"username"`
		MFAToken string `json:"mfaToken"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)

	var targetUID string
	if body.MFAToken != "" {
		uid, _, err := h.authMgr.VerifyMFAToken(body.MFAToken)
		if err != nil {
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		targetUID = uid
	} else if uname := strings.ToLower(strings.TrimSpace(body.Username)); uname != "" {
		if u, _ := h.users.FindByUsername(r.Context(), uname); u != nil {
			targetUID = u.ID
		}
	}

	var allowCreds []string
	if targetUID != "" {
		if creds, err := h.twofa.ListPasskeys(r.Context(), targetUID); err == nil {
			for _, c := range creds {
				allowCreds = append(allowCreds, c.CredentialID)
			}
		}
	}

	chalID, chalB64, err := h.challenges.CreateChallenge(targetUID, "login")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create WebAuthn login challenge")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"challengeId":      chalID,
		"challenge":        chalB64,
		"rpId":             resolveRPID(r),
		"allowCredentials": allowCreds,
	})
}

// FinishPasskeyLogin handles POST /api/v1/auth/passkeys/login/finish
func (h *AuthHandler) FinishPasskeyLogin(w http.ResponseWriter, r *http.Request) {
	if h.twofa == nil {
		writeError(w, http.StatusServiceUnavailable, "passkeys unavailable")
		return
	}
	var body struct {
		ChallengeID       string `json:"challengeId"`
		CredentialID      string `json:"credentialId"`
		ClientDataJSON    string `json:"clientDataJSON"`
		AuthenticatorData string `json:"authenticatorData"`
		Signature         string `json:"signature"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	chal, boundUID, valid := h.challenges.ConsumeChallenge(body.ChallengeID, "login")
	if !valid {
		writeError(w, http.StatusBadRequest, "passkey login challenge expired or invalid")
		return
	}
	cred, err := h.twofa.FindPasskeyByCredentialID(r.Context(), strings.TrimSpace(body.CredentialID))
	if err != nil || cred == nil {
		writeError(w, http.StatusUnauthorized, "unrecognized passkey credential")
		return
	}
	if boundUID != "" && cred.UserID != boundUID {
		writeError(w, http.StatusUnauthorized, "passkey does not belong to this account")
		return
	}

	newCount, err := auth.VerifyPasskeyAssertion(
		chal, resolveRPID(r), r.Host,
		cred.PublicKeyPEM, cred.SignCount,
		body.ClientDataJSON, body.AuthenticatorData, body.Signature,
	)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	_ = h.twofa.UpdatePasskeyCounter(r.Context(), cred.ID, newCount, time.Now().UTC())

	su, err := h.authMgr.IssueSessionForUserID(w, r, cred.UserID)
	if err != nil {
		writeError(w, http.StatusUnauthorized, err.Error())
		return
	}
	slog.Info("AUDIT passkey_login_success", "audit", true, "event", "passkey_login_success", "username", su.Username, "ip", admin.ClientIP(r, h.ipResolver))
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ok",
		"user":   userPayload(su),
	})
}

// ── App Passwords (IMAP / POP3 / SMTP Submission) ─────────────────────────────

// ListAppPasswords handles GET /api/v1/auth/app-passwords for the signed-in DB user.
func (h *AuthHandler) ListAppPasswords(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	if h.appPasswords == nil {
		writeJSON(w, http.StatusOK, map[string]any{"appPasswords": []*domain.AppPassword{}})
		return
	}
	list, err := h.appPasswords.ListByUser(r.Context(), su.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load app passwords")
		return
	}
	if list == nil {
		list = []*domain.AppPassword{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"appPasswords": list})
}

// CreateAppPassword handles POST /api/v1/auth/app-passwords and returns the plaintext token once.
func (h *AuthHandler) CreateAppPassword(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	if h.appPasswords == nil {
		writeError(w, http.StatusServiceUnavailable, "app passwords store unavailable")
		return
	}
	var body struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}
	if len([]rune(name)) > 60 {
		name = string([]rune(name)[:60])
	}
	rec, rawToken, err := h.appPasswords.Create(r.Context(), su.ID, name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate app password")
		return
	}
	slog.Info("AUDIT app_password_created", "audit", true, "event", "app_password_created", "username", su.Username, "name", rec.Name, "ip", admin.ClientIP(r, h.ipResolver))
	writeJSON(w, http.StatusCreated, map[string]any{
		"appPassword": rec,
		"token":       rawToken,
	})
}

// DeleteAppPassword handles DELETE /api/v1/auth/app-passwords/{id}.
func (h *AuthHandler) DeleteAppPassword(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok || su.IsEnvAdmin {
		writeError(w, http.StatusUnauthorized, "user authentication required")
		return
	}
	if h.appPasswords == nil {
		writeError(w, http.StatusServiceUnavailable, "app passwords store unavailable")
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "app password id required")
		return
	}
	if err := h.appPasswords.Delete(r.Context(), su.ID, id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to revoke app password")
		return
	}
	slog.Info("AUDIT app_password_revoked", "audit", true, "event", "app_password_revoked", "username", su.Username, "id", id, "ip", admin.ClientIP(r, h.ipResolver))
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *AuthHandler) buildPublicURL(r *http.Request, pathAndQuery string) string {
	if h.cfg != nil && h.cfg.PublicBaseURL != "" {
		return strings.TrimRight(h.cfg.PublicBaseURL, "/") + pathAndQuery
	}
	scheme := "http"
	if h.ipResolver != nil && h.ipResolver.IsHTTPS(r) {
		scheme = "https"
	} else if strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := r.Host
	if host == "" {
		host = "localhost:8080"
	}
	return fmt.Sprintf("%s://%s%s", scheme, host, pathAndQuery)
}

func resolveRPID(r *http.Request) string {
	host := strings.TrimSpace(r.Host)
	if host == "" {
		return "localhost"
	}
	if idx := strings.LastIndexByte(host, ':'); idx > 0 {
		host = host[:idx]
	}
	return strings.ToLower(strings.Trim(host, "[]"))
}

func coalesceNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
