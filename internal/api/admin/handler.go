package admin

import (
	"context"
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

	"github.com/dml-labs/veyldock/internal/auth"
	"github.com/dml-labs/veyldock/internal/backup"
	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/logbuf"
	"github.com/dml-labs/veyldock/internal/metrics"
	"github.com/dml-labs/veyldock/internal/netutil"
	"github.com/dml-labs/veyldock/internal/objstore"
	"github.com/dml-labs/veyldock/internal/outbound"
	"github.com/dml-labs/veyldock/internal/service"
	"github.com/dml-labs/veyldock/internal/spam"
	"github.com/dml-labs/veyldock/internal/storage"
)

// Handler holds dependencies for all admin REST endpoints.
type Handler struct {
	cfg        *config.Config
	db         *storage.DB
	mailboxes  domain.MailboxRepository
	emails     domain.EmailRepository
	users      domain.UserRepository
	domains    *service.DomainService
	authMgr    *auth.Manager
	ring       *logbuf.RingBuffer
	lockout    *Lockout
	ipResolver *netutil.IPResolver
	outbound   *outbound.Service
	s3         *objstore.Client
	spamFilter *spam.Filter
	backupMgr  *backup.Manager
}

// SetOutbound attaches the outbound delivery & retry queue service to the admin handler.
func (h *Handler) SetOutbound(svc *outbound.Service) {
	h.outbound = svc
}

// SetInfrastructure attaches S3 object storage, inbound spam protection, and backup management.
func (h *Handler) SetInfrastructure(s3 *objstore.Client, spamFilter *spam.Filter, backupMgr *backup.Manager) {
	h.s3 = s3
	h.spamFilter = spamFilter
	h.backupMgr = backupMgr
}

// NewHandler constructs an admin Handler.
func NewHandler(
	cfg *config.Config,
	db *storage.DB,
	mailboxes domain.MailboxRepository,
	emails domain.EmailRepository,
	users domain.UserRepository,
	domains *service.DomainService,
	authMgr *auth.Manager,
	ring *logbuf.RingBuffer,
	lockout *Lockout,
	ipResolver *netutil.IPResolver,
) *Handler {
	return &Handler{
		cfg:        cfg,
		db:         db,
		mailboxes:  mailboxes,
		emails:     emails,
		users:      users,
		domains:    domains,
		authMgr:    authMgr,
		ring:       ring,
		lockout:    lockout,
		ipResolver: ipResolver,
	}
}

