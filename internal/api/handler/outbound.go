package handler

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/mail"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/dml-labs/veyldock/internal/api/middleware"
	"github.com/dml-labs/veyldock/internal/auth"
	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/outbound"
)

// OutboundHandler serves outbound SMTP sending, drafts, contacts, forwarding rules, and notifications.
type OutboundHandler struct {
	cfg        *config.Config
	mailboxes  domain.MailboxRepository
	emails     domain.EmailRepository
	relays     domain.RelayRepository
	forwarding domain.ForwardingRepository
	alerts     domain.NotificationRepository
	drafts     domain.DraftRepository
	outbound   *outbound.Service
}

// NewOutboundHandler constructs an OutboundHandler.
func NewOutboundHandler(
	cfg *config.Config,
	mailboxes domain.MailboxRepository,
	emails domain.EmailRepository,
	relays domain.RelayRepository,
	forwarding domain.ForwardingRepository,
	alerts domain.NotificationRepository,
	drafts domain.DraftRepository,
	outSvc *outbound.Service,
) *OutboundHandler {
	return &OutboundHandler{
		cfg:        cfg,
		mailboxes:  mailboxes,
		emails:     emails,
		relays:     relays,
		forwarding: forwarding,
		alerts:     alerts,
		drafts:     drafts,
		outbound:   outSvc,
	}
}

// ── Sending / Reply / Forward ────────────────────────────────────────────────

// FlexibleAddresses accepts either a comma-separated string or a JSON string array.
type FlexibleAddresses []string

func (f *FlexibleAddresses) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = nil
		return nil
	}
	if strings.HasPrefix(trimmed, "[") {
		var arr []string
		if err := json.Unmarshal(data, &arr); err != nil {
			return err
		}
		*f = cleanAddressTokens(arr)
		return nil
	}
	var single string
	if err := json.Unmarshal(data, &single); err != nil {
		return err
	}
	*f = cleanAddressTokens(strings.Split(single, ","))
	return nil
}

