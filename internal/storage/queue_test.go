package storage

import (
	"context"
	"testing"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

func TestDomainStore_DKIMPersistenceAndSealing(t *testing.T) {
	db := openTestDB(t)
	db.SetSealSecret([]byte("test-secret-32-bytes-key-for-dkim"))
	ctx := context.Background()

	dom := &domain.CustomDomain{
		Domain:    "custom.example",
		IsEnabled: true,
		Source:    "db",
	}
	if err := db.Domains.Upsert(ctx, dom); err != nil {
		t.Fatalf("Upsert domain: %v", err)
	}

	now := time.Now().UTC()
	if err := db.Domains.UpdateDKIM(ctx, "custom.example", "veyldock", "PRIVATE-KEY-PEM", "PUBKEY-B64", true, now); err != nil {
		t.Fatalf("UpdateDKIM: %v", err)
	}

	loaded, err := db.Domains.FindByName(ctx, "custom.example")
	if err != nil {
		t.Fatalf("FindByName: %v", err)
	}
	if !loaded.DKIMEnabled || !loaded.DKIMHasKey || loaded.DKIMPrivateKey != "PRIVATE-KEY-PEM" {
		t.Fatalf("unexpected DKIM state after unseal: %+v", loaded)
	}
	if loaded.DKIMTXTRecord != "v=DKIM1; k=rsa; p=PUBKEY-B64" {
		t.Fatalf("unexpected DKIM TXT record: %q", loaded.DKIMTXTRecord)
	}

	if err := db.Domains.SetDKIMEnabled(ctx, "custom.example", false); err != nil {
		t.Fatalf("SetDKIMEnabled: %v", err)
	}
	loaded2, _ := db.Domains.FindByName(ctx, "custom.example")
	if loaded2.DKIMEnabled {
		t.Fatal("expected DKIM to be paused")
	}
}

func TestQueueStore_LifecycleAndStats(t *testing.T) {
	db := openTestDB(t)
	db.SetSealSecret([]byte("queue-test-secret-key"))
	ctx := context.Background()

	now := time.Now().UTC()
	job := &domain.OutboundJob{
		ID:           "q-job-1",
		Kind:         domain.JobKindSubmission,
		UserID:       "u1",
		MailboxID:    "mb1",
		FromAddr:     "alice@custom.example",
		EnvelopeFrom: "alice@custom.example",
		Recipients:   []string{"bob@remote.org"},
		Subject:      "Queued subject",
		RawMIME:      "From: alice@custom.example\r\n\r\nHi!",
		DeliveryMode: domain.DeliveryModeDirectMX,
		Status:       domain.JobStatusPending,
		MaxAttempts:  5,
		NextRunAt:    now.Add(-time.Second),
	}
	if err := db.Queue.Enqueue(ctx, job); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	due, err := db.Queue.ClaimDue(ctx, now, 10)
	if err != nil {
		t.Fatalf("ClaimDue: %v", err)
	}
	if len(due) != 1 || due[0].RawMIME != "From: alice@custom.example\r\n\r\nHi!" {
		t.Fatalf("unexpected claimed job: %+v", due)
	}

	if err := db.Queue.MarkRetry(ctx, job.ID, "temporary 421", 1, now.Add(time.Minute)); err != nil {
		t.Fatalf("MarkRetry: %v", err)
	}
	if err := db.Queue.MarkSent(ctx, job.ID); err != nil {
		t.Fatalf("MarkSent: %v", err)
	}

	stats, err := db.Queue.Stats(ctx)
	if err != nil {
		t.Fatalf("Stats: %v", err)
	}
	if stats.Sent != 1 {
		t.Fatalf("expected 1 sent job, got %+v", stats)
	}
}