// NeedsSetup reports whether initial admin setup is still required.
func (h *Handler) NeedsSetup(r *http.Request) bool {
	ctx := context.Background()
	if r != nil {
		ctx = r.Context()
	}
	return h.authMgr.NeedsSetup(ctx)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (h *Handler) audit(r *http.Request, event string, extra ...any) {
	attrs := []any{
		"audit", true,
		"event", event,
		"ip", ClientIP(r, h.ipResolver),
	}
	if su, ok := h.authMgr.ResolveRequest(r); ok {
		attrs = append(attrs, "actor", su.Username)
	}
	attrs = append(attrs, extra...)
	slog.Info("AUDIT "+event, attrs...)
}

// SetupStatus handles GET /admin/api/setup-status
func (h *Handler) SetupStatus(w http.ResponseWriter, r *http.Request) {
	needsSetup := h.authMgr.NeedsSetup(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{
		"needsSetup":         needsSetup,
		"authenticated":      !needsSetup && h.HasValidAdminSession(r),
		"envOverride":        h.authMgr.EnvAdminOverride(),
		"requiresSetupToken": h.authMgr.SetupToken() != "",
		"accessMode":         h.authMgr.AccessMode(r.Context()),
		"signupMode":         h.authMgr.SignupMode(r.Context()),
		"defaultDomain":      h.domains.DefaultDomain(),
	})
}

// Setup handles POST /admin/api/setup
func (h *Handler) Setup(w http.ResponseWriter, r *http.Request) {
	if h.authMgr.EnvAdminOverride() {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "Admin password is managed via the ADMIN_PASSWORD environment variable. Remove it to use the browser setup wizard.",
			"code":  "env_override",
		})
		return
	}
	if !h.authMgr.NeedsSetup(r.Context()) {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error": "Admin account is already configured.",
			"code":  "already_configured",
		})
		return
	}

	var body struct {
		SetupToken      string `json:"setupToken"`
		Username        string `json:"username"`
		Password        string `json:"password"`
		ConfirmPassword string `json:"confirmPassword"`
		AccessMode      string `json:"accessMode"`
		SignupMode      string `json:"signupMode"`
		InitialDomain   string `json:"initialDomain"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request.", "code": "bad_request"})
		return
	}
	if body.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Password cannot be empty.", "code": "empty_password"})
		return
	}
	if len(body.Password) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Password must be at least 8 characters.", "code": "too_short"})
		return
	}
	if body.ConfirmPassword != "" && body.Password != body.ConfirmPassword {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Passwords do not match.", "code": "mismatch"})
		return
	}

	u, err := h.authMgr.CompleteSetup(r.Context(), body.SetupToken, body.Username, body.Password)
	if err != nil {
		status := http.StatusBadRequest
		code := "setup_error"
		if strings.Contains(err.Error(), "setup token") {
			status = http.StatusUnauthorized
			code = "invalid_setup_token"
		}
		writeJSON(w, status, map[string]string{"error": err.Error(), "code": code})
		return
	}

	if body.AccessMode == "public" || body.AccessMode == "private" {
		_ = h.authMgr.SetAccessMode(r.Context(), body.AccessMode)
	}
	if body.SignupMode != "" {
		_ = h.authMgr.SetSignupMode(r.Context(), body.SignupMode)
	}
	if strings.TrimSpace(body.InitialDomain) != "" {
		_, _ = h.domains.Add(r.Context(), body.InitialDomain, false, true, "Added during initial setup")
	}

	su := &auth.SessionUser{
		ID:           u.ID,
		Username:     u.Username,
		DisplayName:  u.DisplayName,
		Role:         u.Role,
		MaxMailboxes: u.MaxMailboxes,
	}
	_ = h.authMgr.IssueSessionCookie(w, r, su)
	h.audit(r, "setup_complete", "username", u.Username)
	writeJSON(w, http.StatusOK, map[string]string{
		"status":   "ok",
		"username": u.Username,
	})
}

// ChangePassword handles POST /admin/api/change-password
func (h *Handler) ChangePassword(w http.ResponseWriter, r *http.Request) {
	su, ok := h.authMgr.ResolveRequest(r)
	if !ok {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "Unauthorized", "code": "no_session"})
		return
	}
	if su.IsEnvAdmin {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "Password is managed via the ADMIN_PASSWORD environment variable. Update the env var to change it.",
			"code":  "env_override",
		})
		return
	}

	var body struct {
		CurrentPassword string `json:"currentPassword"`
		NewPassword     string `json:"newPassword"`
		ConfirmPassword string `json:"confirmPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request.", "code": "bad_request"})
		return
	}
	if len(body.NewPassword) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "New password must be at least 8 characters.", "code": "too_short"})
		return
	}
	if body.NewPassword != body.ConfirmPassword {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Passwords do not match.", "code": "mismatch"})
		return
	}

	u, err := h.users.FindByID(r.Context(), su.ID)
	if err != nil || u == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "Admin user not found.", "code": "not_found"})
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(body.CurrentPassword)); err != nil {
		h.audit(r, "change_password_failed")
		writeJSON(w, http.StatusUnauthorized, map[string]string{
			"error": "Current password is incorrect.",
			"code":  "wrong_password",
		})
		return
	}

	newHash, err := bcrypt.GenerateFromPassword([]byte(body.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to hash password.", "code": "internal"})
		return
	}
	if err := h.users.UpdatePassword(r.Context(), u.ID, string(newHash)); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to save password.", "code": "internal"})
		return
	}

	_ = h.authMgr.IssueSessionCookie(w, r, su)
	h.audit(r, "password_changed")
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Login handles POST /admin/api/login
func (h *Handler) Login(w http.ResponseWriter, r *http.Request) {
	if h.authMgr.NeedsSetup(r.Context()) {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "Admin account not configured. Complete the setup wizard first.",
			"code":  "needs_setup",
		})
		return
	}

	ip := ClientIP(r, h.ipResolver)
	if locked, remaining := h.lockout.IsLocked(ip); locked {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": LockoutError(remaining),
			"code":  "locked_out",
		})
		return
	}

	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "Invalid request.",
			"code":  "bad_request",
		})
		return
	}
	if body.Password == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{
			"error": "Password cannot be empty.",
			"code":  "empty_password",
		})
		return
	}

	su, err := h.authMgr.Authenticate(r.Context(), body.Username, body.Password)
	if err != nil || su.Role != domain.RoleAdmin {
		h.lockout.Record(ip)
		attempts := h.lockout.Attempts(ip)
		remaining := maxAttempts - attempts
		h.audit(r, "login_failed", "attempts", attempts)

		if remaining <= 0 {
			writeJSON(w, http.StatusTooManyRequests, map[string]string{
				"error": LockoutError(lockoutDuration),
				"code":  "locked_out",
			})
			return
		}
		if err == nil && su.Role != domain.RoleAdmin {
			writeJSON(w, http.StatusForbidden, map[string]string{
				"error": "Administrator privileges required.",
				"code":  "forbidden",
			})
			return
		}
		msg := "Incorrect credentials."
		if remaining <= 2 {
			msg += " " + strconv.Itoa(remaining) + " attempt(s) remaining before 15-minute lockout."
		}
		writeJSON(w, http.StatusUnauthorized, map[string]string{
			"error": msg,
			"code":  "wrong_password",
		})
		return
	}

	h.lockout.Reset(ip)
	_ = h.authMgr.IssueSessionCookie(w, r, su)
	h.audit(r, "login_success")
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"username": su.Username,
	})
}

// Logout handles POST /admin/api/logout
func (h *Handler) Logout(w http.ResponseWriter, r *http.Request) {
	h.audit(r, "logout")
	h.authMgr.ClearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Stats handles GET /admin/api/stats
func (h *Handler) Stats(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	mbCount, _ := h.mailboxes.CountAll(ctx)
	activeCount, _ := h.mailboxes.CountActive(ctx)
	expiredCount, _ := h.mailboxes.CountExpired(ctx)
	emCount, _ := h.emails.CountAll(ctx)
	userCount, _ := h.users.CountAll(ctx)
	domains := h.domains.EnabledNames()

	writeJSON(w, http.StatusOK, map[string]any{
		"mailboxes":        mbCount,
		"activeMailboxes":  activeCount,
		"expiredMailboxes": expiredCount,
		"emails":           emCount,
		"users":            userCount,
		"domains":          domains,
		"domainCount":      len(domains),
		"dbDriver":         string(h.db.Dialect()),
		"dbSizeBytes":      h.db.SizeBytes(),
		"accessMode":       h.authMgr.AccessMode(ctx),
		"version":          h.cfg.AppVersion,
		"domain":           h.domains.DefaultDomain(),
	})
}

type mailboxRow struct {
	*domain.Mailbox
	EmailCount int64  `json:"emailCount"`
	OwnerName  string `json:"ownerUsername,omitempty"`
}

// ListMailboxes handles GET /admin/api/mailboxes?page=1&limit=50
func (h *Handler) ListMailboxes(w http.ResponseWriter, r *http.Request) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 200 {
		limit = 50
	}
	offset := (page - 1) * limit

	boxes, err := h.mailboxes.ListAll(r.Context(), limit, offset)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	total, _ := h.mailboxes.CountAll(r.Context())

	ownerCache := make(map[string]string)
	rows := make([]mailboxRow, 0, len(boxes))
	for _, mb := range boxes {
		count, _ := h.emails.CountByMailbox(r.Context(), mb.ID)
		ownerName := ""
		if mb.UserID != "" {
			if cached, ok := ownerCache[mb.UserID]; ok {
				ownerName = cached
			} else if u, err := h.users.FindByID(r.Context(), mb.UserID); err == nil && u != nil {
				ownerName = u.Username
				ownerCache[mb.UserID] = ownerName
			}
		}
		rows = append(rows, mailboxRow{Mailbox: mb, EmailCount: count, OwnerName: ownerName})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"mailboxes": rows,
		"total":     total,
		"page":      page,
		"limit":     limit,
	})
}

