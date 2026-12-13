package service

import (
	"context"
	"errors"
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

var (
	otpContextRe = regexp.MustCompile(`(?i)(?:code|otp|pin|passcode|verification|verify|token|confirm)[^0-9\n]{0,28}\b(\d{4,8})\b`)
	otpSubjectRe = regexp.MustCompile(`\b(\d{6})\b`)
	unsubAngleRe = regexp.MustCompile(`<([^>]+)>`)
)

// PrivacyService enforces user sender blocklists, evaluates automation rules,
// and parses safe List-Unsubscribe actions.
type PrivacyService struct {
	repo domain.PrivacyRepository
}

// NewPrivacyService constructs a PrivacyService.
func NewPrivacyService(repo domain.PrivacyRepository) *PrivacyService {
	return &PrivacyService{repo: repo}
}

// ExtractOTP detects common 4–8 digit verification/OTP codes from subject or body.
func ExtractOTP(email *domain.Email) string {
	if email == nil {
		return ""
	}
	haystack := strings.TrimSpace(email.Subject + "\n" + email.BodyText)
	if haystack == "" {
		return ""
	}
	if m := otpContextRe.FindStringSubmatch(haystack); len(m) > 1 {
		return m[1]
	}
	if m := otpSubjectRe.FindStringSubmatch(email.Subject); len(m) > 1 {
		return m[1]
	}
	return ""
}

// IsSenderBlocked checks whether sender matches any active blocklist entry for the mailbox owner.
func (s *PrivacyService) IsSenderBlocked(ctx context.Context, userID, mailboxID, from string) bool {
	if s == nil || s.repo == nil || userID == "" {
		return false
	}
	entries, err := s.repo.ListActiveBlockedForMailbox(ctx, userID, mailboxID)
	if err != nil || len(entries) == 0 {
		return false
	}
	for _, b := range entries {
		if MatchBlockedPattern(b.Pattern, from) {
			return true
		}
	}
	return false
}

// ApplyIncomingRules evaluates all active user rules for mailbox and mutates email flags/TTL.
func (s *PrivacyService) ApplyIncomingRules(ctx context.Context, userID, mailboxID string, email *domain.Email) {
	if s == nil || s.repo == nil || userID == "" || email == nil {
		return
	}
	rules, err := s.repo.ListActiveRulesForMailbox(ctx, userID, mailboxID)
	if err != nil || len(rules) == 0 {
		return
	}
	EvaluateEmailRules(rules, email)
}

// EvaluateEmailRules applies rule actions onto email in memory.
// Receipts/keep rules take precedence over delete_after so permanent receipts are preserved.
func EvaluateEmailRules(rules []*domain.EmailRule, email *domain.Email) {
	if email == nil {
		return
	}
	otp := ExtractOTP(email)
	isNewsletter := HasUnsubscribeHeader(email.Headers)

	keep := false
	deleteMins := 0

	for _, r := range rules {
		if !r.Enabled || !EmailRuleMatches(r, email, otp, isNewsletter) {
			continue
		}
		switch r.Action {
		case "archive":
			email.IsArchived = true
		case "star":
			email.IsStarred = true
		case "keep":
			keep = true
		case "tag":
			tag := strings.TrimSpace(r.TagName)
			if tag != "" && !containsFold(email.Tags, tag) {
				email.Tags = append(email.Tags, tag)
			}
		case "delete_after":
			if r.DeleteAfterMins > 0 && (deleteMins == 0 || r.DeleteAfterMins < deleteMins) {
				deleteMins = r.DeleteAfterMins
			}
		}
	}

	if !keep && deleteMins > 0 {
		base := email.ReceivedAt
		if base.IsZero() {
			base = time.Now().UTC()
		}
		exp := base.UTC().Add(time.Duration(deleteMins) * time.Minute)
		email.AutoDeleteAt = &exp
	}
}

func containsFold(slice []string, target string) bool {
	for _, s := range slice {
		if strings.EqualFold(s, target) {
			return true
		}
	}
	return false
}

// EmailRuleMatches checks whether rule matches email.
func EmailRuleMatches(rule *domain.EmailRule, email *domain.Email, detectedOTP string, isNewsletter bool) bool {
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
	if rule.MatchOTP && detectedOTP == "" {
		return false
	}
	if rule.MatchNewsletter && !isNewsletter {
		return false
	}
	return true
}

// MatchBlockedPattern matches an email address or domain block pattern against raw From header.
func MatchBlockedPattern(pattern, rawFrom string) bool {
	pat := strings.ToLower(strings.TrimSpace(pattern))
	if pat == "" {
		return false
	}
	senderAddr := extractEmailAddr(rawFrom)
	if senderAddr == "" {
		senderAddr = strings.ToLower(strings.TrimSpace(rawFrom))
	}
	_, senderDom, hasDom := strings.Cut(senderAddr, "@")

	if strings.HasPrefix(pat, "@") {
		domPat := strings.TrimPrefix(pat, "@")
		return hasDom && (senderDom == domPat || strings.HasSuffix(senderDom, "."+domPat))
	}
	if strings.Contains(pat, "@") {
		return senderAddr == pat
	}
	return hasDom && (senderDom == pat || strings.HasSuffix(senderDom, "."+pat))
}

func extractEmailAddr(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if parsed, err := mail.ParseAddress(raw); err == nil {
		return strings.ToLower(strings.TrimSpace(parsed.Address))
	}
	return strings.ToLower(raw)
}

// HasUnsubscribeHeader reports whether email headers advertise a List-Unsubscribe target.
func HasUnsubscribeHeader(headers map[string]string) bool {
	return HeaderIgnoreCase(headers, "List-Unsubscribe") != ""
}

// HeaderIgnoreCase retrieves a header value case-insensitively.
func HeaderIgnoreCase(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// UnsubscribeTargets contains safe parsed actions from List-Unsubscribe headers.
type UnsubscribeTargets struct {
	HTTPURL      string `json:"httpUrl,omitempty"`
	Mailto       string `json:"mailto,omitempty"`
	MailSubject  string `json:"mailSubject,omitempty"`
	MailBody     string `json:"mailBody,omitempty"`
	OneClickPost bool   `json:"oneClickPost"`
}

// ParseUnsubscribe extracts https:// and mailto: endpoints from RFC 2369 / RFC 8058 headers.
func ParseUnsubscribe(headers map[string]string) UnsubscribeTargets {
	raw := HeaderIgnoreCase(headers, "List-Unsubscribe")
	if raw == "" {
		return UnsubscribeTargets{}
	}
	postHdr := strings.ToLower(HeaderIgnoreCase(headers, "List-Unsubscribe-Post"))
	out := UnsubscribeTargets{
		OneClickPost: strings.Contains(postHdr, "list-unsubscribe=one-click"),
	}

	var candidates []string
	for _, m := range unsubAngleRe.FindAllStringSubmatch(raw, -1) {
		if len(m) > 1 {
			candidates = append(candidates, strings.TrimSpace(m[1]))
		}
	}
	if len(candidates) == 0 {
		for _, part := range strings.Split(raw, ",") {
			candidates = append(candidates, strings.TrimSpace(part))
		}
	}

	for _, c := range candidates {
		lower := strings.ToLower(c)
		if strings.HasPrefix(lower, "https://") && out.HTTPURL == "" {
			out.HTTPURL = c
		} else if strings.HasPrefix(lower, "mailto:") && out.Mailto == "" {
			if u, err := url.Parse(c); err == nil && u.Opaque != "" {
				out.Mailto = u.Opaque
				q := u.Query()
				out.MailSubject = q.Get("subject")
				out.MailBody = q.Get("body")
			}
		}
	}
	if out.HTTPURL == "" {
		out.OneClickPost = false
	}
	return out
}

// ValidatePublicHTTPSURL prevents SSRF by requiring HTTPS and rejecting private/loopback DNS IPs.
func ValidatePublicHTTPSURL(ctx context.Context, raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return errors.New("invalid unsubscribe URL")
	}
	if !strings.EqualFold(u.Scheme, "https") {
		return errors.New("one-click unsubscribe POST requires an https:// URL")
	}
	host := u.Hostname()
	if host == "" || strings.EqualFold(host, "localhost") {
		return errors.New("refusing private unsubscribe host")
	}
	if ip := net.ParseIP(host); ip != nil {
		if isRestrictedIP(ip) {
			return errors.New("refusing internal unsubscribe IP")
		}
		return nil
	}
	ips, err := (&net.Resolver{}).LookupIPAddr(ctx, host)
	if err != nil || len(ips) == 0 {
		return errors.New("could not resolve unsubscribe host")
	}
	for _, addr := range ips {
		if isRestrictedIP(addr.IP) {
			return errors.New("unsubscribe host resolved to restricted IP")
		}
	}
	return nil
}

func isRestrictedIP(ip net.IP) bool {
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified()
}
