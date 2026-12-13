package smtp

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"time"

	gosmtp "github.com/emersion/go-smtp"
	"github.com/google/uuid"

	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/emailauth"
	"github.com/dml-labs/veyldock/internal/metrics"
	"github.com/dml-labs/veyldock/internal/spam"
)

// session handles a single SMTP client connection.
type session struct {
	backend    *Backend
	remoteAddr string
	heloHost   string
	from       string
	to         []string
}

func (s *session) AuthPlain(_, _ string) error {
	// VeylDock is a receive-only MTA; we accept but do not verify credentials.
	return nil
}

func (s *session) Mail(from string, _ *gosmtp.MailOptions) error {
	s.from = from
	return nil
}

func (s *session) Rcpt(to string, _ *gosmtp.RcptOptions) error {
	addr := strings.ToLower(strings.TrimSpace(to))
	_, dom, ok := splitEmailAddress(addr)
	if !ok {
		return &gosmtp.SMTPError{
			Code:         550,
			EnhancedCode: gosmtp.EnhancedCode{5, 1, 1},
			Message:      "Invalid recipient address",
		}
	}
	if _, enabled := s.backend.domains.GetEnabled(dom); !enabled {
		return &gosmtp.SMTPError{
			Code:         550,
			EnhancedCode: gosmtp.EnhancedCode{5, 1, 1},
			Message:      "Relay access denied — domain not served here",
		}
	}
	if s.backend.spamFilter != nil && !s.backend.spamFilter.AllowIP(s.clientIP()) {
		return &gosmtp.SMTPError{
			Code:         421,
			EnhancedCode: gosmtp.EnhancedCode{4, 7, 0},
			Message:      "Too many messages from your IP — try again later",
		}
	}
	if s.backend.mailboxes != nil {
		if mb, _, err := s.resolveDeliveryMailbox(s.backend.ctx, addr); err == nil && mb != nil && !mb.IsExpired() && mb.IsPaused {
			return &gosmtp.SMTPError{
				Code:         550,
				EnhancedCode: gosmtp.EnhancedCode{5, 2, 1},
				Message:      "Mailbox is paused",
			}
		}
	}
	s.to = append(s.to, addr)
	return nil
}

