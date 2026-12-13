package outbound

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/emailauth"
	"github.com/dml-labs/veyldock/internal/service"
	"github.com/dml-labs/veyldock/internal/ws"
	"github.com/google/uuid"
)

// SendRequest contains parameters for composing, replying, or forwarding an email from an alias.
type SendRequest struct {
	To                 string
	CC                 []string
	BCC                []string
	Subject            string
	TextBody           string
	HTMLBody           string
	ReplyToEmailID     string
	ForwardEmailID     string
	IncludeAttachments bool
	Attachments        []*domain.AttachmentInput
}

// Service coordinates outbound email sending, Direct MX delivery, DKIM signing,
// persistent retry queueing, auto-forwarding rules, and mobile alert webhooks.
type Service struct {
	relays     domain.RelayRepository
	forwarding domain.ForwardingRepository
	alerts     domain.NotificationRepository
	emails     domain.EmailRepository
	mailboxes  domain.MailboxRepository
	queue      domain.QueueRepository
	domains    *service.DomainService
	hub        *ws.Hub
	httpClient *http.Client
	heloHost   string
	wakeCh     chan struct{}
}

// SetHub attaches the WebSocket hub so sent emails sync immediately across active sessions.
func (s *Service) SetHub(h *ws.Hub) {
	s.hub = h
}

// SetQueue attaches persistent queue storage, mailbox lookup (for bounce notices), and outbound EHLO hostname.
func (s *Service) SetQueue(q domain.QueueRepository, mailboxes domain.MailboxRepository, heloHost string) {
	s.queue = q
	s.mailboxes = mailboxes
	s.heloHost = strings.TrimSpace(heloHost)
}

// NewService constructs an outbound & notification Service.
func NewService(
	relays domain.RelayRepository,
	forwarding domain.ForwardingRepository,
	alerts domain.NotificationRepository,
	emails domain.EmailRepository,
	domains *service.DomainService,
) *Service {
	return &Service{
		relays:     relays,
		forwarding: forwarding,
		alerts:     alerts,
		emails:     emails,
		domains:    domains,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		wakeCh:     make(chan struct{}, 1),
	}
}

func (s *Service) effectiveHELO() string {
	if s.heloHost != "" {
		return s.heloHost
	}
	if s.domains != nil {
		if d := s.domains.DefaultDomain(); d != "" && d != "localhost" {
			return d
		}
	}
	return "veyldock.local"
}

// ResolveDelivery resolves the effective outbound delivery mechanism:
// relay config, delivery mode ("relay" or "direct_mx"), and source ("personal"|"server"|"none").
func (s *Service) ResolveDelivery(ctx context.Context, userID string) (*domain.SMTPRelay, string, string, error) {
	if userID != "" && userID != "__env_admin__" {
		personal, err := s.relays.GetForUser(ctx, userID)
		if err != nil {
			return nil, "", "none", err
		}
		if personal != nil && personal.Enabled && personal.Host != "" {
			return personal, domain.DeliveryModeRelay, "personal", nil
		}
	}

	global, err := s.relays.GetGlobal(ctx)
	if err != nil {
		return nil, "", "none", err
	}
	if global != nil && global.Enabled {
		if userID == "" || userID == "__env_admin__" || global.AllowUsers {
			mode := NormalizeDeliveryMode(global.DeliveryMode)
			if mode == domain.DeliveryModeDirectMX {
				return global, domain.DeliveryModeDirectMX, "server", nil
			}
			if global.Host != "" {
				return global, domain.DeliveryModeRelay, "server", nil
			}
		}
	}
	return nil, "", "none", nil
}

// ResolveRelay returns the effective enabled outbound config for userID ("personal" > "server"), or nil.
func (s *Service) ResolveRelay(ctx context.Context, userID string) (*domain.SMTPRelay, string, error) {
	relay, _, source, err := s.ResolveDelivery(ctx, userID)
	return relay, source, err
}

func (s *Service) dkimForAddress(fromAddr, overrideAddr string) *DKIMConfig {
	if s.domains == nil {
		return nil
	}
	effective := strings.TrimSpace(overrideAddr)
	if effective == "" {
		effective = strings.TrimSpace(fromAddr)
	}
	_, dom, ok := strings.Cut(strings.ToLower(effective), "@")
	if !ok || dom == "" {
		return nil
	}
	sel, privPEM, found := s.domains.GetSigningKey(dom)
	if !found {
		return nil
	}
	return &DKIMConfig{
		Domain:        dom,
		Selector:      sel,
		PrivateKeyPEM: privPEM,
	}
}

