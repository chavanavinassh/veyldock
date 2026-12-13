package handler

import (
	"encoding/json"
	"io"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/dml-labs/veyldock/internal/api/middleware"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/outbound"
	"github.com/dml-labs/veyldock/internal/service"
)

// PrivacyHandler serves personal sender blocklists, auto-rules, and one-click unsubscribe.
type PrivacyHandler struct {
	mailboxes domain.MailboxRepository
	emails    domain.EmailRepository
	privacy   domain.PrivacyRepository
	outbound  *outbound.Service
	client    *http.Client
}

// NewPrivacyHandler constructs a PrivacyHandler.
func NewPrivacyHandler(
	mailboxes domain.MailboxRepository,
	emails domain.EmailRepository,
	privacy domain.PrivacyRepository,
	outSvc *outbound.Service,
) *PrivacyHandler {
	return &PrivacyHandler{
		mailboxes: mailboxes,
		emails:    emails,
		privacy:   privacy,
		outbound:  outSvc,
		client:    &http.Client{Timeout: 10 * time.Second},
	}
}

// ── Blocked Senders ───────────────────────────────────────────────────────────

// ListBlocked handles GET /api/v1/privacy/blocked
func (h *PrivacyHandler) ListBlocked(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	list, err := h.privacy.ListBlockedByUser(r.Context(), su.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if list == nil {
		list = []*domain.BlockedSender{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"blocked": list})
}

// AddBlocked handles POST /api/v1/privacy/blocked
func (h *PrivacyHandler) AddBlocked(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	var body struct {
		MailboxID string `json:"mailboxId"`
		Pattern   string `json:"pattern"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	pattern := normalizeBlockPattern(body.Pattern)
	if pattern == "" {
		writeError(w, http.StatusBadRequest, "valid sender email or domain is required")
		return
	}

	mbID := strings.TrimSpace(body.MailboxID)
	if mbID != "" {
		mb, err := h.mailboxes.FindByID(r.Context(), mbID)
		if err != nil || mb == nil || mb.UserID != su.ID {
			writeError(w, http.StatusBadRequest, "invalid alias selection")
			return
		}
	}

	// Avoid duplicate entries on the same scope.
	existing, _ := h.privacy.ListBlockedByUser(r.Context(), su.ID)
	for _, b := range existing {
		if strings.EqualFold(b.Pattern, pattern) && b.MailboxID == mbID {
			writeJSON(w, http.StatusOK, b)
			return
		}
	}

	entry := &domain.BlockedSender{
		ID:        uuid.NewString(),
		UserID:    su.ID,
		MailboxID: mbID,
		Pattern:   pattern,
		CreatedAt: time.Now().UTC(),
	}
	if err := h.privacy.CreateBlocked(r.Context(), entry); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save blocked sender")
		return
	}
	writeJSON(w, http.StatusCreated, entry)
}

// DeleteBlocked handles DELETE /api/v1/privacy/blocked/{id}
func (h *PrivacyHandler) DeleteBlocked(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	entry, err := h.privacy.FindBlockedByID(r.Context(), id)
	if err != nil || entry == nil || entry.UserID != su.ID {
		writeError(w, http.StatusNotFound, "blocked sender not found")
		return
	}
	if err := h.privacy.DeleteBlocked(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to remove blocked sender")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── Auto-Rules ────────────────────────────────────────────────────────────────

// ListRules handles GET /api/v1/privacy/rules
func (h *PrivacyHandler) ListRules(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	list, err := h.privacy.ListRulesByUser(r.Context(), su.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if list == nil {
		list = []*domain.EmailRule{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": list})
}

// CreateRule handles POST /api/v1/privacy/rules
func (h *PrivacyHandler) CreateRule(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	var body struct {
		MailboxID       string `json:"mailboxId"`
		Name            string `json:"name"`
		MatchFrom       string `json:"matchFrom"`
		MatchSubject    string `json:"matchSubject"`
		MatchOTP        bool   `json:"matchOtp"`
		MatchNewsletter bool   `json:"matchNewsletter"`
		Action          string `json:"action"`
		TagName         string `json:"tagName"`
		DeleteAfterMins int    `json:"deleteAfterMins"`
		Enabled         *bool  `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	action := strings.ToLower(strings.TrimSpace(body.Action))
	if !isValidRuleAction(action) {
		writeError(w, http.StatusBadRequest, "action must be archive, delete_after, star, keep, or tag")
		return
	}
	tagName := trimRunes(body.TagName, 40)
	if action == "tag" && tagName == "" {
		writeError(w, http.StatusBadRequest, "tagName is required when action is tag")
		return
	}
	mins := body.DeleteAfterMins
	if action == "delete_after" && (mins < 1 || mins > 525600) {
		writeError(w, http.StatusBadRequest, "deleteAfterMins must be between 1 and 525600")
		return
	}
	if action != "delete_after" {
		mins = 0
	}

	mbID := strings.TrimSpace(body.MailboxID)
	if mbID != "" {
		mb, err := h.mailboxes.FindByID(r.Context(), mbID)
		if err != nil || mb == nil || mb.UserID != su.ID {
			writeError(w, http.StatusBadRequest, "invalid alias selection")
			return
		}
	}

	mf := trimRunes(body.MatchFrom, 120)
	ms := trimRunes(body.MatchSubject, 120)
	if mf == "" && ms == "" && !body.MatchOTP && !body.MatchNewsletter && mbID == "" {
		writeError(w, http.StatusBadRequest, "specify at least one condition or target alias")
		return
	}

	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	name := trimRunes(body.Name, 80)
	if name == "" {
		name = defaultRuleName(action, ms, mf, body.MatchOTP, body.MatchNewsletter, mins)
	}

	rule := &domain.EmailRule{
		ID:              uuid.NewString(),
		UserID:          su.ID,
		MailboxID:       mbID,
		Name:            name,
		MatchFrom:       mf,
		MatchSubject:    ms,
		MatchOTP:        body.MatchOTP,
		MatchNewsletter: body.MatchNewsletter,
		Action:          action,
		TagName:         tagName,
		DeleteAfterMins: mins,
		Enabled:         enabled,
		CreatedAt:       time.Now().UTC(),
	}
	if err := h.privacy.CreateRule(r.Context(), rule); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create rule")
		return
	}
	writeJSON(w, http.StatusCreated, rule)
}

// UpdateRule handles PATCH /api/v1/privacy/rules/{id}
func (h *PrivacyHandler) UpdateRule(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	rule, err := h.privacy.FindRuleByID(r.Context(), id)
	if err != nil || rule == nil || rule.UserID != su.ID {
		writeError(w, http.StatusNotFound, "rule not found")
		return
	}
	var body struct {
		Enabled *bool   `json:"enabled"`
		Name    *string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.Enabled != nil {
		rule.Enabled = *body.Enabled
	}
	if body.Name != nil {
		rule.Name = trimRunes(*body.Name, 80)
	}
	if err := h.privacy.UpdateRule(r.Context(), rule); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update rule")
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

// DeleteRule handles DELETE /api/v1/privacy/rules/{id}
func (h *PrivacyHandler) DeleteRule(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	rule, err := h.privacy.FindRuleByID(r.Context(), id)
	if err != nil || rule == nil || rule.UserID != su.ID {
		writeError(w, http.StatusNotFound, "rule not found")
		return
	}
	if err := h.privacy.DeleteRule(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete rule")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── One-Click Unsubscribe ─────────────────────────────────────────────────────

// UnsubscribeEmail handles POST /api/v1/mailbox/{address}/emails/{id}/unsubscribe
func (h *PrivacyHandler) UnsubscribeEmail(w http.ResponseWriter, r *http.Request) {
	su, hasSession := middleware.SessionUserFromContext(r.Context())
	if !hasSession && !middleware.HasAPIKeyFromContext(r.Context()) {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}

	address := strings.ToLower(strings.TrimSpace(urlParam(r, "address")))
	mb, err := h.mailboxes.FindByAddress(r.Context(), address)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if mb == nil || mb.IsExpired() {
		writeError(w, http.StatusNotFound, "mailbox not found or expired")
		return
	}
	if !AuthorizeMailboxRole(r.Context(), h.mailboxes, r, mb, "write") {
		writeError(w, http.StatusForbidden, "you do not have write access to this mailbox")
		return
	}

	emailID := chi.URLParam(r, "id")
	email, err := h.emails.FindByID(r.Context(), emailID)
	if err != nil || email == nil || email.MailboxID != mb.ID {
		writeError(w, http.StatusNotFound, "email not found")
		return
	}

	targets := service.ParseUnsubscribe(email.Headers)
	if targets.HTTPURL == "" && targets.Mailto == "" {
		writeError(w, http.StatusBadRequest, "this email does not contain a supported List-Unsubscribe header")
		return
	}

	// RFC 8058 One-Click HTTPS POST
	if targets.OneClickPost && targets.HTTPURL != "" {
		if err := service.ValidatePublicHTTPSURL(r.Context(), targets.HTTPURL); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
		req, err := http.NewRequestWithContext(
			r.Context(),
			http.MethodPost,
			targets.HTTPURL,
			strings.NewReader("List-Unsubscribe=One-Click"),
		)
		if err != nil {
			writeError(w, http.StatusBadRequest, "failed to prepare unsubscribe request")
			return
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := h.client.Do(req)
		if err != nil {
			writeError(w, http.StatusBadGateway, "unsubscribe request failed: "+err.Error())
			return
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			writeError(w, http.StatusBadGateway, "unsubscribe endpoint returned status "+http.StatusText(resp.StatusCode))
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "unsubscribed",
			"method": "one_click_post",
			"target": targets.HTTPURL,
		})
		return
	}

	// Mailto unsubscribe via configured SMTP relay
	userID := ""
	if hasSession {
		userID = su.ID
	}
	if targets.Mailto != "" && h.outbound != nil {
		if relay, _, _ := h.outbound.ResolveRelay(r.Context(), userID); relay != nil {
			subj := targets.MailSubject
			if subj == "" {
				subj = "unsubscribe"
			}
			body := targets.MailBody
			if body == "" {
				body = "Please unsubscribe " + mb.Address + "."
			}
			_, _, err := h.outbound.SendFromMailbox(r.Context(), userID, mb, outbound.SendRequest{
				To:       targets.Mailto,
				Subject:  subj,
				TextBody: body,
			})
			if err != nil {
				writeError(w, http.StatusBadGateway, "mailto unsubscribe failed: "+err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"status": "unsubscribed",
				"method": "mailto",
				"target": targets.Mailto,
			})
			return
		}
	}

	// Fallback: return safe HTTPS link for browser confirmation
	if targets.HTTPURL != "" {
		writeJSON(w, http.StatusOK, map[string]any{
			"status": "redirect_required",
			"method": "open_url",
			"url":    targets.HTTPURL,
		})
		return
	}

	writeError(w, http.StatusBadRequest, "sender requests email unsubscribe to "+targets.Mailto+" — enable an outbound SMTP relay to send automatically")
}

func normalizeBlockPattern(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "<") {
		if addr, err := mail.ParseAddress(raw); err == nil {
			raw = strings.ToLower(strings.TrimSpace(addr.Address))
		}
	}
	if len([]rune(raw)) > 160 || strings.ContainsAny(raw, " \t\r\n") {
		return ""
	}
	return raw
}

func isValidRuleAction(action string) bool {
	return action == "archive" || action == "delete_after" || action == "star" || action == "keep" || action == "tag"
}

func defaultRuleName(action, matchSubj, matchFrom string, otp, newsletter bool, mins int) string {
	if otp && action == "delete_after" {
		if mins == 60 {
			return "Auto-delete OTPs after 1h"
		}
		return "Auto-delete OTP emails"
	}
	if newsletter && action == "archive" {
		return "Auto-archive newsletters"
	}
	if action == "keep" && matchSubj != "" {
		return "Keep " + matchSubj
	}
	if matchSubj != "" {
		return action + ": " + matchSubj
	}
	if matchFrom != "" {
		return action + ": " + matchFrom
	}
	return "Custom rule"
}