func (s *session) Data(r io.Reader) error {
	if len(s.to) == 0 {
		return errors.New("no recipients")
	}

	opts := ParseOptions{
		MaxAttachmentBytes:      s.backend.maxAttachmentBytes,
		MaxTotalAttachmentBytes: s.backend.maxTotalAttachmentBytes,
		MaxBodyBytes:            s.backend.maxBodyBytes,
	}

	parsed, err := Parse(r, opts)
	if err != nil {
		return err
	}

	ctx := s.backend.ctx
	s.evaluateInboundAuth(ctx, parsed)

	var spamRes spam.CheckResult
	if s.backend.spamFilter != nil {
		spamRes = s.backend.spamFilter.CheckMessage(ctx, s.clientIP(), s.heloHost, s.from, s.to, parsed.Raw)
		if spamRes.Reject {
			slog.Warn("smtp: rejected message by spam filter", "from", s.from, "ip", s.clientIP(), "reason", spamRes.Reason)
			return &gosmtp.SMTPError{
				Code:         554,
				EnhancedCode: gosmtp.EnhancedCode{5, 7, 1},
				Message:      "Message rejected: " + spamRes.Reason,
			}
		}
		if parsed.Headers == nil {
			parsed.Headers = make(map[string]string)
		}
		if spamRes.Status != "" {
			parsed.Headers["X-Spam-Status"] = spamRes.Status
		}
		if spamRes.IsSpam {
			parsed.Headers["X-Spam-Flag"] = "YES"
		}
	}

	for _, addr := range s.to {
		local, dom, ok := splitEmailAddress(addr)
		if !ok {
			continue
		}
		domCfg, domOK := s.backend.domains.GetEnabled(dom)
		if !domOK {
			continue
		}

		mb, subTag, err := s.resolveDeliveryMailbox(ctx, addr)
		if err != nil {
			slog.Error("smtp: lookup mailbox", "addr", addr, "error", err)
			continue
		}

		if mb == nil || mb.IsExpired() {
			if !domCfg.CatchAll {
				slog.Debug("smtp: no active mailbox for address", "addr", addr)
				continue
			}
			// Catch-all domain: clean expired entry if any and auto-provision mailbox.
			if mb != nil && mb.IsExpired() {
				_ = s.backend.mailboxes.Delete(ctx, mb.ID)
			}
			targetLocal := local
			if baseLocal, tagPart, hasPlus := strings.Cut(local, "+"); hasPlus && baseLocal != "" {
				targetLocal = baseLocal
				subTag = cleanSubaddressTag(tagPart)
			}
			if err := domain.ValidateLocalPart(targetLocal); err != nil {
				slog.Debug("smtp: catch-all skipped invalid local part", "addr", addr, "error", err)
				continue
			}
			ownerID := strings.TrimSpace(domCfg.CatchAllUserID)
			permanent := ownerID != ""
			mb = domain.NewMailboxWithOptions(targetLocal, dom, ownerID, s.backend.defaultTTL, permanent)
			if err := s.backend.mailboxes.Create(ctx, mb); err != nil {
				slog.Error("smtp: catch-all create mailbox", "addr", addr, "error", err)
				continue
			}
			metrics.MailboxesCreated.WithLabelValues(dom).Inc()
		}

		if mb.IsPaused {
			slog.Info("smtp: mailbox is paused, dropping incoming email", "addr", addr)
			continue
		}

		fromAddr := coalesce(parsed.From, s.from)
		if mb.UserID != "" && s.backend.privacy != nil && s.backend.privacy.IsSenderBlocked(ctx, mb.UserID, mb.ID, fromAddr) {
			slog.Info("smtp: blocked sender skipped", "addr", addr, "from", fromAddr)
			continue
		}

		// Per-mailbox flood protection.
		if s.backend.maxEmailsPerMailbox > 0 {
			cnt, err := s.backend.emails.CountByMailbox(ctx, mb.ID)
			if err == nil && cnt >= int64(s.backend.maxEmailsPerMailbox) {
				slog.Warn("smtp: mailbox email limit reached, dropping incoming email",
					"addr", addr, "limit", s.backend.maxEmailsPerMailbox)
				continue
			}
		}

		headersCopy := make(map[string]string, len(parsed.Headers)+1)
		for k, v := range parsed.Headers {
			headersCopy[k] = v
		}
		var initialTags []string
		if subTag != "" {
			headersCopy["X-VeylDock-Subaddress"] = "+" + subTag
			initialTags = appendUniqueStr(initialTags, subTag)
		}
		if spamRes.IsSpam {
			initialTags = appendUniqueStr(initialTags, "spam")
		}

		email := &domain.Email{
			ID:           uuid.NewString(),
			MailboxID:    mb.ID,
			MailboxLabel: mb.Label,
			From:         fromAddr,
			To:           addr,
			Subject:      parsed.Subject,
			BodyText:     parsed.TextBody,
			BodyHTML:     parsed.HTMLBody,
			Headers:      headersCopy,
			Tags:         initialTags,
			Size:         parsed.Size,
			IsRead:       false,
			ReceivedAt:   time.Now().UTC(),
		}

		if mb.UserID != "" && s.backend.privacy != nil {
			s.backend.privacy.ApplyIncomingRules(ctx, mb.UserID, mb.ID, email)
		}

		if err := s.backend.emails.Save(ctx, email); err != nil {
			slog.Error("smtp: save email", "error", err)
			continue
		}

		// Persist attachments & inline CID parts (failures are non-fatal).
		for _, att := range parsed.Attachments {
			a, err := s.backend.emails.SaveAttachment(ctx, email.ID, &domain.AttachmentInput{
				Filename:    att.Filename,
				ContentType: att.ContentType,
				Data:        att.Data,
				ContentID:   att.ContentID,
				IsInline:    att.IsInline,
			})
			if err != nil {
				slog.Warn("smtp: save attachment", "filename", att.Filename, "error", err)
				continue
			}
			email.Attachments = append(email.Attachments, a)
		}

		metrics.EmailsReceived.WithLabelValues(dom).Inc()
		s.backend.hub.BroadcastNewEmail(mb.Address, email)
		if s.backend.outbound != nil {
			s.backend.outbound.HandleIncomingEmail(mb, email)
		}
		slog.Info("smtp: email received",
			"to", addr,
			"mailbox", mb.Address,
			"subtag", subTag,
			"from", email.From,
			"subject", email.Subject,
			"attachments", len(email.Attachments),
			"skipped_attachments", parsed.Skipped,
		)
	}

	return nil
}

