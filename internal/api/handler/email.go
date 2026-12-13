package handler

import (
	"encoding/json"
	"mime"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/dml-labs/veyldock/internal/api/middleware"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/metrics"
	"github.com/dml-labs/veyldock/internal/ws"
)

// EmailHandler groups all email-related HTTP handlers.
type EmailHandler struct {
	mailboxes domain.MailboxRepository
	emails    domain.EmailRepository
	hub       *ws.Hub
}

// NewEmailHandler constructs an EmailHandler.
func NewEmailHandler(mailboxes domain.MailboxRepository, emails domain.EmailRepository, hub *ws.Hub) *EmailHandler {
	return &EmailHandler{mailboxes: mailboxes, emails: emails, hub: hub}
}

// List handles GET /api/v1/mailbox/{address}/emails
func (h *EmailHandler) List(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveMailbox(w, r)
	if !ok {
		return
	}

	limit := queryInt(r, "limit", 50)
	if limit > 200 {
		limit = 200
	}
	offset := queryInt(r, "offset", 0)

	emails, err := h.emails.ListByMailbox(r.Context(), mb.ID, limit, offset)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if emails == nil {
		emails = []*domain.Email{}
	}

	total, _ := h.emails.CountByMailbox(r.Context(), mb.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"emails": emails,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

// ListAllMine handles GET /api/v1/emails — lists & searches emails across all active mailboxes owned by the signed-in user.
func (h *EmailHandler) ListAllMine(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	limit := queryInt(r, "limit", 50)
	if limit > 200 {
		limit = 200
	}
	offset := queryInt(r, "offset", 0)

	if su.IsEnvAdmin {
		writeJSON(w, http.StatusOK, map[string]any{
			"emails": []*domain.Email{},
			"total":  int64(0),
			"limit":  limit,
			"offset": offset,
		})
		return
	}

	q := r.URL.Query()
	filter := domain.EmailSearchFilter{
		Query:          q.Get("q"),
		Archived:       q.Get("archived"),
		Trashed:        q.Get("trashed"),
		Sent:           q.Get("sent"),
		Tag:            q.Get("tag"),
		Starred:        parseOptBool(q.Get("starred")),
		IsRead:         parseOptBool(q.Get("read")),
		HasAttachments: q.Get("hasAttachments") == "true",
		MailboxAddress: q.Get("mailbox"),
		Limit:          limit,
		Offset:         offset,
	}

	emails, total, err := h.emails.SearchByUser(r.Context(), su.ID, filter)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if emails == nil {
		emails = []*domain.Email{}
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"emails": emails,
		"total":  total,
		"limit":  limit,
		"offset": offset,
	})
}

// Get handles GET /api/v1/mailbox/{address}/emails/{id}
func (h *EmailHandler) Get(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveMailbox(w, r)
	if !ok {
		return
	}

	id := chi.URLParam(r, "id")
	email, err := h.emails.FindByID(r.Context(), id)
	if err != nil || email == nil || email.MailboxID != mb.ID {
		writeError(w, http.StatusNotFound, "email not found")
		return
	}

	// Auto-mark as read when fetched.
	_ = h.emails.MarkRead(r.Context(), id)
	email.IsRead = true

	writeJSON(w, http.StatusOK, email)
}

// Delete handles DELETE /api/v1/mailbox/{address}/emails/{id}
func (h *EmailHandler) Delete(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveMailboxWithLevel(w, r, "write")
	if !ok {
		return
	}

	id := chi.URLParam(r, "id")
	email, err := h.emails.FindByID(r.Context(), id)
	if err != nil || email == nil || email.MailboxID != mb.ID {
		writeError(w, http.StatusNotFound, "email not found")
		return
	}

	if err := h.emails.Delete(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete email")
		return
	}
	metrics.EmailsDeleted.WithLabelValues(mb.Domain).Inc()
	if h.hub != nil {
		h.hub.BroadcastEmailDelete(mb.Address, id)
	}
	w.WriteHeader(http.StatusNoContent)
}

// MarkRead handles PATCH /api/v1/mailbox/{address}/emails/{id}/read
func (h *EmailHandler) MarkRead(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveMailboxWithLevel(w, r, "write")
	if !ok {
		return
	}

	id := chi.URLParam(r, "id")
	email, err := h.emails.FindByID(r.Context(), id)
	if err != nil || email == nil || email.MailboxID != mb.ID {
		writeError(w, http.StatusNotFound, "email not found")
		return
	}

	_ = h.emails.MarkRead(r.Context(), id)
	if h.hub != nil {
		tr := true
		h.hub.BroadcastEmailUpdate(mb.Address, []string{id}, domain.EmailFlagsPatch{IsRead: &tr})
	}
	w.WriteHeader(http.StatusNoContent)
}

// UpdateFlags handles PATCH /api/v1/mailbox/{address}/emails/{id} — updates read/starred/archived flags.
func (h *EmailHandler) UpdateFlags(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveMailboxWithLevel(w, r, "write")
	if !ok {
		return
	}

	id := chi.URLParam(r, "id")
	email, err := h.emails.FindByID(r.Context(), id)
	if err != nil || email == nil || email.MailboxID != mb.ID {
		writeError(w, http.StatusNotFound, "email not found")
		return
	}

	var patch domain.EmailFlagsPatch
	if err := json.NewDecoder(r.Body).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if _, err := h.emails.UpdateFlags(r.Context(), mb.ID, []string{id}, patch); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update email")
		return
	}

	updated, _ := h.emails.FindByID(r.Context(), id)
	if updated != nil {
		email = updated
	}
	if h.hub != nil {
		h.hub.BroadcastEmailUpdate(mb.Address, []string{id}, patch)
	}
	writeJSON(w, http.StatusOK, email)
}