// ListMailboxEmails handles GET /admin/api/mailboxes/{id}/emails?page=1&limit=20
func (h *Handler) ListMailboxEmails(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing mailbox id"})
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 100 {
		limit = 20
	}
	offset := (page - 1) * limit

	emails, err := h.emails.ListByMailbox(r.Context(), id, limit, offset)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	total, _ := h.emails.CountByMailbox(r.Context(), id)

	writeJSON(w, http.StatusOK, map[string]any{
		"emails": emails,
		"total":  total,
		"page":   page,
		"limit":  limit,
	})
}

// PurgeMailbox handles DELETE /admin/api/mailboxes/{id}
func (h *Handler) PurgeMailbox(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing id"})
		return
	}
	mb, _ := h.mailboxes.FindByID(r.Context(), id)
	if err := h.mailboxes.Delete(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if mb != nil {
		metrics.MailboxesDeleted.WithLabelValues(mb.Domain, "manual").Inc()
	}
	h.audit(r, "mailbox_deleted", "mailbox_id", id)
	writeJSON(w, http.StatusOK, map[string]string{"status": "purged"})
}

// PurgeExpired handles POST /admin/api/purge-expired
func (h *Handler) PurgeExpired(w http.ResponseWriter, r *http.Request) {
	n, err := h.mailboxes.DeleteExpired(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if n > 0 {
		metrics.MailboxesDeleted.WithLabelValues("all", "purge").Add(float64(n))
	}
	h.audit(r, "purge_expired", "count", n)
	writeJSON(w, http.StatusOK, map[string]any{"purged": n})
}

// Vacuum handles POST /admin/api/vacuum
func (h *Handler) Vacuum(w http.ResponseWriter, r *http.Request) {
	if err := h.db.Vacuum(r.Context()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	size := h.db.SizeBytes()
	h.audit(r, "db_vacuum", "size_bytes", size)
	writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "dbSizeBytes": size})
}

// Logs handles GET /admin/api/logs?n=200
func (h *Handler) Logs(w http.ResponseWriter, r *http.Request) {
	n, _ := strconv.Atoi(r.URL.Query().Get("n"))
	if n <= 0 || n > 500 {
		n = 200
	}
	entries := h.ring.Last(n)
	if entries == nil {
		entries = []logbuf.Entry{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"logs":  entries,
		"count": len(entries),
	})
}

// GetConfig handles GET /admin/api/config
func (h *Handler) GetConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"domain":              h.domains.DefaultDomain(),
		"domains":             h.domains.EnabledNames(),
		"httpPort":            h.cfg.HTTPPort,
		"smtpPort":            h.cfg.SMTPPort,
		"mailboxTTL":          h.cfg.MailboxTTL.String(),
		"smtpMaxSizeMB":       h.cfg.SMTPMaxSize / (1024 * 1024),
		"maxEmailsPerMailbox": h.cfg.MaxEmailsPerMailbox,
		"starttls":            h.cfg.SMTPStartTLS,
		"redisEnabled":        h.cfg.RedisURL != "",
		"logLevel":            h.cfg.LogLevel.String(),
		"version":             h.cfg.AppVersion,
		"dbDriver":            string(h.db.Dialect()),
		"dbPath":              storage.RedactDSN(h.cfg.EffectiveDatabaseDSN()),
		"dbSizeBytes":         h.db.SizeBytes(),
		"adminEnabled":        !h.authMgr.NeedsSetup(r.Context()),
		"envOverride":         h.authMgr.EnvAdminOverride(),
		"apiKeySet":           h.cfg.APIKey != "",
		"accessMode":          h.authMgr.AccessMode(r.Context()),
		"signupMode":          h.authMgr.SignupMode(r.Context()),
		"allowPermanent":      h.authMgr.AllowPermanent(r.Context()),
		"publicBaseUrl":       h.cfg.PublicBaseURL,
		"s3Enabled":           h.s3 != nil && h.s3.Enabled(),
		"backupEnabled":       h.backupMgr != nil && h.backupMgr.GetSettings().Schedule != "off",
		"trustedProxies":      h.cfg.TrustedProxies,
		"smtpHeloHost":        h.cfg.SMTPHeloHost,
		"imapEnabled":         h.cfg.IMAPEnabled,
		"imapPort":            h.cfg.IMAPPort,
		"pop3Enabled":         h.cfg.POP3Enabled,
		"pop3Port":            h.cfg.POP3Port,
		"submissionEnabled":   h.cfg.SubmissionEnabled,
		"submissionPort":      h.cfg.SubmissionPort,
		"submissionsEnabled":  h.cfg.SubmissionsEnabled,
		"submissionsPort":     h.cfg.SubmissionsPort,
		"rateLimit":           "20 mailboxes / IP / hour",
	})
}

// ── User Management ───────────────────────────────────────────────────────────

