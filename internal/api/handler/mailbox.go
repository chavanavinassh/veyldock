package handler

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/dml-labs/veyldock/internal/api/middleware"
	"github.com/dml-labs/veyldock/internal/auth"
	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/metrics"
	"github.com/dml-labs/veyldock/internal/service"
)

// MailboxHandler groups all mailbox-related HTTP handlers.
type MailboxHandler struct {
	cfg       *config.Config
	mailboxes domain.MailboxRepository
	emails    domain.EmailRepository
	users     domain.UserRepository
	domains   *service.DomainService
	authMgr   *auth.Manager
}

// SetUsers attaches the user repository for looking up collaborators when sharing a team mailbox.
func (h *MailboxHandler) SetUsers(users domain.UserRepository) {
	h.users = users
}

// NewMailboxHandler constructs a MailboxHandler.
func NewMailboxHandler(
	cfg *config.Config,
	mailboxes domain.MailboxRepository,
	emails domain.EmailRepository,
	domains *service.DomainService,
	authMgr *auth.Manager,
) *MailboxHandler {
	return &MailboxHandler{
		cfg:       cfg,
		mailboxes: mailboxes,
		emails:    emails,
		domains:   domains,
		authMgr:   authMgr,
	}
}

// allowedTTLs is the set of valid per-request TTL hours.
var allowedTTLs = map[int]bool{1: true, 6: true, 24: true, 168: true, 720: true}

type createMailboxRequest struct {
	LocalPart string `json:"localPart"`
	Domain    string `json:"domain"`
	Label     string `json:"label"`
	Notes     string `json:"notes"`
	Signature string `json:"signature"`
	TTLHours  int    `json:"ttlHours"`  // 0 = server default; 1, 6, 24, 168, or 720
	Permanent bool   `json:"permanent"` // requires authenticated user + allowPermanent
}