// SendFromMailbox sends an outbound message with mb as sender / Reply-To alias identity,
// persists a copy in Sent history, and broadcasts it over WebSocket.
func (s *Service) SendFromMailbox(ctx context.Context, userID string, mb *domain.Mailbox, req SendRequest) (string, *domain.Email, error) {
	if mb == nil {
		return "", nil, errors.New("mailbox is required")
	}
	relay, mode, _, err := s.ResolveDelivery(ctx, userID)
	if err != nil {
		return "", nil, err
	}
	if relay == nil {
		return "", nil, errors.New("no outbound SMTP relay or Direct MX delivery configured")
	}

	msg := Message{
		FromAddr: mb.Address,
		FromName: mb.Label,
		ReplyTo:  mb.Address,
		To:       strings.TrimSpace(req.To),
		CC:       req.CC,
		BCC:      req.BCC,
		Subject:  strings.TrimSpace(req.Subject),
		TextBody: req.TextBody,
		HTMLBody: req.HTMLBody,
	}

	if req.ReplyToEmailID != "" {
		if orig, err := s.emails.FindByID(ctx, req.ReplyToEmailID); err == nil && orig != nil {
			if origMsgID := getHeaderCI(orig.Headers, "Message-ID"); origMsgID != "" {
				msg.InReplyTo = origMsgID
				refs := strings.TrimSpace(getHeaderCI(orig.Headers, "References"))
				if refs != "" {
					msg.References = refs + " " + origMsgID
				} else {
					msg.References = origMsgID
				}
			}
		}
	}

	if req.ForwardEmailID != "" && req.IncludeAttachments {
		if orig, err := s.emails.FindByID(ctx, req.ForwardEmailID); err == nil && orig != nil {
			msg.Attachments = append(msg.Attachments, s.loadEmailAttachments(ctx, orig)...)
		}
	}
	for _, a := range req.Attachments {
		if a == nil || len(a.Data) == 0 {
			continue
		}
		msg.Attachments = append(msg.Attachments, &domain.AttachmentData{
			Attachment: domain.Attachment{
				Filename:    a.Filename,
				ContentType: a.ContentType,
				Size:        int64(len(a.Data)),
			},
			Data: a.Data,
		})
	}

	dkim := s.dkimForAddress(mb.Address, relay.FromAddress)
	prep, err := PrepareMessage(msg, relay.FromAddress, relay.FromName, dkim)
	if err != nil {
		return "", nil, err
	}
	msgID := prep.MessageID

	var deliverErr error
	if mode == domain.DeliveryModeDirectMX {
		deliverErr = SendDirectMX(ctx, s.effectiveHELO(), prep.EnvelopeFrom, prep.Recipients, prep.RawMIME)
	} else {
		deliverErr = SendRawViaRelay(ctx, relay, prep.EnvelopeFrom, prep.Recipients, prep.RawMIME)
	}
	if deliverErr != nil {
		deferred := false
		if !IsPermanentError(deliverErr) && s.queue != nil {
			job := &domain.OutboundJob{
				ID:            uuid.NewString(),
				Kind:          domain.JobKindEmail,
				UserID:        userID,
				MailboxID:     mb.ID,
				FromAddr:      mb.Address,
				EnvelopeFrom:  prep.EnvelopeFrom,
				Recipients:    prep.Recipients,
				Subject:       strings.TrimSpace(req.Subject),
				RawMIME:       string(prep.RawMIME),
				RelayOwnerKey: relay.OwnerKey,
				DeliveryMode:  mode,
				Status:        domain.JobStatusPending,
				Attempts:      1,
				MaxAttempts:   5,
				LastError:     deliverErr.Error(),
				NextRunAt:     time.Now().UTC().Add(retrySchedule[0]),
			}
			if qErr := s.queue.Enqueue(ctx, job); qErr == nil {
				slog.Warn("outbound: initial send deferred to retry queue", "mailbox", mb.Address, "mode", mode, "error", deliverErr)
				deferred = true
			}
		}
		if !deferred {
			return "", nil, deliverErr
		}
	}

	// Persist outbound copy in Sent folder (with full thread linking and attachments).
	sentFrom := mb.Address
	if strings.TrimSpace(mb.Label) != "" {
		sentFrom = fmt.Sprintf("%s <%s>", strings.TrimSpace(mb.Label), mb.Address)
	}
	headers := map[string]string{
		"Message-ID":      msgID,
		"From":            sentFrom,
		"To":              strings.TrimSpace(req.To),
		"Reply-To":        mb.Address,
		"X-VeylDock-Sent": "1",
	}
	if len(req.CC) > 0 {
		headers["Cc"] = strings.Join(req.CC, ", ")
	}
	if len(req.BCC) > 0 {
		headers["Bcc"] = strings.Join(req.BCC, ", ")
	}
	if msg.InReplyTo != "" {
		headers["In-Reply-To"] = msg.InReplyTo
	}
	if msg.References != "" {
		headers["References"] = msg.References
	}

	totalSize := int64(len(req.TextBody) + len(req.HTMLBody))
	for _, a := range msg.Attachments {
		if a != nil {
			totalSize += int64(len(a.Data))
		}
	}

	sentEmail := &domain.Email{
		ID:           uuid.NewString(),
		MailboxID:    mb.ID,
		MailboxLabel: mb.Label,
		From:         sentFrom,
		To:           strings.TrimSpace(req.To),
		Subject:      strings.TrimSpace(req.Subject),
		BodyText:     req.TextBody,
		BodyHTML:     req.HTMLBody,
		Headers:      headers,
		Size:         totalSize,
		IsRead:       true,
		IsSent:       true,
		ReceivedAt:   time.Now().UTC(),
	}

	if s.emails != nil {
		if err := s.emails.Save(ctx, sentEmail); err != nil {
			slog.Warn("outbound: failed to persist sent email", "mailbox", mb.Address, "error", err)
		} else {
			for _, att := range msg.Attachments {
				if att == nil || len(att.Data) == 0 {
					continue
				}
				savedAtt, attErr := s.emails.SaveAttachment(ctx, sentEmail.ID, &domain.AttachmentInput{
					Filename:    att.Filename,
					ContentType: att.ContentType,
					Data:        att.Data,
				})
				if attErr == nil && savedAtt != nil {
					sentEmail.Attachments = append(sentEmail.Attachments, savedAtt)
				}
			}
			if s.hub != nil {
				s.hub.BroadcastNewEmail(mb.Address, sentEmail)
			}
		}
	}

	return msgID, sentEmail, nil
}