type userRow struct {
	*domain.User
	ActiveMailboxes int64 `json:"activeMailboxes"`
	TotalMailboxes  int64 `json:"totalMailboxes"`
}

// ListUsers handles GET /admin/api/users
func (h *Handler) ListUsers(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query().Get("q")
	role := r.URL.Query().Get("role")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 200 {
		limit = 50
	}
	offset := (page - 1) * limit

	list, total, err := h.users.List(r.Context(), q, role, limit, offset)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	rows := make([]userRow, 0, len(list))
	for _, u := range list {
		active, _ := h.mailboxes.CountActiveByUser(r.Context(), u.ID)
		tot, _ := h.mailboxes.CountByUser(r.Context(), u.ID)
		rows = append(rows, userRow{User: u, ActiveMailboxes: active, TotalMailboxes: tot})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users": rows,
		"total": total,
		"page":  page,
		"limit": limit,
	})
}

// CreateUser handles POST /admin/api/users
func (h *Handler) CreateUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username       string   `json:"username"`
		DisplayName    string   `json:"displayName"`
		Email          string   `json:"email"`
		Password       string   `json:"password"`
		Role           string   `json:"role"`
		IsActive       *bool    `json:"isActive"`
		MaxMailboxes   *int     `json:"maxMailboxes"`
		AllowedDomains []string `json:"allowedDomains"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid JSON body"})
		return
	}

	username := strings.ToLower(strings.TrimSpace(body.Username))
	if err := domain.ValidateUsername(username); err != nil {
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error()})
		return
	}
	if len(body.Password) < 8 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Password must be at least 8 characters"})
		return
	}
	role := strings.ToLower(strings.TrimSpace(body.Role))
	if role == "" {
		role = domain.RoleUser
	}
	if role != domain.RoleUser && role != domain.RoleAdmin {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Role must be 'user' or 'admin'"})
		return
	}

	if existing, _ := h.users.FindByUsername(r.Context(), username); existing != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "Username already exists"})
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(body.Password), bcrypt.DefaultCost)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to hash password"})
		return
	}

	active := true
	if body.IsActive != nil {
		active = *body.IsActive
	}
	quota := h.cfg.DefaultUserQuota
	if body.MaxMailboxes != nil && *body.MaxMailboxes >= 0 {
		quota = *body.MaxMailboxes
	}
	displayName := strings.TrimSpace(body.DisplayName)
	if displayName == "" {
		displayName = username
	}

	u := &domain.User{
		ID:             uuid.NewString(),
		Username:       username,
		DisplayName:    displayName,
		Email:          strings.TrimSpace(body.Email),
		PasswordHash:   string(hash),
		Role:           role,
		IsActive:       active,
		MaxMailboxes:   quota,
		AllowedDomains: normalizeDomainSlice(body.AllowedDomains),
		TokenVersion:   1,
	}
	if err := h.users.Create(r.Context(), u); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "user_created", "username", u.Username, "role", u.Role)
	writeJSON(w, http.StatusCreated, userRow{User: u})
}

// UpdateUser handles PATCH /admin/api/users/{id}
func (h *Handler) UpdateUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	u, err := h.users.FindByID(r.Context(), id)
	if err != nil || u == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "User not found"})
		return
	}

	var body struct {
		DisplayName    *string   `json:"displayName"`
		Email          *string   `json:"email"`
		Role           *string   `json:"role"`
		IsActive       *bool     `json:"isActive"`
		MaxMailboxes   *int      `json:"maxMailboxes"`
		AllowedDomains *[]string `json:"allowedDomains"`
		NewPassword    string    `json:"newPassword"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}

	actor, _ := h.authMgr.ResolveRequest(r)

	// Guard against locking out the last active DB admin (when not using ADMIN_PASSWORD env override).
	willBeAdmin := u.Role == domain.RoleAdmin
	if body.Role != nil {
		rVal := strings.ToLower(strings.TrimSpace(*body.Role))
		if rVal != domain.RoleAdmin && rVal != domain.RoleUser {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Role must be 'user' or 'admin'"})
			return
		}
		willBeAdmin = rVal == domain.RoleAdmin
	}
	willBeActive := u.IsActive
	if body.IsActive != nil {
		willBeActive = *body.IsActive
	}
	if actor != nil && actor.ID == u.ID && (!willBeAdmin || !willBeActive) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "You cannot deactivate or demote your own admin account"})
		return
	}
	if !h.authMgr.EnvAdminOverride() && u.Role == domain.RoleAdmin && u.IsActive && (!willBeAdmin || !willBeActive) {
		if n, _ := h.users.CountActiveAdmins(r.Context()); n <= 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Cannot deactivate or demote the last active admin"})
			return
		}
	}

	if body.DisplayName != nil {
		u.DisplayName = strings.TrimSpace(*body.DisplayName)
	}
	if body.Email != nil {
		u.Email = strings.TrimSpace(*body.Email)
	}
	if body.Role != nil {
		u.Role = strings.ToLower(strings.TrimSpace(*body.Role))
		u.TokenVersion++
	}
	if body.IsActive != nil {
		if u.IsActive && !*body.IsActive {
			u.TokenVersion++
		}
		u.IsActive = *body.IsActive
	}
	if body.MaxMailboxes != nil && *body.MaxMailboxes >= 0 {
		u.MaxMailboxes = *body.MaxMailboxes
	}
	if body.AllowedDomains != nil {
		u.AllowedDomains = normalizeDomainSlice(*body.AllowedDomains)
	}

	if err := h.users.Update(r.Context(), u); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	if body.NewPassword != "" {
		if len(body.NewPassword) < 8 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Password must be at least 8 characters"})
			return
		}
		hash, err := bcrypt.GenerateFromPassword([]byte(body.NewPassword), bcrypt.DefaultCost)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "Failed to hash password"})
			return
		}
		if err := h.users.UpdatePassword(r.Context(), u.ID, string(hash)); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		u.TokenVersion++
	}

	h.audit(r, "user_updated", "username", u.Username, "role", u.Role, "active", u.IsActive)
	activeCnt, _ := h.mailboxes.CountActiveByUser(r.Context(), u.ID)
	totalCnt, _ := h.mailboxes.CountByUser(r.Context(), u.ID)
	writeJSON(w, http.StatusOK, userRow{User: u, ActiveMailboxes: activeCnt, TotalMailboxes: totalCnt})
}