func cleanAddressTokens(parts []string) []string {
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

type composeAttachmentDTO struct {
	ID          string `json:"id"`
	Filename    string `json:"filename"`
	ContentType string `json:"contentType"`
	DataBase64  string `json:"dataBase64"`
}

// SendEmail handles POST /api/v1/mailbox/{address}/send
func (h *OutboundHandler) SendEmail(w http.ResponseWriter, r *http.Request) {
	su, hasSession := middleware.SessionUserFromContext(r.Context())
	hasKey := middleware.HasAPIKeyFromContext(r.Context())
	if !hasSession && !hasKey {
		writeError(w, http.StatusUnauthorized, "authentication required to send emails")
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

	r.Body = http.MaxBytesReader(w, r.Body, h.maxJSONRequestBytes())
	var body struct {
		To                 FlexibleAddresses      `json:"to"`
		CC                 FlexibleAddresses      `json:"cc"`
		BCC                FlexibleAddresses      `json:"bcc"`
		Subject            string                 `json:"subject"`
		BodyText           string                 `json:"bodyText"`
		BodyHTML           string                 `json:"bodyHtml"`
		ReplyToEmailID     string                 `json:"replyToEmailId"`
		ForwardEmailID     string                 `json:"forwardEmailId"`
		IncludeAttachments bool                   `json:"includeAttachments"`
		Attachments        []composeAttachmentDTO `json:"attachments"`
		DraftID            string                 `json:"draftId"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid or oversized request body")
		return
	}
	if len(body.To) == 0 {
		writeError(w, http.StatusBadRequest, "at least one recipient address (to) is required")
		return
	}
	if strings.TrimSpace(body.Subject) == "" && strings.TrimSpace(body.BodyText) == "" && strings.TrimSpace(body.BodyHTML) == "" {
		writeError(w, http.StatusBadRequest, "subject or body is required")
		return
	}

	attInputs, _, err := h.decodeAttachments(body.Attachments)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	userID := ""
	if hasSession {
		userID = su.ID
	}

	msgID, sentEmail, err := h.outbound.SendFromMailbox(r.Context(), userID, mb, outbound.SendRequest{
		To:                 strings.Join(body.To, ", "),
		CC:                 body.CC,
		BCC:                body.BCC,
		Subject:            body.Subject,
		TextBody:           body.BodyText,
		HTMLBody:           body.BodyHTML,
		ReplyToEmailID:     body.ReplyToEmailID,
		ForwardEmailID:     body.ForwardEmailID,
		IncludeAttachments: body.IncludeAttachments,
		Attachments:        attInputs,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if draftID := strings.TrimSpace(body.DraftID); draftID != "" && h.drafts != nil && hasSession && !su.IsEnvAdmin {
		_ = h.drafts.Delete(r.Context(), su.ID, draftID)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":    "sent",
		"messageId": msgID,
		"from":      mb.Address,
		"to":        strings.Join(body.To, ", "),
		"email":     sentEmail,
	})
}

// ── Personal Outbound SMTP Relay ─────────────────────────────────────────────

// GetPersonalRelay handles GET /api/v1/settings/smtp
func (h *OutboundHandler) GetPersonalRelay(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	personal, err := h.relays.GetForUser(r.Context(), su.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	_, source, _ := h.outbound.ResolveRelay(r.Context(), su.ID)
	global, _ := h.relays.GetGlobal(r.Context())
	serverAvailable := global != nil && global.Enabled && global.AllowUsers &&
		(global.DeliveryMode == domain.DeliveryModeDirectMX || global.Host != "")

	if personal == nil {
		personal = &domain.SMTPRelay{Port: 587, Encryption: "starttls"}
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"relay":                personal,
		"activeSource":         source,
		"serverRelayAvailable": serverAvailable,
	})
}

// UpsertPersonalRelay handles PUT /api/v1/settings/smtp
func (h *OutboundHandler) UpsertPersonalRelay(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	var body struct {
		Host          string `json:"host"`
		Port          int    `json:"port"`
		Username      string `json:"username"`
		Password      string `json:"password"`
		ClearPassword bool   `json:"clearPassword"`
		Encryption    string `json:"encryption"`
		FromAddress   string `json:"fromAddress"`
		FromName      string `json:"fromName"`
		Enabled       bool   `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	existing, _ := h.relays.GetForUser(r.Context(), su.ID)
	password := body.Password
	if password == "" && !body.ClearPassword && existing != nil {
		password = existing.Password
	}

	relay := &domain.SMTPRelay{
		ID:          uuid.NewString(),
		OwnerKey:    "user:" + su.ID,
		UserID:      su.ID,
		Host:        strings.TrimSpace(body.Host),
		Port:        outbound.NormalizePort(body.Port, body.Encryption),
		Username:    strings.TrimSpace(body.Username),
		Password:    password,
		Encryption:  outbound.NormalizeEncryption(body.Encryption),
		FromAddress: strings.TrimSpace(body.FromAddress),
		FromName:    strings.TrimSpace(body.FromName),
		Enabled:     body.Enabled,
		UpdatedAt:   time.Now().UTC(),
	}
	if existing != nil {
		relay.ID = existing.ID
	}
	if relay.Enabled && relay.Host == "" {
		writeError(w, http.StatusBadRequest, "SMTP host is required when enabled")
		return
	}
	if relay.FromAddress != "" {
		if _, err := mail.ParseAddress(relay.FromAddress); err != nil {
			writeError(w, http.StatusBadRequest, "invalid fromAddress")
			return
		}
	}

	if err := h.relays.Upsert(r.Context(), relay); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save SMTP settings")
		return
	}
	_, source, _ := h.outbound.ResolveRelay(r.Context(), su.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"relay":        relay,
		"activeSource": source,
	})
}

// DeletePersonalRelay handles DELETE /api/v1/settings/smtp
func (h *OutboundHandler) DeletePersonalRelay(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	if err := h.relays.Delete(r.Context(), "user:"+su.ID); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete SMTP settings")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// TestPersonalRelay handles POST /api/v1/settings/smtp/test
func (h *OutboundHandler) TestPersonalRelay(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	var body struct {
		To          string `json:"to"`
		FromAddress string `json:"fromAddress"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(body.To) == "" {
		writeError(w, http.StatusBadRequest, "test recipient email is required")
		return
	}
	relay, source, err := h.outbound.ResolveRelay(r.Context(), su.ID)
	if err != nil || relay == nil {
		writeError(w, http.StatusBadRequest, "no enabled SMTP relay available to test")
		return
	}
	fromAddr := strings.TrimSpace(body.FromAddress)
	if fromAddr == "" {
		fromAddr = relay.FromAddress
	}
	if fromAddr == "" {
		fromAddr = "noreply@veyldock.local"
	}

	msgID, err := outbound.Send(r.Context(), relay, outbound.Message{
		FromAddr: fromAddr,
		FromName: "VeylDock",
		To:       strings.TrimSpace(body.To),
		Subject:  "VeylDock Outbound SMTP Test (" + source + " relay)",
		TextBody: "Your VeylDock outbound SMTP relay is working properly.",
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"status": "sent", "messageId": msgID, "source": source})
}

// ── Auto-Forwarding Rules ────────────────────────────────────────────────────

// ListForwarding handles GET /api/v1/forwarding
func (h *OutboundHandler) ListForwarding(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	rules, err := h.forwarding.ListByUser(r.Context(), su.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if rules == nil {
		rules = []*domain.ForwardingRule{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": rules})
}

// CreateForwarding handles POST /api/v1/forwarding
func (h *OutboundHandler) CreateForwarding(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	var body struct {
		MailboxID     string `json:"mailboxId"`
		Name          string `json:"name"`
		MatchFrom     string `json:"matchFrom"`
		MatchSubject  string `json:"matchSubject"`
		TargetAddress string `json:"targetAddress"`
		Enabled       *bool  `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	target := strings.ToLower(strings.TrimSpace(body.TargetAddress))
	if _, err := mail.ParseAddress(target); err != nil {
		writeError(w, http.StatusBadRequest, "valid target email address is required")
		return
	}

	mbID := strings.TrimSpace(body.MailboxID)
	if mbID != "" {
		mb, err := h.mailboxes.FindByID(r.Context(), mbID)
		if err != nil || mb == nil || mb.UserID != su.ID {
			writeError(w, http.StatusBadRequest, "invalid alias selection")
			return
		}
		if strings.EqualFold(mb.Address, target) {
			writeError(w, http.StatusBadRequest, "cannot forward an alias to itself")
			return
		}
	}

	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	rule := &domain.ForwardingRule{
		ID:            uuid.NewString(),
		UserID:        su.ID,
		MailboxID:     mbID,
		Name:          trimRunes(body.Name, 80),
		MatchFrom:     trimRunes(body.MatchFrom, 120),
		MatchSubject:  trimRunes(body.MatchSubject, 120),
		TargetAddress: target,
		Enabled:       enabled,
		CreatedAt:     time.Now().UTC(),
	}
	if err := h.forwarding.Create(r.Context(), rule); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create forwarding rule")
		return
	}
	writeJSON(w, http.StatusCreated, rule)
}

// UpdateForwarding handles PATCH /api/v1/forwarding/{id}
func (h *OutboundHandler) UpdateForwarding(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	rule, err := h.forwarding.FindByID(r.Context(), id)
	if err != nil || rule == nil || rule.UserID != su.ID {
		writeError(w, http.StatusNotFound, "forwarding rule not found")
		return
	}
	var body struct {
		MailboxID     *string `json:"mailboxId"`
		Name          *string `json:"name"`
		MatchFrom     *string `json:"matchFrom"`
		MatchSubject  *string `json:"matchSubject"`
		TargetAddress *string `json:"targetAddress"`
		Enabled       *bool   `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.Name != nil {
		rule.Name = trimRunes(*body.Name, 80)
	}
	if body.MatchFrom != nil {
		rule.MatchFrom = trimRunes(*body.MatchFrom, 120)
	}
	if body.MatchSubject != nil {
		rule.MatchSubject = trimRunes(*body.MatchSubject, 120)
	}
	if body.TargetAddress != nil {
		target := strings.ToLower(strings.TrimSpace(*body.TargetAddress))
		if _, err := mail.ParseAddress(target); err != nil {
			writeError(w, http.StatusBadRequest, "valid target email address is required")
			return
		}
		rule.TargetAddress = target
	}
	if body.MailboxID != nil {
		mbID := strings.TrimSpace(*body.MailboxID)
		if mbID != "" {
			mb, err := h.mailboxes.FindByID(r.Context(), mbID)
			if err != nil || mb == nil || mb.UserID != su.ID {
				writeError(w, http.StatusBadRequest, "invalid alias selection")
				return
			}
		}
		rule.MailboxID = mbID
	}
	if body.Enabled != nil {
		rule.Enabled = *body.Enabled
	}

	if err := h.forwarding.Update(r.Context(), rule); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update forwarding rule")
		return
	}
	writeJSON(w, http.StatusOK, rule)
}

// DeleteForwarding handles DELETE /api/v1/forwarding/{id}
func (h *OutboundHandler) DeleteForwarding(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	rule, err := h.forwarding.FindByID(r.Context(), id)
	if err != nil || rule == nil || rule.UserID != su.ID {
		writeError(w, http.StatusNotFound, "forwarding rule not found")
		return
	}
	if err := h.forwarding.Delete(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete forwarding rule")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ── Mobile / Webhook Notification Channels ───────────────────────────────────

type channelDTO struct {
	ID         string    `json:"id"`
	MailboxID  string    `json:"mailboxId,omitempty"`
	Type       string    `json:"type"`
	Name       string    `json:"name"`
	OTPOnly    bool      `json:"otpOnly"`
	Enabled    bool      `json:"enabled"`
	ServerURL  string    `json:"serverUrl,omitempty"`
	Topic      string    `json:"topic,omitempty"`
	ChatID     string    `json:"chatId,omitempty"`
	TargetHint string    `json:"targetHint,omitempty"`
	HasSecret  bool      `json:"hasSecret"`
	CreatedAt  time.Time `json:"createdAt"`
}

func toChannelDTO(ch *domain.NotificationChannel) channelDTO {
	var cfg domain.ChannelConfig
	_ = json.Unmarshal([]byte(ch.Config), &cfg)

	hint := ""
	switch ch.Type {
	case "ntfy":
		srv := cfg.ServerURL
		if srv == "" {
			srv = "https://ntfy.sh"
		}
		hint = strings.TrimRight(srv, "/") + "/" + cfg.Topic
	case "telegram":
		hint = "Chat ID " + cfg.ChatID
	case "discord", "webhook":
		hint = maskURL(cfg.WebhookURL)
	}

	return channelDTO{
		ID:         ch.ID,
		MailboxID:  ch.MailboxID,
		Type:       ch.Type,
		Name:       ch.Name,
		OTPOnly:    ch.OTPOnly,
		Enabled:    ch.Enabled,
		ServerURL:  cfg.ServerURL,
		Topic:      cfg.Topic,
		ChatID:     cfg.ChatID,
		TargetHint: hint,
		HasSecret:  cfg.Token != "" || cfg.BotToken != "" || cfg.WebhookURL != "",
		CreatedAt:  ch.CreatedAt,
	}
}

// ListChannels handles GET /api/v1/notifications/channels
func (h *OutboundHandler) ListChannels(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	list, err := h.alerts.ListByUser(r.Context(), su.ID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	dtos := make([]channelDTO, 0, len(list))
	for _, ch := range list {
		dtos = append(dtos, toChannelDTO(ch))
	}
	writeJSON(w, http.StatusOK, map[string]any{"channels": dtos})
}

// CreateChannel handles POST /api/v1/notifications/channels
func (h *OutboundHandler) CreateChannel(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	var body struct {
		MailboxID  string `json:"mailboxId"`
		Type       string `json:"type"`
		Name       string `json:"name"`
		OTPOnly    bool   `json:"otpOnly"`
		Enabled    *bool  `json:"enabled"`
		ServerURL  string `json:"serverUrl"`
		Topic      string `json:"topic"`
		Token      string `json:"token"`
		BotToken   string `json:"botToken"`
		ChatID     string `json:"chatId"`
		WebhookURL string `json:"webhookUrl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	chType := strings.ToLower(strings.TrimSpace(body.Type))
	cfg := domain.ChannelConfig{
		ServerURL:  strings.TrimSpace(body.ServerURL),
		Topic:      strings.TrimSpace(body.Topic),
		Token:      strings.TrimSpace(body.Token),
		BotToken:   strings.TrimSpace(body.BotToken),
		ChatID:     strings.TrimSpace(body.ChatID),
		WebhookURL: strings.TrimSpace(body.WebhookURL),
	}

	switch chType {
	case "ntfy":
		if cfg.Topic == "" {
			writeError(w, http.StatusBadRequest, "ntfy topic is required")
			return
		}
		if cfg.ServerURL != "" {
			if err := outbound.ValidateAlertURL(cfg.ServerURL); err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
		}
	case "telegram":
		if cfg.BotToken == "" || cfg.ChatID == "" {
			writeError(w, http.StatusBadRequest, "Telegram bot token and chat ID are required")
			return
		}
	case "discord", "webhook":
		if err := outbound.ValidateAlertURL(cfg.WebhookURL); err != nil {
			writeError(w, http.StatusBadRequest, err.Error())
			return
		}
	default:
		writeError(w, http.StatusBadRequest, "type must be ntfy, telegram, discord, or webhook")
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

	rawCfg, _ := json.Marshal(cfg)
	enabled := true
	if body.Enabled != nil {
		enabled = *body.Enabled
	}
	name := trimRunes(body.Name, 60)
	if name == "" {
		name = strings.ToUpper(chType[:1]) + chType[1:]
	}

	ch := &domain.NotificationChannel{
		ID:        uuid.NewString(),
		UserID:    su.ID,
		MailboxID: mbID,
		Type:      chType,
		Name:      name,
		Config:    string(rawCfg),
		OTPOnly:   body.OTPOnly,
		Enabled:   enabled,
		CreatedAt: time.Now().UTC(),
	}
	if err := h.alerts.Create(r.Context(), ch); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save notification channel")
		return
	}
	writeJSON(w, http.StatusCreated, toChannelDTO(ch))
}

// UpdateChannel handles PATCH /api/v1/notifications/channels/{id}
func (h *OutboundHandler) UpdateChannel(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	ch, err := h.alerts.FindByID(r.Context(), id)
	if err != nil || ch == nil || ch.UserID != su.ID {
		writeError(w, http.StatusNotFound, "notification channel not found")
		return
	}

	var body struct {
		Name    *string `json:"name"`
		OTPOnly *bool   `json:"otpOnly"`
		Enabled *bool   `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if body.Name != nil {
		ch.Name = trimRunes(*body.Name, 60)
	}
	if body.OTPOnly != nil {
		ch.OTPOnly = *body.OTPOnly
	}
	if body.Enabled != nil {
		ch.Enabled = *body.Enabled
	}
	if err := h.alerts.Update(r.Context(), ch); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update channel")
		return
	}
	writeJSON(w, http.StatusOK, toChannelDTO(ch))
}

// DeleteChannel handles DELETE /api/v1/notifications/channels/{id}
func (h *OutboundHandler) DeleteChannel(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	ch, err := h.alerts.FindByID(r.Context(), id)
	if err != nil || ch == nil || ch.UserID != su.ID {
		writeError(w, http.StatusNotFound, "notification channel not found")
		return
	}
	if err := h.alerts.Delete(r.Context(), id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete channel")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// TestChannel handles POST /api/v1/notifications/channels/{id}/test
func (h *OutboundHandler) TestChannel(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")
	ch, err := h.alerts.FindByID(r.Context(), id)
	if err != nil || ch == nil || ch.UserID != su.ID {
		writeError(w, http.StatusNotFound, "notification channel not found")
		return
	}
	if err := h.outbound.TestChannel(r.Context(), ch); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent"})
}

func requireDBUser(w http.ResponseWriter, r *http.Request) (*auth.SessionUser, bool) {
	su, ok := middleware.SessionUserFromContext(r.Context())
	if !ok {
		writeError(w, http.StatusUnauthorized, "authentication required")
		return nil, false
	}
	if su.IsEnvAdmin {
		writeError(w, http.StatusForbidden, "settings require a database user account")
		return nil, false
	}
	return su, true
}

func maskURL(raw string) string {
	if len(raw) <= 24 {
		return raw
	}
	return raw[:22] + "…"
}

// ── Drafts Auto-Save & Contact Autocomplete ─────────────────────────────────

// ListDrafts handles GET /api/v1/drafts
func (h *OutboundHandler) ListDrafts(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	if h.drafts == nil {
		writeJSON(w, http.StatusOK, map[string]any{"drafts": []*domain.Draft{}})
		return
	}
	list, err := h.drafts.ListByUser(r.Context(), su.ID, 100, 0)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if list == nil {
		list = []*domain.Draft{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"drafts": list})
}

// CreateDraft handles POST /api/v1/drafts
func (h *OutboundHandler) CreateDraft(w http.ResponseWriter, r *http.Request) {
	h.upsertDraftWithID(w, r, "")
}

// UpdateDraft handles PUT /api/v1/drafts/{id}
func (h *OutboundHandler) UpdateDraft(w http.ResponseWriter, r *http.Request) {
	h.upsertDraftWithID(w, r, chi.URLParam(r, "id"))
}

func (h *OutboundHandler) upsertDraftWithID(w http.ResponseWriter, r *http.Request, id string) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	if h.drafts == nil {
		writeError(w, http.StatusServiceUnavailable, "drafts storage not enabled")
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, h.maxJSONRequestBytes())
	var body struct {
		ID                 string                 `json:"id"`
		MailboxID          string                 `json:"mailboxId"`
		FromAddress        string                 `json:"fromAddress"`
		Mode               string                 `json:"mode"`
		To                 FlexibleAddresses      `json:"to"`
		CC                 FlexibleAddresses      `json:"cc"`
		BCC                FlexibleAddresses      `json:"bcc"`
		Subject            string                 `json:"subject"`
		BodyText           string                 `json:"bodyText"`
		BodyHTML           string                 `json:"bodyHtml"`
		ReplyToEmailID     string                 `json:"replyToEmailId"`
		ForwardEmailID     string                 `json:"forwardEmailId"`
		IncludeAttachments bool                   `json:"includeAttachments"`
		Attachments        []composeAttachmentDTO `json:"attachments"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid or oversized draft payload")
		return
	}

	targetID := strings.TrimSpace(id)
	if targetID == "" {
		targetID = strings.TrimSpace(body.ID)
	}
	isNew := targetID == ""
	var existing *domain.Draft
	if !isNew {
		var err error
		existing, err = h.drafts.FindByID(r.Context(), targetID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "database error")
			return
		}
		if existing != nil && existing.UserID != su.ID {
			writeError(w, http.StatusForbidden, "you do not own this draft")
			return
		}
	} else {
		targetID = uuid.NewString()
	}

	_, draftAtts, err := h.decodeAttachments(body.Attachments)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	mode := strings.ToLower(strings.TrimSpace(body.Mode))
	if mode != "reply" && mode != "forward" {
		mode = "compose"
	}

	mbID := strings.TrimSpace(body.MailboxID)
	fromAddr := strings.ToLower(strings.TrimSpace(body.FromAddress))
	if fromAddr != "" && mbID == "" {
		if mb, err := h.mailboxes.FindByAddress(r.Context(), fromAddr); err == nil && mb != nil && AuthorizeMailboxRole(r.Context(), h.mailboxes, r, mb, "write") {
			mbID = mb.ID
		}
	}
	if mbID != "" {
		if mb, err := h.mailboxes.FindByID(r.Context(), mbID); err != nil || mb == nil || !AuthorizeMailboxRole(r.Context(), h.mailboxes, r, mb, "write") {
			mbID = ""
		} else if fromAddr == "" {
			fromAddr = mb.Address
		}
	}

	draft := &domain.Draft{
		ID:                 targetID,
		UserID:             su.ID,
		MailboxID:          mbID,
		FromAddress:        fromAddr,
		Mode:               mode,
		To:                 body.To,
		CC:                 body.CC,
		BCC:                body.BCC,
		Subject:            body.Subject,
		BodyText:           body.BodyText,
		BodyHTML:           body.BodyHTML,
		ReplyToEmailID:     strings.TrimSpace(body.ReplyToEmailID),
		ForwardEmailID:     strings.TrimSpace(body.ForwardEmailID),
		IncludeAttachments: body.IncludeAttachments,
		Attachments:        draftAtts,
	}
	if existing != nil {
		draft.CreatedAt = existing.CreatedAt
	}

	if err := h.drafts.Save(r.Context(), draft); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save draft")
		return
	}

	status := http.StatusOK
	if isNew || existing == nil {
		status = http.StatusCreated
	}
	writeJSON(w, status, draft)
}

// DeleteDraft handles DELETE /api/v1/drafts/{id}
func (h *OutboundHandler) DeleteDraft(w http.ResponseWriter, r *http.Request) {
	su, ok := requireDBUser(w, r)
	if !ok {
		return
	}
	if h.drafts == nil {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if id == "" {
		writeError(w, http.StatusBadRequest, "draft id is required")
		return
	}
	if err := h.drafts.Delete(r.Context(), su.ID, id); err != nil {
		writeError(w, http.StatusInternalServerError, "failed to delete draft")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListContacts handles GET /api/v1/contacts?q=...&limit=15
func (h *OutboundHandler) ListContacts(w http.ResponseWriter, r *http.Request) {
	su, hasSession := middleware.SessionUserFromContext(r.Context())
	if !hasSession || su.IsEnvAdmin {
		writeJSON(w, http.StatusOK, map[string]any{"contacts": []domain.ContactSuggestion{}})
		return
	}
	limit := 15
	if raw := r.URL.Query().Get("limit"); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 50 {
			limit = n
		}
	}
	contacts, err := h.emails.ListContactsByUser(r.Context(), su.ID, r.URL.Query().Get("q"), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "database error")
		return
	}
	if contacts == nil {
		contacts = []domain.ContactSuggestion{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"contacts": contacts})
}

func (h *OutboundHandler) maxJSONRequestBytes() int64 {
	var totalBytes int64 = 32 * 1024 * 1024
	if h.cfg != nil {
		if capB := h.cfg.MaxTotalAttachmentBytes(); capB > 0 {
			// Base64 expands binary by ~4/3 plus JSON overhead.
			totalBytes = (capB * 4 / 3) + 4*1024*1024
		} else if h.cfg.SMTPMaxSize > 0 {
			totalBytes = (h.cfg.SMTPMaxSize * 4 / 3) + 4*1024*1024
		}
	}
	if totalBytes < 8*1024*1024 {
		totalBytes = 8 * 1024 * 1024
	}
	return totalBytes
}

func (h *OutboundHandler) decodeAttachments(items []composeAttachmentDTO) ([]*domain.AttachmentInput, []domain.DraftAttachment, error) {
	if len(items) == 0 {
		return nil, nil, nil
	}
	var perCap, totalCap int64
	if h.cfg != nil {
		perCap = h.cfg.MaxAttachmentBytes()
		totalCap = h.cfg.MaxTotalAttachmentBytes()
	}

	inputs := make([]*domain.AttachmentInput, 0, len(items))
	drafts := make([]domain.DraftAttachment, 0, len(items))
	var running int64

	for _, it := range items {
		b64 := strings.TrimSpace(it.DataBase64)
		if b64 == "" {
			continue
		}
		if idx := strings.Index(b64, ","); idx != -1 && strings.HasPrefix(b64, "data:") {
			b64 = b64[idx+1:]
		}
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			return nil, nil, fmt.Errorf("invalid base64 attachment %q", it.Filename)
		}
		sz := int64(len(raw))
		if perCap > 0 && sz > perCap {
			return nil, nil, fmt.Errorf("attachment %q exceeds per-file limit (%d MB)", it.Filename, perCap/(1024*1024))
		}
		running += sz
		if totalCap > 0 && running > totalCap {
			return nil, nil, fmt.Errorf("total attachments exceed limit (%d MB)", totalCap/(1024*1024))
		}

		fname := filepath.Base(strings.TrimSpace(it.Filename))
		if fname == "" || fname == "." || fname == ".." {
			fname = "attachment"
		}
		ct := strings.TrimSpace(it.ContentType)
		if ct == "" {
			ct = "application/octet-stream"
		}
		attID := strings.TrimSpace(it.ID)
		if attID == "" {
			attID = uuid.NewString()
		}

		inputs = append(inputs, &domain.AttachmentInput{
			Filename:    fname,
			ContentType: ct,
			Data:        raw,
		})
		drafts = append(drafts, domain.DraftAttachment{
			ID:          attID,
			Filename:    fname,
			ContentType: ct,
			Size:        sz,
			DataBase64:  base64.StdEncoding.EncodeToString(raw),
		})
	}
	if len(inputs) == 0 {
		return nil, nil, errors.New("no valid attachments found")
	}
	return inputs, drafts, nil
}