// Create handles POST /api/v1/mailbox
func (h *MailboxHandler) Create(w http.ResponseWriter, r *http.Request) {
	var req createMailboxRequest
	if r.ContentLength > 0 {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}

	su, hasSession := middleware.SessionUserFromContext(r.Context())

	req.LocalPart = strings.TrimSpace(strings.ToLower(req.LocalPart))
	req.Domain = strings.TrimSpace(strings.ToLower(req.Domain))

	// Resolve target domain.
	targetDomain := h.domains.DefaultDomain()
	if req.Domain != "" {
		if _, ok := h.domains.GetEnabled(req.Domain); !ok {
			writeError(w, http.StatusBadRequest, "domain is not enabled or configured on this server")
			return
		}
		targetDomain = req.Domain
	}

	// Enforce user domain & quota policies for authenticated users.
	userID := ""
	if hasSession {
		if !su.CanUseDomain(targetDomain) {
			writeError(w, http.StatusForbidden, "your account is not permitted to use domain "+targetDomain)
			return
		}
		if !su.IsEnvAdmin {
			userID = su.ID
			if su.MaxMailboxes > 0 && su.Role != domain.RoleAdmin {
				activeCount, err := h.mailboxes.CountActiveByUser(r.Context(), su.ID)
				if err != nil {
					writeError(w, http.StatusInternalServerError, "database error")
					return
				}
				if activeCount >= int64(su.MaxMailboxes) {
					writeError(w, http.StatusForbidden, "mailbox quota reached — delete an existing mailbox first")
					return
				}
			}
		}
	}

	// Permanent mailbox validation.
	if req.Permanent {
		if !hasSession {
			writeError(w, http.StatusForbidden, "permanent mailboxes require an authenticated account")
			return
		}
		if su.Role != domain.RoleAdmin && !h.authMgr.AllowPermanent(r.Context()) {
			writeError(w, http.StatusForbidden, "permanent mailboxes are disabled by the administrator")
			return
		}
	}

	// Resolve TTL: per-request value overrides server default.
	ttl := h.cfg.MailboxTTL
	if req.TTLHours > 0 {
		if !allowedTTLs[req.TTLHours] {
			writeError(w, http.StatusBadRequest, "invalid ttlHours: must be 1, 6, 24, 168, or 720")
			return
		}
		if req.TTLHours == 720 && !hasSession {
			writeError(w, http.StatusForbidden, "30-day mailboxes require an authenticated account")
			return
		}
		ttl = time.Duration(req.TTLHours) * time.Hour
	}

	var mb *domain.Mailbox

	if req.LocalPart != "" {
		if err := domain.ValidateLocalPart(req.LocalPart); err != nil {
			if errors.Is(err, domain.ErrInvalidLocalPart) {
				writeError(w, http.StatusUnprocessableEntity, err.Error())
			} else {
				writeError(w, http.StatusBadRequest, err.Error())
			}
			return
		}
		if (!hasSession || su.Role != domain.RoleAdmin) && h.isReserved(req.LocalPart) {
			writeError(w, http.StatusUnprocessableEntity, "that address name is reserved")
			return
		}

		address := req.LocalPart + "@" + targetDomain
		existing, err := h.mailboxes.FindByAddress(r.Context(), address)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		if existing != nil {
			if !existing.IsExpired() {
				writeError(w, http.StatusConflict, "address already taken")
				return
			}
			// Remove expired row so SQLite UNIQUE(address) does not fail with 500.
			_ = h.mailboxes.Delete(r.Context(), existing.ID)
		}

		mb = domain.NewMailboxWithOptions(req.LocalPart, targetDomain, userID, ttl, req.Permanent)
	} else {
		// Retry up to 3 times if random generation collides with an active address.
		for attempt := 0; attempt < 3; attempt++ {
			candidate := domain.NewMailboxWithOptions("", targetDomain, userID, ttl, req.Permanent)
			existing, err := h.mailboxes.FindByAddress(r.Context(), candidate.Address)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "database error")
				return
			}
			if existing != nil {
				if existing.IsExpired() {
					_ = h.mailboxes.Delete(r.Context(), existing.ID)
					mb = candidate
					break
				}
				continue
			}
			mb = candidate
			break
		}
		if mb == nil {
			writeError(w, http.StatusInternalServerError, "failed to allocate unique address")
			return
		}
	}

	mb.Label = trimRunes(req.Label, 60)
	mb.Notes = trimRunes(req.Notes, 500)
	mb.Signature = trimRunes(req.Signature, 2000)

	if err := h.mailboxes.Create(r.Context(), mb); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create mailbox")
		return
	}
	metrics.MailboxesCreated.WithLabelValues(mb.Domain).Inc()
	writeJSON(w, http.StatusCreated, mb)
}

// ListMine handles GET /api/v1/mailboxes — lists active mailboxes owned by the signed-in user.
func (h *MailboxHandler) ListMine(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if su.IsEnvAdmin {
		writeJSON(w, http.StatusOK, map[string]any{"mailboxes": []*domain.Mailbox{}})
		return
	}
	list, err := h.mailboxes.ListByUser(r.Context(), su.ID, 100, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if list == nil {
		list = []*domain.Mailbox{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"mailboxes": list})
}

// Get handles GET /api/v1/mailbox/{address}
func (h *MailboxHandler) Get(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveAuthorizedMailbox(w, r)
	if !ok {
		return
	}

	count, _ := h.emails.CountByMailbox(r.Context(), mb.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"mailbox":    mb,
		"emailCount": count,
	})
}