// DeleteUser handles DELETE /admin/api/users/{id}
func (h *Handler) DeleteUser(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	u, err := h.users.FindByID(r.Context(), id)
	if err != nil || u == nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "User not found"})
		return
	}
	if actor, ok := h.authMgr.ResolveRequest(r); ok && actor.ID == u.ID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "You cannot delete your own account while signed in"})
		return
	}
	if !h.authMgr.EnvAdminOverride() && u.Role == domain.RoleAdmin && u.IsActive {
		if n, _ := h.users.CountActiveAdmins(r.Context()); n <= 1 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Cannot delete the last active admin"})
			return
		}
	}
	if err := h.users.Delete(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "user_deleted", "username", u.Username)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ── Domain Management ─────────────────────────────────────────────────────────

type domainRow struct {
	*domain.CustomDomain
	MailboxCount int64 `json:"mailboxCount"`
}

// ListDomains handles GET /admin/api/domains
func (h *Handler) ListDomains(w http.ResponseWriter, r *http.Request) {
	list := h.domains.ListAll()
	counts, _ := h.mailboxes.CountByDomain(r.Context())
	userMap := make(map[string]string)
	if h.users != nil {
		if usersList, _, err := h.users.List(r.Context(), "", "", 500, 0); err == nil {
			for _, u := range usersList {
				userMap[u.ID] = u.Username
			}
		}
	}
	rows := make([]domainRow, 0, len(list))
	for _, d := range list {
		cd := *d
		if cd.CatchAllUserID != "" {
			cd.CatchAllUsername = userMap[cd.CatchAllUserID]
		}
		rows = append(rows, domainRow{
			CustomDomain: &cd,
			MailboxCount: counts[d.Domain],
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"domains": rows})
}

// CreateDomain handles POST /admin/api/domains
func (h *Handler) CreateDomain(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Domain    string `json:"domain"`
		CatchAll  bool   `json:"catchAll"`
		IsDefault bool   `json:"isDefault"`
		Notes     string `json:"notes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}
	d, err := h.domains.Add(r.Context(), body.Domain, body.CatchAll, body.IsDefault, body.Notes)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "domain_added", "domain", d.Domain)
	writeJSON(w, http.StatusCreated, domainRow{CustomDomain: d})
}

// UpdateDomain handles PATCH /admin/api/domains/{domain}
func (h *Handler) UpdateDomain(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "domain")))
	var body struct {
		IsEnabled      bool    `json:"isEnabled"`
		CatchAll       bool    `json:"catchAll"`
		CatchAllUserID *string `json:"catchAllUserId"`
		IsDefault      bool    `json:"isDefault"`
		Notes          string  `json:"notes"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}
	if err := h.domains.Update(r.Context(), name, body.IsEnabled, body.CatchAll, body.IsDefault, body.Notes); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if body.CatchAllUserID != nil {
		uid := strings.TrimSpace(*body.CatchAllUserID)
		if !body.CatchAll {
			uid = ""
		}
		if uid != "" {
			if u, err := h.users.FindByID(r.Context(), uid); err != nil || u == nil || !u.IsActive {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Selected catch-all user does not exist or is inactive"})
				return
			}
		}
		if err := h.domains.SetCatchAllUser(r.Context(), name, uid); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
	}
	h.audit(r, "domain_updated", "domain", name, "enabled", body.IsEnabled, "catch_all", body.CatchAll, "default", body.IsDefault)
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// DeleteDomain handles DELETE /admin/api/domains/{domain}
func (h *Handler) DeleteDomain(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "domain")))
	if err := h.domains.Remove(r.Context(), name); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "domain_deleted", "domain", name)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// VerifyDomainDNS handles POST /admin/api/domains/{domain}/verify
func (h *Handler) VerifyDomainDNS(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "domain")))
	res := h.domains.VerifyDNS(r.Context(), name)
	writeJSON(w, http.StatusOK, res)
}

// GenerateDomainDKIM handles POST /admin/api/domains/{domain}/dkim
func (h *Handler) GenerateDomainDKIM(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "domain")))
	var body struct {
		Selector string `json:"selector"`
		Enabled  *bool  `json:"enabled"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	enable := true
	if body.Enabled != nil {
		enable = *body.Enabled
	}
	d, err := h.domains.GenerateDKIM(r.Context(), name, body.Selector, enable)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "domain_dkim_generated", "domain", name, "selector", d.DKIMSelector, "enabled", d.DKIMEnabled)
	writeJSON(w, http.StatusOK, map[string]any{"domain": d})
}

// ToggleDomainDKIM handles PATCH /admin/api/domains/{domain}/dkim
func (h *Handler) ToggleDomainDKIM(w http.ResponseWriter, r *http.Request) {
	name := strings.ToLower(strings.TrimSpace(chi.URLParam(r, "domain")))
	var body struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}
	d, err := h.domains.SetDKIMEnabled(r.Context(), name, body.Enabled)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "domain_dkim_toggled", "domain", name, "enabled", d.DKIMEnabled)
	writeJSON(w, http.StatusOK, map[string]any{"domain": d})
}

// ── Runtime Access Settings ───────────────────────────────────────────────────

// GetSettings handles GET /admin/api/settings
func (h *Handler) GetSettings(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"accessMode":     h.authMgr.AccessMode(r.Context()),
		"signupMode":     h.authMgr.SignupMode(r.Context()),
		"allowPermanent": h.authMgr.AllowPermanent(r.Context()),
	})
}

// UpdateSettings handles PATCH /admin/api/settings
func (h *Handler) UpdateSettings(w http.ResponseWriter, r *http.Request) {
	var body struct {
		AccessMode     *string `json:"accessMode"`
		SignupMode     *string `json:"signupMode"`
		AllowPermanent *bool   `json:"allowPermanent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}
	if body.AccessMode != nil {
		if err := h.authMgr.SetAccessMode(r.Context(), *body.AccessMode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		h.audit(r, "access_mode_changed", "access_mode", *body.AccessMode)
	}
	if body.SignupMode != nil {
		if err := h.authMgr.SetSignupMode(r.Context(), *body.SignupMode); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		h.audit(r, "signup_mode_changed", "signup_mode", *body.SignupMode)
	}
	if body.AllowPermanent != nil {
		if err := h.authMgr.SetAllowPermanent(r.Context(), *body.AllowPermanent); err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		h.audit(r, "allow_permanent_changed", "allow_permanent", *body.AllowPermanent)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"accessMode":     h.authMgr.AccessMode(r.Context()),
		"signupMode":     h.authMgr.SignupMode(r.Context()),
		"allowPermanent": h.authMgr.AllowPermanent(r.Context()),
	})
}