// SubmissionInput holds parsed metadata from an external mail client SMTP Submission (port 587/465).
type SubmissionInput struct {
	UserID       string
	Mailbox      *domain.Mailbox
	EnvelopeFrom string
	Recipients   []string
	MessageID    string
	Subject      string
	ToHeader     string
	BodyText     string
	BodyHTML     string
	Headers      map[string]string
	Attachments  []*domain.AttachmentInput
	RawMIME      []byte
}

// SubmitExternalMail signs (when DKIM is active), persists to Sent history, and queues/dispatches
// a message submitted via authenticated SMTP Submission (:587 / :465).
func (s *Service) SubmitExternalMail(ctx context.Context, in SubmissionInput) (string, error) {
	if in.Mailbox == nil {
		return "", errors.New("mailbox is required")
	}
	relay, mode, _, err := s.ResolveDelivery(ctx, in.UserID)
	if err != nil {
		return "", err
	}
	if relay == nil {
		return "", errors.New("outbound mail delivery is not configured on this server")
	}

	raw := StripWireHeader(in.RawMIME, "Bcc")
	if !hasRawHeader(raw, "DKIM-Signature") {
		if dkim := s.dkimForAddress(in.Mailbox.Address, relay.FromAddress); dkim != nil {
			if signed, sErr := emailauth.SignMessage(raw, dkim.Domain, dkim.Selector, dkim.PrivateKeyPEM); sErr == nil {
				raw = signed
			}
		}
	}

	envFrom := strings.TrimSpace(in.EnvelopeFrom)
	if envFrom == "" {
		envFrom = in.Mailbox.Address
	}
	if mode == domain.DeliveryModeRelay && strings.TrimSpace(relay.FromAddress) != "" {
		envFrom = strings.TrimSpace(relay.FromAddress)
	}

	msgID := in.MessageID
	if msgID == "" {
		msgID = fmt.Sprintf("<%s@%s>", uuid.NewString(), in.Mailbox.Domain)
	}

	if in.Headers == nil {
		in.Headers = make(map[string]string)
	}
	if !hasHeaderIgnoreCase(in.Headers, "Message-ID") {
		in.Headers["Message-ID"] = msgID
	}
	in.Headers["X-VeylDock-Sent"] = "1"
	in.Headers["X-VeylDock-Submission"] = "1"

	sentFrom := in.Mailbox.Address
	if strings.TrimSpace(in.Mailbox.Label) != "" {
		sentFrom = fmt.Sprintf("%s <%s>", strings.TrimSpace(in.Mailbox.Label), in.Mailbox.Address)
	}

	sentEmail := &domain.Email{
		ID:           uuid.NewString(),
		MailboxID:    in.Mailbox.ID,
		MailboxLabel: in.Mailbox.Label,
		From:         sentFrom,
		To:           coalesceNonEmpty(in.ToHeader, strings.Join(in.Recipients, ", ")),
		Subject:      in.Subject,
		BodyText:     in.BodyText,
		BodyHTML:     in.BodyHTML,
		Headers:      in.Headers,
		Size:         int64(len(raw)),
		IsRead:       true,
		IsSent:       true,
		ReceivedAt:   time.Now().UTC(),
	}
	if s.emails != nil {
		if err := s.emails.Save(ctx, sentEmail); err == nil {
			for _, att := range in.Attachments {
				if att == nil || len(att.Data) == 0 {
					continue
				}
				if saved, attErr := s.emails.SaveAttachment(ctx, sentEmail.ID, att); attErr == nil && saved != nil {
					sentEmail.Attachments = append(sentEmail.Attachments, saved)
				}
			}
			if s.hub != nil {
				s.hub.BroadcastNewEmail(in.Mailbox.Address, sentEmail)
			}
		}
	}

	if s.queue != nil {
		job := &domain.OutboundJob{
			ID:            uuid.NewString(),
			Kind:          domain.JobKindSubmission,
			UserID:        in.UserID,
			MailboxID:     in.Mailbox.ID,
			FromAddr:      in.Mailbox.Address,
			EnvelopeFrom:  envFrom,
			Recipients:    in.Recipients,
			Subject:       in.Subject,
			RawMIME:       string(raw),
			RelayOwnerKey: relay.OwnerKey,
			DeliveryMode:  mode,
			EmailID:       sentEmail.ID,
			Status:        domain.JobStatusPending,
			MaxAttempts:   5,
			NextRunAt:     time.Now().UTC(),
		}
		if err := s.queue.Enqueue(ctx, job); err != nil {
			return "", err
		}
		s.wakeWorker()
		return msgID, nil
	}

	if mode == domain.DeliveryModeDirectMX {
		if err := SendDirectMX(ctx, s.effectiveHELO(), envFrom, in.Recipients, raw); err != nil {
			return "", err
		}
	} else {
		if err := SendRawViaRelay(ctx, relay, envFrom, in.Recipients, raw); err != nil {
			return "", err
		}
	}
	return msgID, nil
}

