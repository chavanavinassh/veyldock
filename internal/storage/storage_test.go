package storage

import (
	"context"
	"testing"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

// openTestDB opens an in-memory SQLite database and runs migrations.
func openTestDB(t *testing.T) *DB {
	t.Helper()
	db, err := Open(":memory:")
	if err != nil {
		t.Fatalf("openTestDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func newTestMailbox(localPart string) *domain.Mailbox {
	return domain.NewMailboxWithLocal(localPart, "test.local", 24*time.Hour)
}

// ── Mailbox store ──────────────────────────────────────────────────────────

func TestMailboxStore_CreateAndFind(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	mb := newTestMailbox("testuser")
	if err := db.Mailboxes.Create(ctx, mb); err != nil {
		t.Fatalf("Create: %v", err)
	}

	found, err := db.Mailboxes.FindByAddress(ctx, mb.Address)
	if err != nil {
		t.Fatalf("FindByAddress: %v", err)
	}
	if found == nil {
		t.Fatal("expected mailbox, got nil")
	}
	if found.ID != mb.ID {
		t.Errorf("ID = %q, want %q", found.ID, mb.ID)
	}
	if found.Address != mb.Address {
		t.Errorf("Address = %q, want %q", found.Address, mb.Address)
	}
}

func TestMailboxStore_FindByAddress_notFound(t *testing.T) {
	db := openTestDB(t)
	mb, err := db.Mailboxes.FindByAddress(context.Background(), "nobody@test.local")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if mb != nil {
		t.Errorf("expected nil, got %+v", mb)
	}
}

func TestMailboxStore_Delete(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	mb := newTestMailbox("deletetest")
	_ = db.Mailboxes.Create(ctx, mb)
	if err := db.Mailboxes.Delete(ctx, mb.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	found, _ := db.Mailboxes.FindByAddress(ctx, mb.Address)
	if found != nil {
		t.Error("expected mailbox to be deleted")
	}
}

func TestMailboxStore_DeleteExpired(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	// Create an already-expired mailbox.
	mb := &domain.Mailbox{
		ID:        "exp-id",
		Address:   "expired@test.local",
		LocalPart: "expired",
		Domain:    "test.local",
		ExpiresAt: time.Now().Add(-time.Second),
		CreatedAt: time.Now().Add(-time.Hour),
	}
	_ = db.Mailboxes.Create(ctx, mb)

	// Create a non-expired mailbox.
	alive := newTestMailbox("alive")
	_ = db.Mailboxes.Create(ctx, alive)

	n, err := db.Mailboxes.DeleteExpired(ctx)
	if err != nil {
		t.Fatalf("DeleteExpired: %v", err)
	}
	if n != 1 {
		t.Errorf("deleted %d, want 1", n)
	}

	// alive should still exist.
	found, _ := db.Mailboxes.FindByAddress(ctx, alive.Address)
	if found == nil {
		t.Error("alive mailbox was unexpectedly deleted")
	}
}

func TestMailboxStore_CountAll(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	for _, lp := range []string{"aa", "bb", "cc"} {
		_ = db.Mailboxes.Create(ctx, newTestMailbox(lp))
	}
	n, err := db.Mailboxes.CountAll(ctx)
	if err != nil {
		t.Fatalf("CountAll: %v", err)
	}
	if n != 3 {
		t.Errorf("count = %d, want 3", n)
	}
}

// ── Email store ────────────────────────────────────────────────────────────

func TestEmailStore_SaveAndList(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	mb := newTestMailbox("emailowner")
	_ = db.Mailboxes.Create(ctx, mb)

	e := &domain.Email{
		ID:         "email-001",
		MailboxID:  mb.ID,
		From:       "sender@example.com",
		To:         mb.Address,
		Subject:    "Test email",
		BodyText:   "Hello",
		ReceivedAt: time.Now(),
	}
	if err := db.Emails.Save(ctx, e); err != nil {
		t.Fatalf("Save: %v", err)
	}

	list, err := db.Emails.ListByMailbox(ctx, mb.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListByMailbox: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("got %d emails, want 1", len(list))
	}
	if list[0].Subject != "Test email" {
		t.Errorf("Subject = %q", list[0].Subject)
	}
}

func TestEmailStore_MarkRead(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	mb := newTestMailbox("readtest")
	_ = db.Mailboxes.Create(ctx, mb)

	e := &domain.Email{
		ID: "read-001", MailboxID: mb.ID,
		From: "a@b.com", To: mb.Address, Subject: "Unread",
		ReceivedAt: time.Now(),
	}
	_ = db.Emails.Save(ctx, e)

	if err := db.Emails.MarkRead(ctx, "read-001"); err != nil {
		t.Fatalf("MarkRead: %v", err)
	}

	found, err := db.Emails.FindByID(ctx, "read-001")
	if err != nil {
		t.Fatalf("FindByID: %v", err)
	}
	if !found.IsRead {
		t.Error("expected email to be marked as read")
	}
}

func TestEmailStore_Delete(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	mb := newTestMailbox("deltest")
	_ = db.Mailboxes.Create(ctx, mb)

	e := &domain.Email{
		ID: "del-001", MailboxID: mb.ID,
		From: "x@y.com", To: mb.Address, Subject: "Delete me",
		ReceivedAt: time.Now(),
	}
	_ = db.Emails.Save(ctx, e)
	_ = db.Emails.Delete(ctx, "del-001")

	found, err := db.Emails.FindByID(ctx, "del-001")
	if err != nil {
		t.Fatalf("FindByID after delete: %v", err)
	}
	if found != nil {
		t.Error("expected email to be deleted")
	}
}

func TestEmailStore_CountByMailbox(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	mb := newTestMailbox("countme")
	_ = db.Mailboxes.Create(ctx, mb)

	for i, subj := range []string{"a", "b", "c"} {
		_ = db.Emails.Save(ctx, &domain.Email{
			ID:         "cnt-00" + subj,
			MailboxID:  mb.ID,
			From:       "x@y.com",
			To:         mb.Address,
			Subject:    subj,
			ReceivedAt: time.Now().Add(time.Duration(i) * time.Second),
		})
	}

	n, err := db.Emails.CountByMailbox(ctx, mb.ID)
	if err != nil {
		t.Fatalf("CountByMailbox: %v", err)
	}
	if n != 3 {
		t.Errorf("count = %d, want 3", n)
	}
}


// ── User & Domain stores ───────────────────────────────────────────────────

func TestUserStore_CRUD(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	u := &domain.User{
		ID:             "user-1",
		Username:       "alice",
		DisplayName:    "Alice",
		Email:          "alice@example.com",
		PasswordHash:   "hash",
		Role:           domain.RoleUser,
		IsActive:       true,
		MaxMailboxes:   5,
		AllowedDomains: []string{"mail.example.com"},
		TokenVersion:   1,
	}
	if err := db.Users.Create(ctx, u); err != nil {
		t.Fatalf("Create user: %v", err)
	}

	got, err := db.Users.FindByUsername(ctx, "ALICE")
	if err != nil || got == nil {
		t.Fatalf("FindByUsername: err=%v user=%v", err, got)
	}
	if len(got.AllowedDomains) != 1 || got.AllowedDomains[0] != "mail.example.com" {
		t.Errorf("AllowedDomains = %v", got.AllowedDomains)
	}

	list, total, err := db.Users.List(ctx, "ali", "user", 10, 0)
	if err != nil || total != 1 || len(list) != 1 {
		t.Fatalf("List: err=%v total=%d len=%d", err, total, len(list))
	}

	if err := db.Users.Delete(ctx, u.ID); err != nil {
		t.Fatalf("Delete user: %v", err)
	}
}

func TestDomainStore_CRUD(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	if err := db.Domains.Upsert(ctx, &domain.CustomDomain{
		ID: "d1", Domain: "one.example.com", IsEnabled: true, IsDefault: true, Source: "env",
	}); err != nil {
		t.Fatalf("Upsert d1: %v", err)
	}
	if err := db.Domains.Upsert(ctx, &domain.CustomDomain{
		ID: "d2", Domain: "two.example.com", IsEnabled: true, CatchAll: true, Source: "db",
	}); err != nil {
		t.Fatalf("Upsert d2: %v", err)
	}
	if err := db.Domains.SetDefault(ctx, "two.example.com"); err != nil {
		t.Fatalf("SetDefault: %v", err)
	}

	d2, _ := db.Domains.FindByName(ctx, "two.example.com")
	if d2 == nil || !d2.IsDefault || !d2.CatchAll {
		t.Errorf("unexpected d2: %+v", d2)
	}
}

func TestMailboxAliasAndListByUser(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	u := &domain.User{
		ID: "u-alias", Username: "aliasuser", PasswordHash: "hash",
		Role: domain.RoleUser, IsActive: true, TokenVersion: 1,
	}
	if err := db.Users.Create(ctx, u); err != nil {
		t.Fatalf("Create user: %v", err)
	}

	mb1 := domain.NewMailboxWithOptions("shop", "example.com", u.ID, time.Hour, false)
	mb1.Label = "Shopping"
	mb1.Notes = "Online stores"
	mb2 := domain.NewMailboxWithOptions("bank", "example.com", u.ID, time.Hour, false)
	if err := db.Mailboxes.Create(ctx, mb1); err != nil {
		t.Fatalf("Create mb1: %v", err)
	}
	if err := db.Mailboxes.Create(ctx, mb2); err != nil {
		t.Fatalf("Create mb2: %v", err)
	}

	if err := db.Mailboxes.UpdateAlias(ctx, mb2.ID, "Banking", "Alerts", true, "Best,\nBank Alias"); err != nil {
		t.Fatalf("UpdateAlias: %v", err)
	}
	got2, err := db.Mailboxes.FindByID(ctx, mb2.ID)
	if err != nil || got2 == nil {
		t.Fatalf("FindByID: err=%v got=%v", err, got2)
	}
	if got2.Label != "Banking" || got2.Notes != "Alerts" || !got2.IsPaused || got2.Signature != "Best,\nBank Alias" {
		t.Errorf("unexpected alias metadata: %+v", got2)
	}

	_ = db.Emails.Save(ctx, &domain.Email{
		ID: "e-1", MailboxID: mb1.ID, From: "a@b.com", To: mb1.Address,
		Subject: "Order 1", ReceivedAt: time.Now().Add(-time.Minute),
	})
	_ = db.Emails.Save(ctx, &domain.Email{
		ID: "e-2", MailboxID: mb2.ID, From: "c@d.com", To: mb2.Address,
		Subject: "Statement", ReceivedAt: time.Now(),
	})

	emails, err := db.Emails.ListByUser(ctx, u.ID, 10, 0)
	if err != nil {
		t.Fatalf("ListByUser: %v", err)
	}
	if len(emails) != 2 || emails[0].ID != "e-2" || emails[0].MailboxLabel != "Banking" {
		t.Fatalf("unexpected ListByUser result: %+v", emails)
	}
	cnt, err := db.Emails.CountByUser(ctx, u.ID)
	if err != nil || cnt != 2 {
		t.Errorf("CountByUser = (%d, %v), want (2, nil)", cnt, err)
	}
}

func TestEmailFlagsSearchAndBulk(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	u := &domain.User{
		ID: "u-flags", Username: "flaguser", PasswordHash: "hash",
		Role: domain.RoleUser, IsActive: true, TokenVersion: 1,
	}
	_ = db.Users.Create(ctx, u)

	mb := domain.NewMailboxWithOptions("work", "example.com", u.ID, time.Hour, false)
	mb.Label = "Work"
	_ = db.Mailboxes.Create(ctx, mb)

	_ = db.Emails.Save(ctx, &domain.Email{
		ID: "ef-1", MailboxID: mb.ID, From: "boss@corp.com", To: mb.Address,
		Subject: "Quarterly Report", BodyText: "Please review Q4 numbers", ReceivedAt: time.Now().Add(-time.Minute),
	})
	_ = db.Emails.Save(ctx, &domain.Email{
		ID: "ef-2", MailboxID: mb.ID, From: "news@digest.com", To: mb.Address,
		Subject: "Weekly Digest", BodyText: "Top stories", ReceivedAt: time.Now(),
	})
	_, _ = db.Emails.SaveAttachment(ctx, "ef-1", &domain.AttachmentInput{
		Filename: "q4-summary.pdf", ContentType: "application/pdf", Data: []byte("pdf"),
	})

	tr := true
	updated, err := db.Emails.UpdateFlags(ctx, mb.ID, []string{"ef-1"}, domain.EmailFlagsPatch{IsStarred: &tr, IsArchived: &tr})
	if err != nil || updated != 1 {
		t.Fatalf("UpdateFlags = (%d, %v), want (1, nil)", updated, err)
	}

	got, _ := db.Emails.FindByID(ctx, "ef-1")
	if got == nil || !got.IsStarred || !got.IsArchived {
		t.Fatalf("expected IsStarred & IsArchived true, got %+v", got)
	}

	// Global search matching attachment filename across archived emails
	res, total, err := db.Emails.SearchByUser(ctx, u.ID, domain.EmailSearchFilter{Query: "q4-summary"})
	if err != nil || total != 1 || len(res) != 1 || res[0].ID != "ef-1" {
		t.Fatalf("SearchByUser attachment query = (%v, %d, %v)", res, total, err)
	}

	// Filter unarchived only
	unarch, totalUnarch, err := db.Emails.SearchByUser(ctx, u.ID, domain.EmailSearchFilter{Archived: "false"})
	if err != nil || totalUnarch != 1 || len(unarch) != 1 || unarch[0].ID != "ef-2" {
		t.Fatalf("SearchByUser unarchived = (%v, %d, %v)", unarch, totalUnarch, err)
	}

	deleted, err := db.Emails.DeleteMany(ctx, mb.ID, []string{"ef-1", "ef-2"})
	if err != nil || deleted != 2 {
		t.Fatalf("DeleteMany = (%d, %v), want (2, nil)", deleted, err)
	}
}

func TestRelayForwardingAndNotificationStores(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	u := &domain.User{
		ID: "u-out", Username: "outuser", PasswordHash: "hash",
		Role: domain.RoleUser, IsActive: true, TokenVersion: 1,
	}
	_ = db.Users.Create(ctx, u)

	relay := &domain.SMTPRelay{
		ID: "rel-1", OwnerKey: "user:" + u.ID, UserID: u.ID,
		Host: "smtp.example.com", Port: 587, Username: "u", Password: "secret-password",
		Encryption: "starttls", Enabled: true,
	}
	if err := db.Relays.Upsert(ctx, relay); err != nil {
		t.Fatalf("Relays.Upsert: %v", err)
	}
	gotRelay, err := db.Relays.GetForUser(ctx, u.ID)
	if err != nil || gotRelay == nil || gotRelay.Password != "secret-password" || !gotRelay.HasPassword {
		t.Fatalf("GetForUser = (%+v, %v)", gotRelay, err)
	}

	rule := &domain.ForwardingRule{
		ID: "fr-1", UserID: u.ID, Name: "Receipts", MatchSubject: "receipt",
		TargetAddress: "real@example.com", Enabled: true,
	}
	if err := db.Forwarding.Create(ctx, rule); err != nil {
		t.Fatalf("Forwarding.Create: %v", err)
	}
	rules, err := db.Forwarding.ListActiveForMailbox(ctx, u.ID, "any-mb")
	if err != nil || len(rules) != 1 || rules[0].TargetAddress != "real@example.com" {
		t.Fatalf("ListActiveForMailbox = (%+v, %v)", rules, err)
	}

	ch := &domain.NotificationChannel{
		ID: "nc-1", UserID: u.ID, Type: "ntfy", Name: "Phone",
		Config: `{"serverUrl":"https://ntfy.sh","topic":"veyldock-test"}`,
		OTPOnly: true, Enabled: true,
	}
	if err := db.Notifications.Create(ctx, ch); err != nil {
		t.Fatalf("Notifications.Create: %v", err)
	}
	chans, err := db.Notifications.ListActiveForMailbox(ctx, u.ID, "any-mb")
	if err != nil || len(chans) != 1 || chans[0].Config == "" {
		t.Fatalf("ListActiveForMailbox channels = (%+v, %v)", chans, err)
	}
}

func TestPrivacyStoreAndAutoDelete(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	u := &domain.User{
		ID: "u-priv", Username: "privuser", PasswordHash: "hash",
		Role: domain.RoleUser, IsActive: true, TokenVersion: 1,
	}
	_ = db.Users.Create(ctx, u)

	if err := db.Privacy.CreateBlocked(ctx, &domain.BlockedSender{
		ID: "b1", UserID: u.ID, Pattern: "@spam.test",
	}); err != nil {
		t.Fatalf("CreateBlocked: %v", err)
	}
	blocked, err := db.Privacy.ListBlockedByUser(ctx, u.ID)
	if err != nil || len(blocked) != 1 || blocked[0].Pattern != "@spam.test" {
		t.Fatalf("ListBlockedByUser = (%+v, %v)", blocked, err)
	}

	if err := db.Privacy.CreateRule(ctx, &domain.EmailRule{
		ID: "er1", UserID: u.ID, Name: "Expire OTP", MatchOTP: true, Action: "delete_after", DeleteAfterMins: 60, Enabled: true,
	}); err != nil {
		t.Fatalf("CreateRule: %v", err)
	}
	rules, err := db.Privacy.ListActiveRulesForMailbox(ctx, u.ID, "mb-any")
	if err != nil || len(rules) != 1 || rules[0].DeleteAfterMins != 60 {
		t.Fatalf("ListActiveRulesForMailbox = (%+v, %v)", rules, err)
	}

	mb := newTestMailbox("auto")
	_ = db.Mailboxes.Create(ctx, mb)
	past := time.Now().UTC().Add(-time.Minute)
	future := time.Now().UTC().Add(time.Hour)
	_ = db.Emails.Save(ctx, &domain.Email{ID: "exp-1", MailboxID: mb.ID, From: "a@b", To: mb.Address, AutoDeleteAt: &past, ReceivedAt: time.Now()})
	_ = db.Emails.Save(ctx, &domain.Email{ID: "keep-1", MailboxID: mb.ID, From: "a@b", To: mb.Address, AutoDeleteAt: &future, ReceivedAt: time.Now()})

	deleted, err := db.Emails.DeleteAutoExpired(ctx)
	if err != nil || deleted != 1 {
		t.Fatalf("DeleteAutoExpired = (%d, %v), want (1, nil)", deleted, err)
	}
	if e, _ := db.Emails.FindByID(ctx, "keep-1"); e == nil {
		t.Fatal("expected non-expired email to remain")
	}
}

func TestFTS5SearchTrashTagsAndThreading(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	u := &domain.User{
		ID: "u-fts", Username: "ftsuser", PasswordHash: "hash",
		Role: domain.RoleUser, IsActive: true, TokenVersion: 1,
	}
	_ = db.Users.Create(ctx, u)
	mb := domain.NewMailboxWithOptions("shop", "example.com", u.ID, time.Hour, false)
	_ = db.Mailboxes.Create(ctx, mb)

	_ = db.Emails.Save(ctx, &domain.Email{
		ID: "t1", MailboxID: mb.ID, From: "billing@acme.io", To: mb.Address,
		Subject: "Monthly invoice #101", BodyText: "Amount due $50",
		Headers: map[string]string{"Message-ID": "<root@acme.io>"},
		Tags:    []string{"Receipts"}, ReceivedAt: time.Now().Add(-time.Minute),
	})
	_ = db.Emails.Save(ctx, &domain.Email{
		ID: "t2", MailboxID: mb.ID, From: "support@acme.io", To: mb.Address,
		Subject: "Re: Monthly invoice #101", BodyText: "Paid thank you",
		Headers: map[string]string{"Message-ID": "<reply@acme.io>", "In-Reply-To": "<root@acme.io>"},
		ReceivedAt: time.Now(),
	})

	e2, _ := db.Emails.FindByID(ctx, "t2")
	if e2 == nil || e2.ThreadID != "root@acme.io" {
		t.Fatalf("expected t2 to inherit thread root@acme.io, got %+v", e2)
	}

	// FTS5 prefix search + tag filter
	hits, total, err := db.Emails.SearchByUser(ctx, u.ID, domain.EmailSearchFilter{Query: "invoice", Tag: "Receipts"})
	if err != nil || total != 1 || len(hits) != 1 || hits[0].ID != "t1" {
		t.Fatalf("FTS5 search+tag = (%+v, %d, %v)", hits, total, err)
	}

	// Trash & EmptyTrash
	tr := true
	_, _ = db.Emails.UpdateFlags(ctx, mb.ID, []string{"t2"}, domain.EmailFlagsPatch{IsTrashed: &tr})
	activeOnly, activeTotal, _ := db.Emails.SearchByUser(ctx, u.ID, domain.EmailSearchFilter{Query: "invoice"})
	if activeTotal != 1 || len(activeOnly) != 1 || activeOnly[0].ID != "t1" {
		t.Fatalf("expected trashed email excluded by default, got %+v", activeOnly)
	}
	if _, err := db.Emails.EmptyTrashByUser(ctx, u.ID); err != nil {
		t.Fatalf("EmptyTrashByUser: %v", err)
	}
	if gone, _ := db.Emails.FindByID(ctx, "t2"); gone != nil {
		t.Fatal("expected emptied trash email to be permanently removed")
	}
}

func TestMultiDB_DetectDialect(t *testing.T) {
	cases := []struct {
		driver  string
		dsn     string
		want    Dialect
		wantErr bool
	}{
		{"", "./data/veyldock.db", DialectSQLite, false},
		{"", ":memory:", DialectSQLite, false},
		{"sqlite", "./mail.db", DialectSQLite, false},
		{"", "postgres://user:pass@localhost:5432/veyldock?sslmode=disable", DialectPostgres, false},
		{"", "postgresql://user:pass@db:5432/veyldock", DialectPostgres, false},
		{"pgx", "host=localhost dbname=veyldock", DialectPostgres, false},
		{"", "mysql://user:pass@mysql:3306/veyldock", DialectMySQL, false},
		{"", "user:pass@tcp(127.0.0.1:3306)/veyldock", DialectMySQL, false},
		{"mariadb", "user:pass@tcp(mariadb:3306)/veyldock", DialectMySQL, false},
		{"oracle", "foo", "", true},
	}

	for _, tc := range cases {
		got, err := DetectDialect(tc.driver, tc.dsn)
		if (err != nil) != tc.wantErr {
			t.Errorf("DetectDialect(%q, %q) err = %v, wantErr = %v", tc.driver, tc.dsn, err, tc.wantErr)
			continue
		}
		if got != tc.want {
			t.Errorf("DetectDialect(%q, %q) = %q, want %q", tc.driver, tc.dsn, got, tc.want)
		}
	}
}

func TestMultiDB_RebindAndRedact(t *testing.T) {
	pgSQL := rebindQuery(DialectPostgres, `SELECT * FROM emails WHERE mailbox_id = ? AND subject != '?' AND is_read = ?`)
	wantPG := `SELECT * FROM emails WHERE mailbox_id = $1 AND subject != '?' AND is_read = $2`
	if pgSQL != wantPG {
		t.Errorf("rebindQuery Postgres = %q, want %q", pgSQL, wantPG)
	}

	raw := `SELECT * FROM emails WHERE id = ?`
	if got := rebindQuery(DialectMySQL, raw); got != raw {
		t.Errorf("rebindQuery MySQL changed query: %q", got)
	}

	if got := RedactDSN("postgres://mailuser:supersecret@pg.internal:5432/veyldock"); got != "postgres://mailuser:****@pg.internal:5432/veyldock" {
		t.Errorf("RedactDSN postgres = %q", got)
	}
	if got := RedactDSN("mysql://root:mysecret@db:3306/veyldock"); got != "mysql://root:****@db:3306/veyldock" {
		t.Errorf("RedactDSN mysql = %q", got)
	}
	if got := RedactDSN("./data/veyldock.db"); got != "./data/veyldock.db" {
		t.Errorf("RedactDSN sqlite = %q", got)
	}

	norm, err := NormalizeMySQLDSN("mysql://veyldock:s3cr3t@mysql:3306/veyldock")
	if err != nil {
		t.Fatalf("NormalizeMySQLDSN: %v", err)
	}
	if !containsAll(norm, []string{"veyldock:s3cr3t@tcp(mysql:3306)/veyldock", "parseTime=true"}) {
		t.Errorf("unexpected normalized MySQL DSN: %q", norm)
	}

	noUserNorm, err := NormalizeMySQLDSN("mysql://localhost/veyldock")
	if err != nil {
		t.Fatalf("NormalizeMySQLDSN without user: %v", err)
	}
	if !containsAll(noUserNorm, []string{"@tcp(localhost:3306)/veyldock", "parseTime=true"}) {
		t.Errorf("unexpected normalized userless MySQL DSN: %q", noUserNorm)
	}
}

func TestDraftStoreAndSentContacts(t *testing.T) {
	db := openTestDB(t)
	ctx := context.Background()

	u := &domain.User{
		ID: "u-draft", Username: "drafter", PasswordHash: "h", Role: domain.RoleUser,
		IsActive: true, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := db.Users.Create(ctx, u); err != nil {
		t.Fatalf("Users.Create: %v", err)
	}
	mb := domain.NewMailboxWithOptions("work", "example.com", u.ID, time.Hour, true)
	mb.Signature = "Cheers,\nAvi"
	if err := db.Mailboxes.Create(ctx, mb); err != nil {
		t.Fatalf("Mailboxes.Create: %v", err)
	}

	// Save & update draft
	d := &domain.Draft{
		ID:          "d-1",
		UserID:      u.ID,
		MailboxID:   mb.ID,
		FromAddress: mb.Address,
		Mode:        "compose",
		To:          []string{"alice@example.com"},
		CC:          []string{"cc@example.com"},
		BCC:         []string{"bcc@example.com"},
		Subject:     "Project Update",
		BodyText:    "Hello Alice",
		BodyHTML:    "<p>Hello Alice</p>",
		Attachments: []domain.DraftAttachment{{
			ID: "a1", Filename: "notes.txt", ContentType: "text/plain", Size: 5, DataBase64: "aGVsbG8=",
		}},
	}
	if err := db.Drafts.Save(ctx, d); err != nil {
		t.Fatalf("Drafts.Save: %v", err)
	}
	d.Subject = "Project Update v2"
	if err := db.Drafts.Save(ctx, d); err != nil {
		t.Fatalf("Drafts.Save update: %v", err)
	}
	drafts, err := db.Drafts.ListByUser(ctx, u.ID, 20, 0)
	if err != nil || len(drafts) != 1 || drafts[0].Subject != "Project Update v2" || len(drafts[0].CC) != 1 || len(drafts[0].Attachments) != 1 {
		t.Fatalf("unexpected Drafts.ListByUser: %+v, err=%v", drafts, err)
	}

	// Save sent email & verify Sent filter + Contacts autocomplete
	_ = db.Emails.Save(ctx, &domain.Email{
		ID: "e-in", MailboxID: mb.ID, From: "Bob <bob@partner.org>", To: mb.Address,
		Subject: "Question", ReceivedAt: time.Now().Add(-time.Minute),
	})
	_ = db.Emails.Save(ctx, &domain.Email{
		ID: "e-out", MailboxID: mb.ID, From: mb.Address, To: "Alice <alice@example.com>",
		Subject: "Re: Question", IsRead: true, IsSent: true,
		Headers: map[string]string{"Cc": "carol@partner.org"},
		ReceivedAt: time.Now(),
	})

	sentOnly, _, err := db.Emails.SearchByUser(ctx, u.ID, domain.EmailSearchFilter{Sent: "true"})
	if err != nil || len(sentOnly) != 1 || sentOnly[0].ID != "e-out" || !sentOnly[0].IsSent {
		t.Fatalf("expected 1 sent email, got %+v (err=%v)", sentOnly, err)
	}
	inboxOnly, _, _ := db.Emails.SearchByUser(ctx, u.ID, domain.EmailSearchFilter{Sent: "false"})
	if len(inboxOnly) != 1 || inboxOnly[0].ID != "e-in" {
		t.Fatalf("expected 1 inbox email, got %+v", inboxOnly)
	}

	contacts, err := db.Emails.ListContactsByUser(ctx, u.ID, "partner", 10)
	if err != nil || len(contacts) != 2 {
		t.Fatalf("expected 2 partner contacts, got %+v (err=%v)", contacts, err)
	}

	if err := db.Drafts.Delete(ctx, u.ID, d.ID); err != nil {
		t.Fatalf("Drafts.Delete: %v", err)
	}
	cnt, _ := db.Drafts.CountByUser(ctx, u.ID)
	if cnt != 0 {
		t.Errorf("expected 0 drafts after delete, got %d", cnt)
	}
}

func containsAll(s string, parts []string) bool {
	for _, p := range parts {
		if len(p) > 0 && !containsStr(s, p) {
			return false
		}
	}
	return true
}

func containsStr(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