// ── Global Outbound SMTP Relay & Direct MX ────────────────────────────────────

// GetSMTPRelay handles GET /admin/api/smtp-relay
func (h *Handler) GetSMTPRelay(w http.ResponseWriter, r *http.Request) {
	relay, err := h.db.Relays.GetGlobal(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if relay == nil {
		relay = &domain.SMTPRelay{Port: 587, Encryption: "starttls", DeliveryMode: domain.DeliveryModeRelay, AllowUsers: true}
	}
	writeJSON(w, http.StatusOK, map[string]any{"relay": relay})
}

// UpsertSMTPRelay handles PUT /admin/api/smtp-relay
func (h *Handler) UpsertSMTPRelay(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Host          string `json:"host"`
		Port          int    `json:"port"`
		Username      string `json:"username"`
		Password      string `json:"password"`
		ClearPassword bool   `json:"clearPassword"`
		Encryption    string `json:"encryption"`
		DeliveryMode  string `json:"deliveryMode"`
		FromAddress   string `json:"fromAddress"`
		FromName      string `json:"fromName"`
		Enabled       bool   `json:"enabled"`
		AllowUsers    *bool  `json:"allowUsers"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}

	existing, _ := h.db.Relays.GetGlobal(r.Context())
	password := body.Password
	if password == "" && !body.ClearPassword && existing != nil {
		password = existing.Password
	}
	allowUsers := true
	if body.AllowUsers != nil {
		allowUsers = *body.AllowUsers
	}
	mode := outbound.NormalizeDeliveryMode(body.DeliveryMode)

	relay := &domain.SMTPRelay{
		ID:           "global",
		OwnerKey:     "global",
		Host:         strings.TrimSpace(body.Host),
		Port:         outbound.NormalizePort(body.Port, body.Encryption),
		Username:     strings.TrimSpace(body.Username),
		Password:     password,
		Encryption:   outbound.NormalizeEncryption(body.Encryption),
		DeliveryMode: mode,
		FromAddress:  strings.TrimSpace(body.FromAddress),
		FromName:     strings.TrimSpace(body.FromName),
		Enabled:      body.Enabled,
		AllowUsers:   allowUsers,
		UpdatedAt:    time.Now().UTC(),
	}
	if relay.Enabled && mode == domain.DeliveryModeRelay && relay.Host == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "SMTP host is required when relay mode is enabled"})
		return
	}
	if relay.FromAddress != "" {
		if _, err := mail.ParseAddress(relay.FromAddress); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid fromAddress"})
			return
		}
	}
	if err := h.db.Relays.Upsert(r.Context(), relay); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "smtp_relay_updated", "enabled", relay.Enabled, "mode", relay.DeliveryMode, "host", relay.Host, "allow_users", relay.AllowUsers)
	writeJSON(w, http.StatusOK, map[string]any{"relay": relay})
}

// TestSMTPRelay handles POST /admin/api/smtp-relay/test
func (h *Handler) TestSMTPRelay(w http.ResponseWriter, r *http.Request) {
	var body struct {
		To string `json:"to"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.To) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Recipient email (to) is required"})
		return
	}
	relay, err := h.db.Relays.GetGlobal(r.Context())
	if err != nil || relay == nil || !relay.Enabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Save and enable global outbound delivery before testing"})
		return
	}
	mode := outbound.NormalizeDeliveryMode(relay.DeliveryMode)
	if mode == domain.DeliveryModeRelay && relay.Host == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "SMTP host is required for relay mode"})
		return
	}
	fromAddr := relay.FromAddress
	if fromAddr == "" {
		fromAddr = "noreply@" + h.domains.DefaultDomain()
	}

	var dkimCfg *outbound.DKIMConfig
	if _, dom, ok := strings.Cut(strings.ToLower(fromAddr), "@"); ok {
		if sel, privPEM, okDKIM := h.domains.GetSigningKey(dom); okDKIM {
			dkimCfg = &outbound.DKIMConfig{Domain: dom, Selector: sel, PrivateKeyPEM: privPEM}
		}
	}

	msg := outbound.Message{
		FromAddr: fromAddr,
		FromName: coalesceNonEmptyStr(relay.FromName, "VeylDock"),
		To:       strings.TrimSpace(body.To),
		Subject:  "VeylDock Outbound Delivery Test",
		TextBody: "Your VeylDock outbound mail delivery (" + mode + ") is working properly.",
	}

	var msgID string
	if mode == domain.DeliveryModeDirectMX {
		prep, pErr := outbound.PrepareMessage(msg, relay.FromAddress, relay.FromName, dkimCfg)
		if pErr != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": pErr.Error()})
			return
		}
		helo := h.cfg.SMTPHeloHost
		if helo == "" {
			helo = h.domains.DefaultDomain()
		}
		if err = outbound.SendDirectMX(r.Context(), helo, prep.EnvelopeFrom, prep.Recipients, prep.RawMIME); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		msgID = prep.MessageID
	} else {
		msgID, err = outbound.SendWithDKIM(r.Context(), relay, dkimCfg, msg)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{"status": "sent", "mode": mode, "messageId": msgID})
}