// HandleIncomingEmail queues user auto-forwarding rules and mobile/webhook alerts
// for a newly delivered email using the persistent retry worker when enabled.
func (s *Service) HandleIncomingEmail(mb *domain.Mailbox, email *domain.Email) {
	if s == nil || mb == nil || email == nil || mb.UserID == "" {
		return
	}
	if s.queue != nil {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			s.enqueueAutoForwards(ctx, mb, email)
			s.enqueueAlerts(ctx, mb, email)
			s.wakeWorker()
		}()
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()

		s.runAutoForward(ctx, mb, email)
		s.runAlerts(ctx, mb, email)
	}()
}

func (s *Service) enqueueAutoForwards(ctx context.Context, mb *domain.Mailbox, email *domain.Email) {
	if hasHeaderIgnoreCase(email.Headers, "X-VeylDock-Forwarded") {
		return
	}
	rules, err := s.forwarding.ListActiveForMailbox(ctx, mb.UserID, mb.ID)
	if err != nil || len(rules) == 0 {
		return
	}
	relay, mode, _, err := s.ResolveDelivery(ctx, mb.UserID)
	if err != nil || relay == nil {
		return
	}

	var atts []*domain.AttachmentData
	attsLoaded := false
	dkim := s.dkimForAddress(mb.Address, relay.FromAddress)

	for _, rule := range rules {
		if !ruleMatches(rule, email) {
			continue
		}
		target := strings.ToLower(strings.TrimSpace(rule.TargetAddress))
		if target == "" || strings.EqualFold(target, mb.Address) {
			continue
		}
		if _, dom, ok := strings.Cut(target, "@"); ok && s.domains != nil {
			if _, servedHere := s.domains.GetEnabled(dom); servedHere && strings.EqualFold(target, mb.Address) {
				continue
			}
		}
		if !attsLoaded && len(email.Attachments) > 0 {
			atts = s.loadEmailAttachments(ctx, email)
			attsLoaded = true
		}

		aliasTag := mb.Address
		if mb.Label != "" {
			aliasTag = fmt.Sprintf("%s (%s)", mb.Label, mb.Address)
		}
		bannerText := fmt.Sprintf("---------- Forwarded by VeylDock (%s) ----------\nFrom: %s\nTo: %s\nSubject: %s\n\n%s",
			aliasTag, email.From, email.To, email.Subject, email.BodyText)
		subj := email.Subject
		if subj == "" {
			subj = "(no subject)"
		}
		if mb.Label != "" {
			subj = fmt.Sprintf("[%s] %s", mb.Label, subj)
		}

		fwdMsg := Message{
			FromAddr: mb.Address,
			FromName: aliasTag,
			ReplyTo:  coalesceNonEmpty(email.From, mb.Address),
			To:       rule.TargetAddress,
			Subject:  subj,
			TextBody: bannerText,
			HTMLBody: email.BodyHTML,
			ExtraHeaders: map[string]string{
				"X-VeylDock-Forwarded": "1",
				"X-VeylDock-Alias":     mb.Address,
			},
			Attachments: atts,
		}
		prep, pErr := PrepareMessage(fwdMsg, relay.FromAddress, relay.FromName, dkim)
		if pErr != nil {
			slog.Warn("outbound: prepare forward failed", "rule", rule.ID, "target", target, "error", pErr)
			continue
		}
		_ = s.queue.Enqueue(ctx, &domain.OutboundJob{
			ID:            uuid.NewString(),
			Kind:          domain.JobKindForward,
			UserID:        mb.UserID,
			MailboxID:     mb.ID,
			FromAddr:      mb.Address,
			EnvelopeFrom:  prep.EnvelopeFrom,
			Recipients:    prep.Recipients,
			Subject:       subj,
			RawMIME:       string(prep.RawMIME),
			RelayOwnerKey: relay.OwnerKey,
			DeliveryMode:  mode,
			EmailID:       email.ID,
			Status:        domain.JobStatusPending,
			MaxAttempts:   5,
			NextRunAt:     time.Now().UTC(),
		})
	}
}

