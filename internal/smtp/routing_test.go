package smtp

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/service"
	"github.com/dml-labs/veyldock/internal/storage"
	"github.com/dml-labs/veyldock/internal/ws"
)

func setupRoutingEnv(t *testing.T) (*storage.DB, *service.DomainService, *Backend) {
	t.Helper()
	db, err := storage.Open(":memory:")
	if err != nil {
		t.Fatalf("storage.Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	ctx := context.Background()
	cfg := &config.Config{
		SMTPDomain:          "example.com",
		SMTPDomains:         []string{"example.com"},
		MailboxTTL:          24 * time.Hour,
		MaxEmailsPerMailbox: 200,
	}
	domSvc, err := service.NewDomainService(ctx, cfg, db.Domains)
	if err != nil {
		t.Fatalf("NewDomainService: %v", err)
	}

	b := &Backend{
		domains:             domSvc,
		mailboxes:           db.Mailboxes,
		emails:              db.Emails,
		hub:                 ws.NewHub(),
		ctx:                 ctx,
		defaultTTL:          cfg.MailboxTTL,
		maxEmailsPerMailbox: cfg.MaxEmailsPerMailbox,
	}
	return db, domSvc, b
}

func TestRouting_PlusTagSubaddressAndPause(t *testing.T) {
	db, _, b := setupRoutingEnv(t)
	ctx := context.Background()

	mb := domain.NewMailboxWithOptions("shop", "example.com", "user-1", 24*time.Hour, true)
	if err := db.Mailboxes.Create(ctx, mb); err != nil {
		t.Fatalf("Create mailbox: %v", err)
	}

	sess := &session{backend: b, remoteAddr: "203.0.113.5:51234", heloHost: "mx.sender.test"}
	if err := sess.Mail("orders@amazon.test", nil); err != nil {
		t.Fatalf("Mail: %v", err)
	}
	if err := sess.Rcpt("shop+Amazon_2026!@example.com", nil); err != nil {
		t.Fatalf("Rcpt with +tag: %v", err)
	}
	raw := "From: orders@amazon.test\r\nTo: shop+Amazon_2026!@example.com\r\nSubject: Order #101\r\n\r\nThank you!\r\n"
	if err := sess.Data(strings.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}

	list, err := db.Emails.ListByMailbox(ctx, mb.ID, 10, 0)
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 email delivered to base mailbox, got %d (err=%v)", len(list), err)
	}
	em := list[0]
	if em.Headers["X-VeylDock-Subaddress"] != "+amazon_2026" {
		t.Fatalf("expected cleaned X-VeylDock-Subaddress header, got %q", em.Headers["X-VeylDock-Subaddress"])
	}
	if len(em.Tags) == 0 || em.Tags[0] != "amazon_2026" {
		t.Fatalf("expected normalized subaddress tag amazon_2026, got %v", em.Tags)
	}

	// Pausing base mailbox must block +tagged variants at SMTP RCPT
	mb.IsPaused = true
	if err := db.Mailboxes.Update(ctx, mb); err != nil {
		t.Fatalf("Update paused: %v", err)
	}
	sess2 := &session{backend: b, remoteAddr: "203.0.113.5:51235"}
	_ = sess2.Mail("promo@amazon.test", nil)
	if err := sess2.Rcpt("shop+promo@example.com", nil); err == nil {
		t.Fatal("expected paused base mailbox to reject +tag recipient at RCPT")
	}
}

func TestRouting_CatchAllAssignedUser(t *testing.T) {
	db, domSvc, b := setupRoutingEnv(t)
	ctx := context.Background()

	u := &domain.User{
		ID:           "owner-1",
		Username:     "familyadmin",
		PasswordHash: "x",
		Role:         domain.RoleUser,
		IsActive:     true,
		TokenVersion: 1,
	}
	if err := db.Users.Create(ctx, u); err != nil {
		t.Fatalf("Create user: %v", err)
	}
	if err := domSvc.Update(ctx, "example.com", true, true, true, ""); err != nil {
		t.Fatalf("Enable catch-all: %v", err)
	}
	if err := domSvc.SetCatchAllUser(ctx, "example.com", u.ID); err != nil {
		t.Fatalf("SetCatchAllUser: %v", err)
	}

	sess := &session{backend: b, remoteAddr: "203.0.113.9:42000", heloHost: "mx.billing.test"}
	_ = sess.Mail("invoices@stripe.test", nil)
	if err := sess.Rcpt("billing+q1@example.com", nil); err != nil {
		t.Fatalf("Rcpt: %v", err)
	}
	raw := "From: invoices@stripe.test\r\nTo: billing+q1@example.com\r\nSubject: Q1 Statement\r\n\r\nPaid.\r\n"
	if err := sess.Data(strings.NewReader(raw)); err != nil {
		t.Fatalf("Data: %v", err)
	}

	created, err := db.Mailboxes.FindByAddress(ctx, "billing@example.com")
	if err != nil || created == nil {
		t.Fatalf("expected catch-all base mailbox billing@example.com to be auto-created, err=%v", err)
	}
	if created.UserID != u.ID || !created.IsPermanent {
		t.Fatalf("expected catch-all mailbox owned permanently by %q, got userID=%q permanent=%v", u.ID, created.UserID, created.IsPermanent)
	}

	emails, err := db.Emails.ListByMailbox(ctx, created.ID, 10, 0)
	if err != nil || len(emails) != 1 {
		t.Fatalf("expected 1 email inside auto-created mailbox, got %d", len(emails))
	}
	if len(emails[0].Tags) == 0 || emails[0].Tags[0] != "q1" {
		t.Fatalf("expected q1 tag on catch-all subaddressed email, got %v", emails[0].Tags)
	}
}