// ── Outbound Delivery Queue Management ────────────────────────────────────────

// ListOutboundQueue handles GET /admin/api/outbound-queue
func (h *Handler) ListOutboundQueue(w http.ResponseWriter, r *http.Request) {
	if h.db == nil || h.db.Queue == nil {
		writeJSON(w, http.StatusOK, map[string]any{"jobs": []*domain.OutboundJob{}, "total": 0, "stats": &domain.OutboundQueueStats{}})
		return
	}
	status := r.URL.Query().Get("status")
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit < 1 || limit > 200 {
		limit = 50
	}
	offset := (page - 1) * limit

	jobs, total, err := h.db.Queue.List(r.Context(), status, limit, offset)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	if jobs == nil {
		jobs = []*domain.OutboundJob{}
	}
	stats, _ := h.db.Queue.Stats(r.Context())
	if stats == nil {
		stats = &domain.OutboundQueueStats{}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"jobs":  jobs,
		"total": total,
		"stats": stats,
	})
}

// RetryOutboundJob handles POST /admin/api/outbound-queue/{id}/retry
func (h *Handler) RetryOutboundJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" || h.db == nil || h.db.Queue == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing job id"})
		return
	}
	var err error
	if h.outbound != nil {
		err = h.outbound.TriggerRetryNow(r.Context(), id)
	} else {
		err = h.db.Queue.RetryNow(r.Context(), id)
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "outbound_job_retried", "job_id", id)
	writeJSON(w, http.StatusOK, map[string]string{"status": "queued"})
}

// DeleteOutboundJob handles DELETE /admin/api/outbound-queue/{id}
func (h *Handler) DeleteOutboundJob(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if id == "" || h.db == nil || h.db.Queue == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing job id"})
		return
	}
	if err := h.db.Queue.Delete(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "outbound_job_deleted", "job_id", id)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func coalesceNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func normalizeDomainSlice(list []string) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]bool)
	for _, d := range list {
		d = strings.ToLower(strings.TrimSpace(d))
		if d != "" && !seen[d] {
			seen[d] = true
			out = append(out, d)
		}
	}
	return out
}

func (h *Handler) buildPublicURL(r *http.Request, pathAndQuery string) string {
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

// ── Invite Links ─────────────────────────────────────────────────────────────

// ListInvites handles GET /admin/api/invites
func (h *Handler) ListInvites(w http.ResponseWriter, r *http.Request) {
	if h.db == nil || h.db.Invites == nil {
		writeJSON(w, http.StatusOK, map[string]any{"invites": []*domain.InviteToken{}})
		return
	}
	list, err := h.db.Invites.List(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to load invites"})
		return
	}
	if list == nil {
		list = []*domain.InviteToken{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"invites": list})
}

// CreateInvite handles POST /admin/api/invites
func (h *Handler) CreateInvite(w http.ResponseWriter, r *http.Request) {
	if h.db == nil || h.db.Invites == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "invite storage unavailable"})
		return
	}
	var body struct {
		Email          string   `json:"email"`
		Role           string   `json:"role"`
		MaxMailboxes   *int     `json:"maxMailboxes"`
		AllowedDomains []string `json:"allowedDomains"`
		MaxUses        int      `json:"maxUses"`
		ExpiresInHours int      `json:"expiresInHours"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}

	emailLock := strings.ToLower(strings.TrimSpace(body.Email))
	if emailLock != "" && !strings.HasPrefix(emailLock, "@") {
		if _, err := mail.ParseAddress(emailLock); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Email constraint must be an email address or @domain.com"})
			return
		}
	}

	role := strings.ToLower(strings.TrimSpace(body.Role))
	if role != domain.RoleAdmin {
		role = domain.RoleUser
	}
	maxMB := h.cfg.DefaultUserQuota
	if body.MaxMailboxes != nil {
		if *body.MaxMailboxes < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "maxMailboxes must be >= 0"})
			return
		}
		maxMB = *body.MaxMailboxes
	}
	maxUses := body.MaxUses
	if maxUses < 0 {
		maxUses = 1
	}
	expHours := body.ExpiresInHours
	if expHours <= 0 {
		expHours = 72
	}
	if expHours > 720 {
		expHours = 720
	}

	rawToken, tokenPrefix, tokenHash, err := auth.GenerateURLToken("vd_inv_")
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to generate invite token"})
		return
	}
	createdBy := ""
	if su, ok := h.authMgr.ResolveRequest(r); ok {
		createdBy = su.Username
	}
	now := time.Now().UTC()
	inv := &domain.InviteToken{
		ID:             uuid.NewString(),
		TokenPrefix:    tokenPrefix,
		TokenHash:      tokenHash,
		Email:          emailLock,
		Role:           role,
		MaxMailboxes:   maxMB,
		AllowedDomains: normalizeDomainSlice(body.AllowedDomains),
		MaxUses:        maxUses,
		UsesCount:      0,
		CreatedBy:      createdBy,
		ExpiresAt:      now.Add(time.Duration(expHours) * time.Hour),
		CreatedAt:      now,
	}
	if err := h.db.Invites.Create(r.Context(), inv); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "failed to save invite token"})
		return
	}
	h.audit(r, "invite_created", "invite_id", inv.ID, "email", inv.Email, "max_uses", inv.MaxUses)
	writeJSON(w, http.StatusCreated, map[string]any{
		"invite":    inv,
		"token":     rawToken,
		"inviteUrl": h.buildPublicURL(r, "/login?invite="+rawToken),
	})
}

// DeleteInvite handles DELETE /admin/api/invites/{id}
func (h *Handler) DeleteInvite(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" || h.db == nil || h.db.Invites == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "missing invite id"})
		return
	}
	if err := h.db.Invites.Delete(r.Context(), id); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "invite_deleted", "invite_id", id)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

// ── Inbound Spam Filtering & Rate Limiting ───────────────────────────────────

// GetSpamSettings handles GET /admin/api/spam
func (h *Handler) GetSpamSettings(w http.ResponseWriter, r *http.Request) {
	if h.spamFilter == nil {
		writeJSON(w, http.StatusOK, map[string]any{"settings": spam.Settings{RBLMode: "off"}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": h.spamFilter.GetSettings()})
}

// UpdateSpamSettings handles PUT /admin/api/spam
func (h *Handler) UpdateSpamSettings(w http.ResponseWriter, r *http.Request) {
	if h.spamFilter == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "spam filter unavailable"})
		return
	}
	var body struct {
		RateLimitPerMin    int      `json:"rateLimitPerMin"`
		RBLMode            string   `json:"rblMode"`
		RBLServers         []string `json:"rblServers"`
		RspamdURL          string   `json:"rspamdUrl"`
		RspamdPassword     string   `json:"rspamdPassword"`
		KeepRspamdPassword bool     `json:"keepRspamdPassword"`
		RspamdRejectScore  float64  `json:"rspamdRejectScore"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}
	next := spam.Settings{
		RateLimitPerMin:   body.RateLimitPerMin,
		RBLMode:           body.RBLMode,
		RBLServers:        body.RBLServers,
		RspamdURL:         body.RspamdURL,
		RspamdPassword:    body.RspamdPassword,
		RspamdRejectScore: body.RspamdRejectScore,
	}
	updated, err := h.spamFilter.UpdateSettings(r.Context(), next, body.KeepRspamdPassword)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "spam_settings_updated", "rate_limit", updated.RateLimitPerMin, "rbl_mode", updated.RBLMode)
	writeJSON(w, http.StatusOK, map[string]any{"settings": updated})
}