func (s *Service) enqueueAlerts(ctx context.Context, mb *domain.Mailbox, email *domain.Email) {
	chans, err := s.alerts.ListActiveForMailbox(ctx, mb.UserID, mb.ID)
	if err != nil || len(chans) == 0 {
		return
	}
	otp := ExtractOTP(email)
	for _, ch := range chans {
		if ch.OTPOnly && otp == "" {
			continue
		}
		p, _ := json.Marshal(queuedAlertPayload{
			ChannelID: ch.ID,
			AliasAddr: mb.Address,
			AliasLbl:  mb.Label,
			EmailID:   email.ID,
			From:      email.From,
			To:        email.To,
			Subject:   email.Subject,
			Snippet:   email.Snippet(),
			OTP:       otp,
			Received:  email.ReceivedAt.UTC().Format(time.RFC3339Nano),
		})
		_ = s.queue.Enqueue(ctx, &domain.OutboundJob{
			ID:          uuid.NewString(),
			Kind:        domain.JobKindAlert,
			UserID:      mb.UserID,
			MailboxID:   mb.ID,
			Subject:     coalesceNonEmpty(email.Subject, ch.Type),
			PayloadJSON: string(p),
			ChannelID:   ch.ID,
			EmailID:     email.ID,
			Status:      domain.JobStatusPending,
			MaxAttempts: 4,
			NextRunAt:   time.Now().UTC(),
		})
	}
}