type bulkEmailsRequest struct {
	IDs    []string `json:"ids"`
	Action string   `json:"action"`
	Tag    string   `json:"tag"`
}

// BulkMailbox handles POST /api/v1/mailbox/{address}/emails/bulk.
func (h *EmailHandler) BulkMailbox(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveMailboxWithLevel(w, r, "write")
	if !ok {
		return
	}

	var req bulkEmailsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ids := sanitizeBulkIDs(req.IDs)
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "ids is required (max 200)")
		return
	}
	patch, isDelete, valid := parseBulkAction(req.Action, req.Tag)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid bulk action")
		return
	}

	updated, err := h.applyBulkToMailbox(r, mb, ids, patch, isDelete)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "bulk update failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": updated})
}

// BulkUser handles POST /api/v1/emails/bulk — performs bulk actions across multiple owned mailboxes.
func (h *EmailHandler) BulkUser(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if su.IsEnvAdmin {
		writeJSON(w, http.StatusOK, map[string]any{"updated": int64(0)})
		return
	}

	var req bulkEmailsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	ids := sanitizeBulkIDs(req.IDs)
	if len(ids) == 0 {
		writeError(w, http.StatusBadRequest, "ids is required (max 200)")
		return
	}
	patch, isDelete, valid := parseBulkAction(req.Action, req.Tag)
	if !valid {
		writeError(w, http.StatusBadRequest, "invalid bulk action")
		return
	}

	owned, err := h.emails.ListByIDsForUser(r.Context(), su.ID, ids)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}

	grouped := make(map[string][]string)
	for _, em := range owned {
		grouped[em.MailboxID] = append(grouped[em.MailboxID], em.ID)
	}

	var total int64
	for mbID, mbEmailIDs := range grouped {
		mb, err := h.mailboxes.FindByID(r.Context(), mbID)
		if err != nil || mb == nil || mb.IsExpired() {
			continue
		}
		if !AuthorizeMailboxRole(r.Context(), h.mailboxes, r, mb, "write") {
			continue
		}
		n, err := h.applyBulkToMailbox(r, mb, mbEmailIDs, patch, isDelete)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "bulk update failed")
			return
		}
		total += n
	}
	writeJSON(w, http.StatusOK, map[string]any{"updated": total})
}

// EmptyTrash handles DELETE /api/v1/emails/trash — permanently deletes all trashed emails for the current user.
func (h *EmailHandler) EmptyTrash(w http.ResponseWriter, r *http.Request) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	if su.IsEnvAdmin {
		writeJSON(w, http.StatusOK, map[string]any{"deleted": int64(0)})
		return
	}
	deleted, err := h.emails.EmptyTrashByUser(r.Context(), su.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to empty trash")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func (h *EmailHandler) applyBulkToMailbox(
	r *http.Request,
	mb *domain.Mailbox,
	ids []string,
	patch domain.EmailFlagsPatch,
	isDelete bool,
) (int64, error) {
	if isDelete {
		n, err := h.emails.DeleteMany(r.Context(), mb.ID, ids)
		if err != nil {
			return 0, err
		}
		if n > 0 {
			metrics.EmailsDeleted.WithLabelValues(mb.Domain).Add(float64(n))
			if h.hub != nil {
				for _, id := range ids {
					h.hub.BroadcastEmailDelete(mb.Address, id)
				}
			}
		}
		return n, nil
	}

	n, err := h.emails.UpdateFlags(r.Context(), mb.ID, ids, patch)
	if err != nil {
		return 0, err
	}
	if n > 0 && h.hub != nil {
		h.hub.BroadcastEmailUpdate(mb.Address, ids, patch)
	}
	return n, nil
}