// ── S3 Object Storage Status & Test ──────────────────────────────────────────

// GetS3Status handles GET /admin/api/storage/s3
func (h *Handler) GetS3Status(w http.ResponseWriter, r *http.Request) {
	if h.s3 == nil {
		writeJSON(w, http.StatusOK, map[string]any{"s3": objstore.Config{Enabled: false}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"s3": h.s3.Config()})
}

// TestS3Connection handles POST /admin/api/storage/s3/test
func (h *Handler) TestS3Connection(w http.ResponseWriter, r *http.Request) {
	if h.s3 == nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "S3 object storage is not configured"})
		return
	}
	if err := h.s3.TestConnection(r.Context()); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// ── Scheduled Database Backups ───────────────────────────────────────────────

// GetBackups handles GET /admin/api/backups
func (h *Handler) GetBackups(w http.ResponseWriter, r *http.Request) {
	if h.backupMgr == nil {
		writeJSON(w, http.StatusOK, map[string]any{
			"settings":    backup.Settings{Schedule: "off", KeepLast: 7},
			"backups":     []backup.Info{},
			"s3Available": h.s3 != nil && h.s3.Enabled(),
		})
		return
	}
	list, err := h.backupMgr.List()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"settings":    h.backupMgr.GetSettings(),
		"backups":     list,
		"s3Available": h.s3 != nil && h.s3.Enabled(),
	})
}

// UpdateBackupSettings handles PUT /admin/api/backups/settings
func (h *Handler) UpdateBackupSettings(w http.ResponseWriter, r *http.Request) {
	if h.backupMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "backup manager unavailable"})
		return
	}
	var req backup.Settings
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "Invalid request body"})
		return
	}
	updated, err := h.backupMgr.UpdateSettings(r.Context(), req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "backup_settings_updated", "schedule", updated.Schedule, "keep_last", updated.KeepLast, "upload_s3", updated.UploadS3)
	writeJSON(w, http.StatusOK, map[string]any{"settings": updated})
}

// CreateBackupNow handles POST /admin/api/backups
func (h *Handler) CreateBackupNow(w http.ResponseWriter, r *http.Request) {
	if h.backupMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "backup manager unavailable"})
		return
	}
	info, err := h.backupMgr.RunNow(r.Context())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "backup_created", "file", info.Filename, "bytes", info.SizeBytes)
	writeJSON(w, http.StatusCreated, map[string]any{"backup": info})
}

// DownloadBackup handles GET /admin/api/backups/{filename}/download
func (h *Handler) DownloadBackup(w http.ResponseWriter, r *http.Request) {
	if h.backupMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "backup manager unavailable"})
		return
	}
	filename := strings.TrimSpace(chi.URLParam(r, "filename"))
	p, err := h.backupMgr.ResolvePath(filename)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "backup archive not found"})
		return
	}
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filename))
	http.ServeFile(w, r, p)
}

// DeleteBackup handles DELETE /admin/api/backups/{filename}
func (h *Handler) DeleteBackup(w http.ResponseWriter, r *http.Request) {
	if h.backupMgr == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "backup manager unavailable"})
		return
	}
	filename := strings.TrimSpace(chi.URLParam(r, "filename"))
	if err := h.backupMgr.Delete(filename); err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
		return
	}
	h.audit(r, "backup_deleted", "file", filename)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}
