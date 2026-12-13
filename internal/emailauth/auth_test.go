package emailauth

import (
	"context"
	"net"
	"strings"
	"testing"
)

type mockDNSResolver struct {
	txts map[string][]string
	ips  map[string][]net.IPAddr
	mxs  map[string][]*net.MX
}

func (m *mockDNSResolver) LookupTXT(_ context.Context, name string) ([]string, error) {
	if res, ok := m.txts[strings.ToLower(strings.TrimSuffix(name, "."))]; ok {
		return res, nil
	}
	return nil, &net.DNSError{Name: name, IsNotFound: true}
}

func (m *mockDNSResolver) LookupIPAddr(_ context.Context, host string) ([]net.IPAddr, error) {
	if res, ok := m.ips[strings.ToLower(strings.TrimSuffix(host, "."))]; ok {
		return res, nil
	}
	return nil, &net.DNSError{Name: host, IsNotFound: true}
}

func (m *mockDNSResolver) LookupMX(_ context.Context, name string) ([]*net.MX, error) {
	if res, ok := m.mxs[strings.ToLower(strings.TrimSuffix(name, "."))]; ok {
		return res, nil
	}
	return nil, &net.DNSError{Name: name, IsNotFound: true}
}

func TestDKIMSignAndVerifyRoundTrip(t *testing.T) {
	kp, err := GenerateDKIMKeypair("veyldock", "example.com")
	if err != nil {
		t.Fatalf("GenerateDKIMKeypair: %v", err)
	}

	raw := []byte("From: Alice <alice@example.com>\r\n" +
		"To: bob@remote.test\r\n" +
		"Subject: Signed message\r\n" +
		"Message-ID: <123@example.com>\r\n" +
		"MIME-Version: 1.0\r\n" +
		"Content-Type: text/plain; charset=UTF-8\r\n\r\n" +
		"Hello from VeylDock!\r\n")

	signed, err := SignMessage(raw, "example.com", kp.Selector, kp.PrivateKeyPEM)
	if err != nil {
		t.Fatalf("SignMessage: %v", err)
	}

	resolver := &mockDNSResolver{
		txts: map[string][]string{
			"veyldock._domainkey.example.com": {kp.TXTRecord},
		},
	}

	res := VerifyDKIM(context.Background(), signed, resolver)
	if res.Status != "pass" {
		t.Fatalf("expected DKIM pass, got %s (%s)", res.Status, res.Reason)
	}

	// Tamper body and verify DKIM fails
	tampered := strings.Replace(string(signed), "Hello from VeylDock!", "Tampered body!", 1)
	failRes := VerifyDKIM(context.Background(), []byte(tampered), resolver)
	if failRes.Status != "fail" {
		t.Fatalf("expected DKIM fail on tampered body, got %s", failRes.Status)
	}
}

func TestSPFAndDMARCEvaluation(t *testing.T) {
	resolver := &mockDNSResolver{
		txts: map[string][]string{
			"sender.example":        {"v=spf1 ip4:203.0.113.0/24 -all"},
			"_dmarc.sender.example": {"v=DMARC1; p=reject; adkim=r; aspf=r"},
		},
	}

	ipPass := net.ParseIP("203.0.113.42")
	summary := EvaluateIncoming(
		context.Background(),
		ipPass,
		"mail.sender.example",
		"bounce@sender.example",
		"Alice <alice@mail.sender.example>",
		[]byte("From: Alice <alice@mail.sender.example>\r\nSubject: Hi\r\n\r\nBody\r\n"),
		"veyldock.test",
		resolver,
	)

	if summary.SPF.Status != "pass" {
		t.Fatalf("expected SPF pass, got %s (%s)", summary.SPF.Status, summary.SPF.Reason)
	}
	if summary.DMARC.Status != "pass" {
		t.Fatalf("expected DMARC relaxed alignment pass, got %s (%s)", summary.DMARC.Status, summary.DMARC.Reason)
	}

	ipFail := net.ParseIP("198.51.100.99")
	failSummary := EvaluateIncoming(
		context.Background(),
		ipFail,
		"rogue.host",
		"spoof@sender.example",
		"Alice <alice@sender.example>",
		[]byte("From: Alice <alice@sender.example>\r\nSubject: Hi\r\n\r\nBody\r\n"),
		"veyldock.test",
		resolver,
	)
	if failSummary.SPF.Status != "fail" {
		t.Fatalf("expected SPF fail, got %s", failSummary.SPF.Status)
	}
	if failSummary.DMARC.Status != "fail" {
		t.Fatalf("expected DMARC fail, got %s", failSummary.DMARC.Status)
	}
}
