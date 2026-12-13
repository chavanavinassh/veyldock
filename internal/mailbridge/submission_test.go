package mailbridge

import (
	"bufio"
	"context"
	"encoding/base64"
	"net"
	"strings"
	"testing"

	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/outbound"
	"github.com/dml-labs/veyldock/internal/service"
)

func TestSubmissionServer_AuthAndOwnershipEnforcement(t *testing.T) {
	db, backend, user, mb, appToken := setupBridgeFixture(t)
	ctx := context.Background()

	domSvc, err := service.NewDomainService(ctx, &config.Config{
		SMTPDomain:  "localhost",
		SMTPDomains: []string{"localhost"},
	}, db.Domains)
	if err != nil {
		t.Fatalf("NewDomainService: %v", err)
	}
	_ = db.Relays.Upsert(ctx, &domain.SMTPRelay{
		ID:           "global",
		OwnerKey:     "global",
		DeliveryMode: domain.DeliveryModeDirectMX,
		Enabled:      true,
		AllowUsers:   true,
	})

	outSvc := outbound.NewService(db.Relays, db.Forwarding, db.Notifications, db.Emails, domSvc)
	outSvc.SetQueue(db.Queue, db.Mailboxes, "mail.localhost")

	srv := NewSubmissionServer(":0", backend, outSvc, domSvc, 1024*1024, false)
	clientConn, serverConn := net.Pipe()
	go srv.serveConn(serverConn)
	defer func() { _ = clientConn.Close(); _ = serverConn.Close() }()

	r := bufio.NewReader(clientConn)
	readResp := func() string {
		var sb strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatalf("submission read: %v", err)
			}
			sb.WriteString(line)
			if len(line) >= 4 && line[3] == ' ' {
				return sb.String()
			}
		}
	}
	sendCmd := func(cmd string) string {
		_, _ = clientConn.Write([]byte(cmd + "\r\n"))
		return readResp()
	}

	if banner := readResp(); !strings.HasPrefix(banner, "220 ") {
		t.Fatalf("unexpected banner: %s", banner)
	}
	if ehlo := sendCmd("EHLO client.local"); !strings.Contains(ehlo, "250 AUTH PLAIN LOGIN") {
		t.Fatalf("missing AUTH capability: %s", ehlo)
	}
	if unauth := sendCmd("MAIL FROM:<" + mb.Address + ">"); !strings.HasPrefix(unauth, "530 ") {
		t.Fatalf("expected 530 before auth, got: %s", unauth)
	}

	authPayload := base64.StdEncoding.EncodeToString([]byte("\x00" + user.Username + "\x00" + appToken))
	if authOK := sendCmd("AUTH PLAIN " + authPayload); !strings.HasPrefix(authOK, "235 ") {
		t.Fatalf("expected 235 auth ok, got: %s", authOK)
	}

	// Reject foreign/non-existent From alias
	if spoof := sendCmd("MAIL FROM:<other@localhost>"); !strings.HasPrefix(spoof, "550 ") {
		t.Fatalf("expected 550 for unowned alias, got: %s", spoof)
	}

	if mailOK := sendCmd("MAIL FROM:<" + mb.Address + ">"); !strings.HasPrefix(mailOK, "250 ") {
		t.Fatalf("expected 250 for owned alias, got: %s", mailOK)
	}
	if rcptOK := sendCmd("RCPT TO:<recipient@remote.example>"); !strings.HasPrefix(rcptOK, "250 ") {
		t.Fatalf("expected 250 recipient ok, got: %s", rcptOK)
	}
	if dataReady := sendCmd("DATA"); !strings.HasPrefix(dataReady, "354 ") {
		t.Fatalf("expected 354 data prompt, got: %s", dataReady)
	}

	rawMsg := "From: " + mb.Address + "\r\nTo: recipient@remote.example\r\nSubject: Submitted Mail\r\n\r\nHello world\r\n."
	if queued := sendCmd(rawMsg); !strings.HasPrefix(queued, "250 ") {
		t.Fatalf("expected 250 queued, got: %s", queued)
	}

	// Verify Sent copy persisted AND queued in outbound_queue
	sentList, err := db.Emails.ListByMailbox(ctx, mb.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListByMailbox: %v", err)
	}
	foundSent := false
	for _, em := range sentList {
		if em.IsSent && em.Subject == "Submitted Mail" {
			foundSent = true
		}
	}
	if !foundSent {
		t.Fatal("expected submitted message saved in Sent history")
	}
	stats, _ := db.Queue.Stats(ctx)
	if stats.Pending != 1 {
		t.Fatalf("expected 1 queued submission job, got %+v", stats)
	}
}