func (s *Service) runAutoForward(ctx context.Context, mb *domain.Mailbox, email *domain.Email) {
	if hasHeaderIgnoreCase(email.Headers, "X-VeylDock-Forwarded") {
		return
	}
	rules, err := s.forwarding.ListActiveForMailbox(ctx, mb.UserID, mb.ID)
	if err != nil || len(rules) == 0 {
		return
	}

	relay, _, err := s.ResolveRelay(ctx, mb.UserID)
	if err != nil || relay == nil {
		return
	}

	var atts []*domain.AttachmentData
	attsLoaded := false

	for _, rule := range rules {
		if !ruleMatches(rule, email) {
			continue
		}
		target := strings.ToLower(strings.TrimSpace(rule.TargetAddress))
		if target == "" || strings.EqualFold(target, mb.Address) {
			continue
		}
		// Avoid forwarding straight back into any mailbox served by this instance to prevent loops.
		if _, dom, ok := strings.Cut(target, "@"); ok && s.domains != nil {
			if _, servedHere := s.domains.GetEnabled(dom); servedHere && strings.EqualFold(target, mb.Address) {
				continue
			}
		}

		if !attsLoaded && len(email.Attachments) > 0 {
			atts = s.loadEmailAttachments(ctx, email)
			attsLoaded = true
		}

		aliasTag := mb.Address
		if mb.Label != "" {
			aliasTag = fmt.Sprintf("%s (%s)", mb.Label, mb.Address)
		}
		bannerText := fmt.Sprintf("---------- Forwarded by VeylDock (%s) ----------\nFrom: %s\nTo: %s\nSubject: %s\n\n%s",
			aliasTag, email.From, email.To, email.Subject, email.BodyText)
		subj := email.Subject
		if subj == "" {
			subj = "(no subject)"
		}
		if mb.Label != "" {
			subj = fmt.Sprintf("[%s] %s", mb.Label, subj)
		}

		fwdMsg := Message{
			FromAddr: mb.Address,
			FromName: aliasTag,
			ReplyTo:  coalesceNonEmpty(email.From, mb.Address),
			To:       rule.TargetAddress,
			Subject:  subj,
			TextBody: bannerText,
			HTMLBody: email.BodyHTML,
			ExtraHeaders: map[string]string{
				"X-VeylDock-Forwarded": "1",
				"X-VeylDock-Alias":     mb.Address,
			},
			Attachments: atts,
		}
		if _, err := Send(ctx, relay, fwdMsg); err != nil {
			slog.Warn("outbound: auto-forward failed", "rule", rule.ID, "target", target, "error", err)
		} else {
			slog.Info("outbound: auto-forwarded email", "rule", rule.ID, "from_alias", mb.Address, "to", target)
		}
	}
}

func (s *Service) runAlerts(ctx context.Context, mb *domain.Mailbox, email *domain.Email) {
	chans, err := s.alerts.ListActiveForMailbox(ctx, mb.UserID, mb.ID)
	if err != nil || len(chans) == 0 {
		return
	}

	otp := ExtractOTP(email)
	for _, ch := range chans {
		if ch.OTPOnly && otp == "" {
			continue
		}
		if err := s.dispatchChannel(ctx, ch, mb, email, otp); err != nil {
			slog.Warn("notify: dispatch failed", "channel", ch.ID, "type", ch.Type, "error", err)
		}
	}
}

// TestChannel sends a test alert to verify user notification configuration.
func (s *Service) TestChannel(ctx context.Context, ch *domain.NotificationChannel) error {
	sample := &domain.Email{
		ID:         "test-notification",
		From:       "alerts@veyldock.local",
		To:         "alias@veyldock.local",
		Subject:    "VeylDock Test Notification (OTP 482910)",
		BodyText:   "Your verification code is 482910. Mobile alerts are working!",
		ReceivedAt: time.Now().UTC(),
	}
	sampleMB := &domain.Mailbox{
		Address: "alias@veyldock.local",
		Label:   "Test",
	}
	return s.dispatchChannel(ctx, ch, sampleMB, sample, "482910")
}