// GetAttachment handles GET /api/v1/mailbox/{address}/emails/{id}/attachments/{attachmentId}
// It streams the raw attachment data with safe Content-Disposition & security headers.
func (h *EmailHandler) GetAttachment(w http.ResponseWriter, r *http.Request) {
	mb, ok := h.resolveMailbox(w, r)
	if !ok {
		return
	}

	emailID := chi.URLParam(r, "id")
	email, err := h.emails.FindByID(r.Context(), emailID)
	if err != nil || email == nil || email.MailboxID != mb.ID {
		writeError(w, http.StatusNotFound, "email not found")
		return
	}

	attachmentID := chi.URLParam(r, "attachmentId")
	att, err := h.emails.GetAttachment(r.Context(), attachmentID)
	if err != nil || att == nil || att.EmailID != emailID {
		writeError(w, http.StatusNotFound, "attachment not found")
		return
	}

	ct := att.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}

	safeName := sanitizeFilename(att.Filename)
	disposition := "attachment"
	if r.URL.Query().Get("inline") == "1" && isSafeInlineContentType(ct) {
		disposition = "inline"
	}
	cd := mime.FormatMediaType(disposition, map[string]string{"filename": safeName})
	if cd == "" {
		cd = `attachment; filename="attachment"`
	}

	w.Header().Set("Content-Type", ct)
	w.Header().Set("Content-Disposition", cd)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
	w.Header().Set("Content-Length", strconv.FormatInt(att.Size, 10))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(att.Data)
}

func sanitizeFilename(name string) string {
	name = strings.ReplaceAll(name, "\r", "")
	name = strings.ReplaceAll(name, "\n", "")
	name = strings.ReplaceAll(name, "\"", "'")
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || name == ".." {
		return "attachment"
	}
	return name
}

func isSafeInlineContentType(ct string) bool {
	base := strings.ToLower(strings.TrimSpace(strings.Split(ct, ";")[0]))
	if strings.HasPrefix(base, "image/") && !strings.Contains(base, "svg") {
		return true
	}
	switch base {
	case "application/pdf", "text/plain", "application/json", "text/calendar", "text/csv", "text/markdown":
		return true
	}
	return false
}

// resolveMailbox looks up the mailbox by URL param and enforces ownership/expiry.
func (h *EmailHandler) resolveMailbox(w http.ResponseWriter, r *http.Request) (*domain.Mailbox, bool) {
	return h.resolveMailboxWithLevel(w, r, "read")
}

func (h *EmailHandler) resolveMailboxWithLevel(w http.ResponseWriter, r *http.Request, level string) (*domain.Mailbox, bool) {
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
	if !AuthorizeMailboxRole(r.Context(), h.mailboxes, r, mb, level) {
		writeError(w, http.StatusForbidden, "you do not have access to this mailbox")
		return nil, false
	}
	return mb, true
}

func parseOptBool(raw string) *bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "true", "1":
		v := true
		return &v
	case "false", "0":
		v := false
		return &v
	default:
		return nil
	}
}

func sanitizeBulkIDs(raw []string) []string {
	if len(raw) == 0 || len(raw) > 200 {
		return nil
	}
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}

func parseBulkAction(action, tag string) (patch domain.EmailFlagsPatch, isDelete bool, ok bool) {
	tr, fl := true, false
	tag = strings.TrimSpace(tag)
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "read":
		patch.IsRead = &tr
		return patch, false, true
	case "unread":
		patch.IsRead = &fl
		return patch, false, true
	case "star":
		patch.IsStarred = &tr
		return patch, false, true
	case "unstar":
		patch.IsStarred = &fl
		return patch, false, true
	case "archive":
		patch.IsArchived = &tr
		return patch, false, true
	case "unarchive":
		patch.IsArchived = &fl
		return patch, false, true
	case "trash":
		patch.IsTrashed = &tr
		return patch, false, true
	case "untrash":
		patch.IsTrashed = &fl
		return patch, false, true
	case "tag":
		if tag == "" {
			return patch, false, false
		}
		patch.AddTag = tag
		return patch, false, true
	case "untag":
		if tag == "" {
			return patch, false, false
		}
		patch.RemoveTag = tag
		return patch, false, true
	case "delete":
		return patch, true, true
	default:
		return patch, false, false
	}
}

func queryInt(r *http.Request, key string, def int) int {
	if v := r.URL.Query().Get(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			return n
		}
	}
	return def
}
