package service

import (
	"testing"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

func TestMatchBlockedPattern(t *testing.T) {
	if !MatchBlockedPattern("promo@shop.com", "Store <PROMO@shop.com>") {
		t.Fatal("expected exact sender match")
	}
	if !MatchBlockedPattern("@mail.spam.org", "bounce@alerts.mail.spam.org") {
		t.Fatal("expected @domain subdomain match")
	}
	if !MatchBlockedPattern("spam.org", "bad@spam.org") {
		t.Fatal("expected bare domain match")
	}
	if MatchBlockedPattern("spam.org", "good@notspam.org") {
		t.Fatal("unexpected partial suffix match")
	}
}

func TestEvaluateEmailRules_KeepOverridesDeleteAfter(t *testing.T) {
	rules := []*domain.EmailRule{
		{ID: "r1", Action: "delete_after", MatchOTP: true, DeleteAfterMins: 60, Enabled: true},
		{ID: "r2", Action: "keep", MatchSubject: "receipt", Enabled: true},
		{ID: "r3", Action: "archive", MatchNewsletter: true, Enabled: true},
	}

	now := time.Now().UTC()

	otpMail := &domain.Email{Subject: "Login", BodyText: "Your verification code is 482910", ReceivedAt: now}
	EvaluateEmailRules(rules, otpMail)
	if otpMail.AutoDeleteAt == nil || otpMail.AutoDeleteAt.Sub(now) != 60*time.Minute {
		t.Fatalf("expected 60m autoDeleteAt on OTP email, got %v", otpMail.AutoDeleteAt)
	}

	receiptMail := &domain.Email{
		Subject:    "Order receipt (code 482910)",
		BodyText:   "Your verification code is 482910",
		Headers:    map[string]string{"List-Unsubscribe": "<https://shop.com/unsub>"},
		ReceivedAt: now,
	}
	EvaluateEmailRules(rules, receiptMail)
	if receiptMail.AutoDeleteAt != nil {
		t.Fatalf("expected keep rule to preserve receipt permanently, got %v", receiptMail.AutoDeleteAt)
	}
	if !receiptMail.IsArchived {
		t.Fatal("expected newsletter archive rule to set IsArchived")
	}
}

func TestParseUnsubscribe(t *testing.T) {
	hdrs := map[string]string{
		"List-Unsubscribe":      "<mailto:unsub@news.com?subject=stop>, <https://news.com/unsub?id=42>",
		"List-Unsubscribe-Post": "List-Unsubscribe=One-Click",
	}
	res := ParseUnsubscribe(hdrs)
	if res.HTTPURL != "https://news.com/unsub?id=42" || !res.OneClickPost {
		t.Fatalf("unexpected HTTPS one-click parse: %+v", res)
	}
	if res.Mailto != "unsub@news.com" || res.MailSubject != "stop" {
		t.Fatalf("unexpected mailto parse: %+v", res)
	}
}