func (s *Service) dispatchChannel(
	ctx context.Context,
	ch *domain.NotificationChannel,
	mb *domain.Mailbox,
	email *domain.Email,
	otp string,
) error {
	var cfg domain.ChannelConfig
	if err := json.Unmarshal([]byte(ch.Config), &cfg); err != nil {
		return errors.New("invalid channel config")
	}

	aliasDisplay := mb.Address
	if mb.Label != "" {
		aliasDisplay = mb.Label + " <" + mb.Address + ">"
	}
	title := email.Subject
	if title == "" {
		title = "(no subject)"
	}
	if otp != "" {
		title = fmt.Sprintf("Code %s · %s", otp, title)
	}
	snippet := email.Snippet()
	bodySummary := fmt.Sprintf("To: %s\nFrom: %s\n%s", aliasDisplay, email.From, snippet)

	switch ch.Type {
	case "ntfy":
		return s.sendNtfy(ctx, cfg, title, bodySummary)
	case "telegram":
		return s.sendTelegram(ctx, cfg, title, aliasDisplay, email.From, snippet, otp)
	case "discord":
		return s.sendDiscord(ctx, cfg, title, aliasDisplay, email.From, snippet)
	case "webhook":
		return s.sendWebhook(ctx, cfg, mb, email, otp)
	default:
		return fmt.Errorf("unsupported channel type %q", ch.Type)
	}
}

func (s *Service) sendNtfy(ctx context.Context, cfg domain.ChannelConfig, title, body string) error {
	server := strings.TrimRight(strings.TrimSpace(cfg.ServerURL), "/")
	if server == "" {
		server = "https://ntfy.sh"
	}
	topic := strings.TrimLeft(strings.TrimSpace(cfg.Topic), "/")
	if topic == "" {
		return errors.New("ntfy topic is required")
	}
	endpoint := server + "/" + url.PathEscape(topic)
	if err := ValidateAlertURL(endpoint); err != nil {
		return err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Title", sanitizeHeader(title))
	req.Header.Set("Tags", "envelope")
	if cfg.Token != "" {
		req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(cfg.Token))
	}
	return s.doHTTP(req)
}