func (s *session) Reset() {
	s.from = ""
	s.to = nil
}

func (s *session) Logout() error { return nil }

func (s *session) clientIP() net.IP {
	if s.remoteAddr == "" {
		return nil
	}
	if host, _, err := net.SplitHostPort(s.remoteAddr); err == nil {
		return net.ParseIP(host)
	}
	return net.ParseIP(s.remoteAddr)
}

func (s *session) resolveDeliveryMailbox(ctx context.Context, addr string) (*domain.Mailbox, string, error) {
	mb, err := s.backend.mailboxes.FindByAddress(ctx, addr)
	if err != nil {
		return nil, "", err
	}
	if mb != nil && !mb.IsExpired() {
		return mb, "", nil
	}
	local, dom, ok := splitEmailAddress(addr)
	if !ok {
		return mb, "", nil
	}
	if baseLocal, tagPart, hasPlus := strings.Cut(local, "+"); hasPlus && baseLocal != "" {
		baseMb, bErr := s.backend.mailboxes.FindByAddress(ctx, baseLocal+"@"+dom)
		if bErr == nil && baseMb != nil && !baseMb.IsExpired() {
			return baseMb, cleanSubaddressTag(tagPart), nil
		}
	}
	return mb, "", nil
}

func cleanSubaddressTag(raw string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(raw)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
		if b.Len() >= 40 {
			break
		}
	}
	return strings.Trim(b.String(), "._-")
}

func appendUniqueStr(list []string, item string) []string {
	for _, existing := range list {
		if strings.EqualFold(existing, item) {
			return list
		}
	}
	return append(list, item)
}

func (s *session) evaluateInboundAuth(ctx context.Context, parsed *ParsedEmail) {
	if parsed == nil || len(parsed.Raw) == 0 {
		return
	}
	ip := s.clientIP()

	authservID := "veyldock.local"
	if s.backend != nil && s.backend.domains != nil {
		if def := s.backend.domains.DefaultDomain(); def != "" {
			authservID = def
		}
	}

	headerFrom := coalesce(parsed.From, s.from)
	summary := emailauth.EvaluateIncoming(ctx, ip, s.heloHost, s.from, headerFrom, parsed.Raw, authservID, nil)

	if parsed.Headers == nil {
		parsed.Headers = make(map[string]string)
	}
	_, hasUpstreamAuth := findHeaderCI(parsed.Headers, "Authentication-Results")
	_, hasUpstreamSPF := findHeaderCI(parsed.Headers, "Received-SPF")

	// Preserve upstream relay headers only when arriving over a local/private reverse-proxy hop;
	// for direct public MX connections or messages lacking upstream headers, set native checks.
	isLocalHop := ip == nil || ip.IsLoopback() || ip.IsPrivate()
	if !hasUpstreamAuth || !isLocalHop {
		parsed.Headers["Authentication-Results"] = summary.AuthenticationResults
	}
	if !hasUpstreamSPF || !isLocalHop {
		parsed.Headers["Received-SPF"] = summary.ReceivedSPF
	}
}

func findHeaderCI(headers map[string]string, target string) (string, bool) {
	for k, v := range headers {
		if strings.EqualFold(k, target) && strings.TrimSpace(v) != "" {
			return v, true
		}
	}
	return "", false
}

func splitEmailAddress(addr string) (local, dom string, ok bool) {
	at := strings.LastIndex(addr, "@")
	if at <= 0 || at >= len(addr)-1 {
		return "", "", false
	}
	return addr[:at], addr[at+1:], true
}

func coalesce(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
