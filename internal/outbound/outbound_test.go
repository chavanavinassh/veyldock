package outbound

import (
	"strings"
	"testing"

	"github.com/dml-labs/veyldock/internal/domain"
)

func TestExtractOTP(t *testing.T) {
	cases := []struct {
		name string
		em   *domain.Email
		want string
	}{
		{
			name: "verification keyword context",
			em:   &domain.Email{Subject: "Sign in", BodyText: "Your verification code is: 482910."},
			want: "482910",
		},
		{
			name: "6-digit subject code",
			em:   &domain.Email{Subject: "918273 for GitHub", BodyText: "Use this once."},
			want: "918273",
		},
		{
			name: "no otp",
			em:   &domain.Email{Subject: "Welcome", BodyText: "Thanks for joining."},
			want: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := ExtractOTP(tc.em); got != tc.want {
				t.Fatalf("ExtractOTP = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestBuildMIMEAndSanitization(t *testing.T) {
	raw, msgID, err := BuildMIME(Message{
		FromAddr:  "shop@example.com",
		FromName:  "Shopping",
		ReplyTo:   "shop@example.com",
		To:        "vendor@other.com, billing@other.com",
		CC:        []string{"team@example.com"},
		BCC:       []string{"secret@example.com"},
		Subject:   "Question\r\nBcc: evil@attacker.com",
		TextBody:  "Hello,\nWhen will my package ship?",
		HTMLBody:  "<p>Hello,<br>When will my package ship?</p>",
		InReplyTo: "<orig-1@other.com>",
	})
	if err != nil {
		t.Fatalf("BuildMIME: %v", err)
	}
	if msgID == "" {
		t.Fatal("expected generated Message-ID")
	}
	out := string(raw)
	if strings.Contains(out, "\r\nBcc:") || strings.Contains(out, "secret@example.com") {
		t.Fatal("BCC or injected header leaked into wire MIME output")
	}
	if !strings.Contains(out, "Cc: team@example.com") {
		t.Fatalf("missing Cc header:\n%s", out)
	}
	if !strings.Contains(out, "Reply-To: shop@example.com") {
		t.Fatalf("missing Reply-To header:\n%s", out)
	}
	if !strings.Contains(out, "In-Reply-To: <orig-1@other.com>") {
		t.Fatalf("missing In-Reply-To header:\n%s", out)
	}
}

func TestRuleMatchesAndAlertURL(t *testing.T) {
	email := &domain.Email{
		From:     "orders@amazon.com",
		Subject:  "Your receipt is ready",
		BodyText: "Total $19.99",
	}
	if !ruleMatches(&domain.ForwardingRule{MatchFrom: "amazon", MatchSubject: "receipt"}, email) {
		t.Fatal("expected rule to match")
	}
	if ruleMatches(&domain.ForwardingRule{MatchSubject: "password reset"}, email) {
		t.Fatal("unexpected rule match")
	}

	if err := ValidateAlertURL("https://ntfy.sh/my-topic"); err != nil {
		t.Fatalf("expected valid ntfy url: %v", err)
	}
	if err := ValidateAlertURL("http://169.254.169.254/latest/meta-data"); err == nil {
		t.Fatal("expected link-local metadata URL to be rejected")
	}
	if err := ValidateAlertURL("ftp://example.com"); err == nil {
		t.Fatal("expected non-http scheme to be rejected")
	}
}