// Extend handles PATCH /api/v1/mailbox/{address}/extend
func (h *MailboxHandler) Extend(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveAuthorizedMailbox(w, r)
	if !ok {
		return
	}
	var req struct {
		TTLHours  int  `json:"ttlHours"`
		Permanent bool `json:"permanent"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	su, hasSession := middleware.SessionUserFromContext(r.Context())
	if req.Permanent {
		if !hasSession || (su.Role != domain.RoleAdmin && !h.authMgr.AllowPermanent(r.Context())) {
			writeError(w, http.StatusForbidden, "permanent mailboxes are not allowed")
			return
		}
		farFuture := time.Now().UTC().Add(100 * 365 * 24 * time.Hour)
		if err := h.mailboxes.ExtendExpiry(r.Context(), mb.ID, farFuture, true); err != nil {
			writeError(w, http.StatusInternalServerError, "failed to update mailbox")
			return
		}
		mb.IsPermanent = true
		mb.ExpiresAt = farFuture
		writeJSON(w, http.StatusOK, mb)
		return
	}

	if !allowedTTLs[req.TTLHours] || (req.TTLHours == 720 && !hasSession) {
		writeError(w, http.StatusBadRequest, "invalid ttlHours")
		return
	}
	newExp := time.Now().UTC().Add(time.Duration(req.TTLHours) * time.Hour)
	if err := h.mailboxes.ExtendExpiry(r.Context(), mb.ID, newExp, false); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to extend mailbox")
		return
	}
	mb.IsPermanent = false
	mb.ExpiresAt = newExp
	writeJSON(w, http.StatusOK, mb)
}

// Update handles PATCH /api/v1/mailbox/{address} — updates alias label, notes, and paused state.
func (h *MailboxHandler) Update(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveAuthorizedMailbox(w, r)
	if !ok {
		return
	}
	var req struct {
		Label     *string `json:"label"`
		Notes     *string `json:"notes"`
		Signature *string `json:"signature"`
		IsPaused  *bool   `json:"isPaused"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	label := mb.Label
	notes := mb.Notes
	signature := mb.Signature
	paused := mb.IsPaused
	if req.Label != nil {
		label = trimRunes(*req.Label, 60)
	}
	if req.Notes != nil {
		notes = trimRunes(*req.Notes, 500)
	}
	if req.Signature != nil {
		signature = trimRunes(*req.Signature, 2000)
	}
	if req.IsPaused != nil {
		paused = *req.IsPaused
	}

	if err := h.mailboxes.UpdateAlias(r.Context(), mb.ID, label, notes, paused, signature); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update alias settings")
		return
	}
	mb.Label = label
	mb.Notes = notes
	mb.Signature = signature
	mb.IsPaused = paused
	writeJSON(w, http.StatusOK, mb)
}

// Delete handles DELETE /api/v1/mailbox/{address}
func (h *MailboxHandler) Delete(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveAuthorizedMailbox(w, r)
	if !ok {
		return
	}
	if !AuthorizeMailboxRole(r.Context(), h.mailboxes, r, mb, "owner") {
		writeError(w, http.StatusForbidden, "only the mailbox owner or admin can delete this mailbox")
		return
	}
	if err := h.mailboxes.Delete(r.Context(), mb.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete mailbox")
		return
	}
	metrics.MailboxesDeleted.WithLabelValues(mb.Domain, "manual").Inc()
	w.WriteHeader(http.StatusNoContent)
}

// ListMembers handles GET /api/v1/mailbox/{address}/members
func (h *MailboxHandler) ListMembers(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveAuthorizedMailbox(w, r)
	if !ok {
		return
	}
	members, err := h.mailboxes.ListMembers(r.Context(), mb.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to load shared members")
		return
	}
	if members == nil {
		members = []*domain.MailboxMember{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"members": members})
}