func (s *Service) sendTelegram(ctx context.Context, cfg domain.ChannelConfig, title, to, from, snippet, otp string) error {
	tok := strings.TrimSpace(cfg.BotToken)
	chatID := strings.TrimSpace(cfg.ChatID)
	if tok == "" || chatID == "" {
		return errors.New("telegram botToken and chatId are required")
	}
	endpoint := "https://api.telegram.org/bot" + tok + "/sendMessage"

	var msg strings.Builder
	msg.WriteString("VeylDock: ")
	msg.WriteString(title)
	if otp != "" {
		msg.WriteString("\nCode: ")
		msg.WriteString(otp)
	}
	msg.WriteString("\nTo: ")
	msg.WriteString(to)
	msg.WriteString("\nFrom: ")
	msg.WriteString(from)
	if snippet != "" {
		msg.WriteString("\n\n")
		msg.WriteString(snippet)
	}

	payload, _ := json.Marshal(map[string]any{
		"chat_id": chatID,
		"text":    msg.String(),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return s.doHTTP(req)
}

func (s *Service) sendDiscord(ctx context.Context, cfg domain.ChannelConfig, title, to, from, snippet string) error {
	endpoint := strings.TrimSpace(cfg.WebhookURL)
	if err := ValidateAlertURL(endpoint); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{
		"username": "VeylDock",
		"embeds": []map[string]any{
			{
				"title":       truncateText(title, 250),
				"description": truncateText(snippet, 1000),
				"color":       1096065, // emerald
				"fields": []map[string]any{
					{"name": "Alias", "value": truncateText(to, 250), "inline": true},
					{"name": "From", "value": truncateText(from, 250), "inline": true},
				},
			},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	return s.doHTTP(req)
}

func (s *Service) sendWebhook(ctx context.Context, cfg domain.ChannelConfig, mb *domain.Mailbox, email *domain.Email, otp string) error {
	endpoint := strings.TrimSpace(cfg.WebhookURL)
	if err := ValidateAlertURL(endpoint); err != nil {
		return err
	}
	payload, _ := json.Marshal(map[string]any{
		"event":      "new_email",
		"emailId":    email.ID,
		"mailbox":    mb.Address,
		"aliasLabel": mb.Label,
		"from":       email.From,
		"to":         email.To,
		"subject":    email.Subject,
		"snippet":    email.Snippet(),
		"otp":        otp,
		"receivedAt": email.ReceivedAt,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.Token != "" {
		mac := hmac.New(sha256.New, []byte(cfg.Token))
		mac.Write(payload)
		req.Header.Set("X-VeylDock-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	return s.doHTTP(req)
}

func (s *Service) doHTTP(req *http.Request) error {
	resp, err := s.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("alert endpoint returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// ValidateAlertURL validates webhook URL schemes and rejects cloud metadata link-local IPs.
func ValidateAlertURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return errors.New("invalid URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("URL must use http or https")
	}
	host := u.Hostname()
	if host == "" {
		return errors.New("URL host is required")
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLinkLocalUnicast() {
		return errors.New("link-local metadata URLs are not permitted")
	}
	return nil
}

// ExtractOTP detects common 4-8 digit verification/OTP codes from subject or body.
func ExtractOTP(email *domain.Email) string {
	return service.ExtractOTP(email)
}

func (s *Service) loadEmailAttachments(ctx context.Context, email *domain.Email) []*domain.AttachmentData {
	if len(email.Attachments) == 0 || s.emails == nil {
		return nil
	}
	out := make([]*domain.AttachmentData, 0, len(email.Attachments))
	for _, meta := range email.Attachments {
		if meta == nil || meta.IsInline {
			continue
		}
		if data, err := s.emails.GetAttachment(ctx, meta.ID); err == nil && data != nil {
			out = append(out, data)
		}
	}
	return out
}

func ruleMatches(rule *domain.ForwardingRule, email *domain.Email) bool {
	if mf := strings.ToLower(strings.TrimSpace(rule.MatchFrom)); mf != "" {
		if !strings.Contains(strings.ToLower(email.From), mf) {
			return false
		}
	}
	if ms := strings.ToLower(strings.TrimSpace(rule.MatchSubject)); ms != "" {
		haystack := strings.ToLower(email.Subject + "\n" + email.BodyText)
		if !strings.Contains(haystack, ms) {
			return false
		}
	}
	return true
}

func hasHeaderIgnoreCase(headers map[string]string, key string) bool {
	return getHeaderCI(headers, key) != ""
}

func getHeaderCI(headers map[string]string, key string) string {
	for k, v := range headers {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return ""
}

func coalesceNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func StripWireHeader(raw []byte, headerName string) []byte {
	s := string(normalizeCRLFBytes(raw))
	idx := strings.Index(s, "\r\n\r\n")
	var hdrPart, bodyPart string
	if idx >= 0 {
		hdrPart = s[:idx]
		bodyPart = s[idx+4:]
	} else {
		hdrPart = s
	}
	lines := strings.Split(hdrPart, "\r\n")
	kept := make([]string, 0, len(lines))
	skipCont := false
	prefix := strings.ToLower(headerName) + ":"
	for _, line := range lines {
		if len(line) > 0 && (line[0] == ' ' || line[0] == '\t') {
			if !skipCont {
				kept = append(kept, line)
			}
			continue
		}
		if strings.HasPrefix(strings.ToLower(line), prefix) {
			skipCont = true
			continue
		}
		skipCont = false
		kept = append(kept, line)
	}
	if idx >= 0 {
		return []byte(strings.Join(kept, "\r\n") + "\r\n\r\n" + bodyPart)
	}
	return []byte(strings.Join(kept, "\r\n"))
}

func normalizeCRLFBytes(in []byte) []byte {
	s := bytes.ReplaceAll(in, []byte("\r\n"), []byte("\n"))
	return bytes.ReplaceAll(s, []byte("\n"), []byte("\r\n"))
}

func hasRawHeader(raw []byte, name string) bool {
	s := string(normalizeCRLFBytes(raw))
	if idx := strings.Index(s, "\r\n\r\n"); idx >= 0 {
		s = s[:idx]
	}
	target := strings.ToLower(name) + ":"
	for _, line := range strings.Split(s, "\r\n") {
		if strings.HasPrefix(strings.ToLower(line), target) {
			return true
		}
	}
	return false
}

func truncateText(s string, max int) string {
	r := []rune(s)
	if len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}