// AddMember handles POST /api/v1/mailbox/{address}/members
func (h *MailboxHandler) AddMember(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveAuthorizedMailbox(w, r)
	if !ok {
		return
	}
	if !AuthorizeMailboxRole(r.Context(), h.mailboxes, r, mb, "owner") {
		writeError(w, http.StatusForbidden, "only the mailbox owner can share this mailbox")
		return
	}
	if mb.UserID == "" {
		writeError(w, http.StatusBadRequest, "anonymous mailboxes cannot be shared")
		return
	}
	if h.users == nil {
		writeError(w, http.StatusServiceUnavailable, "user lookup unavailable")
		return
	}
	var body struct {
		Username string `json:"username"`
		Role     string `json:"role"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	uname := strings.ToLower(strings.TrimSpace(body.Username))
	target, err := h.users.FindByUsername(r.Context(), uname)
	if err != nil || target == nil || !target.IsActive {
		writeError(w, http.StatusNotFound, "active user not found: "+uname)
		return
	}
	if target.ID == mb.UserID {
		writeError(w, http.StatusBadRequest, "user is already the owner of this mailbox")
		return
	}
	role := strings.ToLower(strings.TrimSpace(body.Role))
	if role != "viewer" {
		role = "editor"
	}
	mem := &domain.MailboxMember{
		MailboxID:   mb.ID,
		UserID:      target.ID,
		Username:    target.Username,
		DisplayName: target.DisplayName,
		Role:        role,
		AddedAt:     time.Now().UTC(),
	}
	if err := h.mailboxes.AddMember(r.Context(), mem); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to add collaborator")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"member": mem})
}

// RemoveMember handles DELETE /api/v1/mailbox/{address}/members/{userId}
func (h *MailboxHandler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveAuthorizedMailbox(w, r)
	if !ok {
		return
	}
	targetUID := strings.TrimSpace(chi.URLParam(r, "userId"))
	su, hasSession := middleware.SessionUserFromContext(r.Context())
	isSelfLeave := hasSession && su.ID == targetUID
	if !isSelfLeave && !AuthorizeMailboxRole(r.Context(), h.mailboxes, r, mb, "owner") {
		writeError(w, http.StatusForbidden, "only the mailbox owner can remove collaborators")
		return
	}
	if err := h.mailboxes.RemoveMember(r.Context(), mb.ID, targetUID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to remove collaborator")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "removed"})
}

// AuthorizeMailboxAccess enforces private-user ownership on mb for HTTP and WS requests.
func AuthorizeMailboxAccess(r *http.Request, mb *domain.Mailbox) bool {
	return AuthorizeMailboxRole(r.Context(), nil, r, mb, "read")
}

// AuthorizeMailboxRole enforces ownership or shared team collaborator RBAC ("read" | "write" | "owner").
func AuthorizeMailboxRole(ctx context.Context, mailboxes domain.MailboxRepository, r *http.Request, mb *domain.Mailbox, level string) bool {
	if mb == nil {
		return false
	}
	if middleware.HasAPIKeyFromContext(r.Context()) {
		return true
	}
	su, hasSession := middleware.SessionUserFromContext(r.Context())
	if mb.UserID == "" {
		// Anonymous mailboxes are allowed in public mode (middleware already enforces private mode).
		return true
	}
	if !hasSession {
		return false
	}
	if su.Role == domain.RoleAdmin || su.ID == mb.UserID {
		return true
	}
	if mailboxes == nil {
		return false
	}
	role, err := mailboxes.GetMemberRole(ctx, mb.ID, su.ID)
	if err != nil || role == "" {
		return false
	}
	switch level {
	case "owner":
		return false
	case "write":
		return role == "editor"
	default:
		return role == "editor" || role == "viewer"
	}
}

func (h *MailboxHandler) resolveAuthorizedMailbox(w http.ResponseWriter, r *http.Request) (*domain.Mailbox, bool) {
	address := strings.ToLower(strings.TrimSpace(urlParam(r, "address")))
	mb, err := h.mailboxes.FindByAddress(r.Context(), address)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return nil, false
	}
	if mb == nil || mb.IsExpired() {
		writeError(w, http.StatusNotFound, "mailbox not found or expired")
		return nil, false
	}
	if !AuthorizeMailboxRole(r.Context(), h.mailboxes, r, mb, "read") {
		writeError(w, http.StatusForbidden, "you do not have access to this mailbox")
		return nil, false
	}
	return mb, true
}

func (h *MailboxHandler) isReserved(local string) bool {
	for _, r := range h.cfg.ReservedNames {
		if strings.EqualFold(local, r) {
			return true
		}
	}
	return false
}

// helpers ----------------------------------------------------------------

func trimRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) > max {
		return string(r[:max])
	}
	return s
}

func urlParam(r *http.Request, key string) string {
	v := chi.URLParam(r, key)
	if decoded, err := url.PathUnescape(v); err == nil {
		return decoded
	}
	return v
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}
