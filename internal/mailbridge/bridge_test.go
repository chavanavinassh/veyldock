package mailbridge

import (
	"bufio"
	"context"
	"encoding/base64"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/dml-labs/veyldock/internal/storage"
)

func setupBridgeFixture(t *testing.T) (*storage.DB, *Backend, *domain.User, *domain.Mailbox, string) {
	t.Helper()
	db, err := storage.Open(":memory:")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx := context.Background()
	user := &domain.User{
		ID:           "user-bridge-1",
		Username:     "avi",
		DisplayName:  "Avi",
		PasswordHash: "x",
		Role:         domain.RoleUser,
		IsActive:     true,
	}
	if err := db.Users.Create(ctx, user); err != nil {
		t.Fatalf("create user: %v", err)
	}

	mb := domain.NewMailboxWithOptions("shop", "localhost", user.ID, 24*time.Hour, true)
	if err := db.Mailboxes.Create(ctx, mb); err != nil {
		t.Fatalf("create mailbox: %v", err)
	}

	_, rawToken, err := db.AppPasswords.Create(ctx, user.ID, "Thunderbird")
	if err != nil {
		t.Fatalf("create app password: %v", err)
	}

	email := &domain.Email{
		ID:         "em-bridge-1",
		MailboxID:  mb.ID,
		From:       "Alice <alice@example.com>",
		To:         mb.Address,
		Subject:    "Quarterly Report",
		BodyText:   "Please find the report attached.",
		BodyHTML:   "<p>Please find the <b>report</b> attached.</p>",
		Headers:    map[string]string{"Message-ID": "<rep-1@example.com>"},
		Size:       128,
		ReceivedAt: time.Now().UTC(),
	}
	if err := db.Emails.Save(ctx, email); err != nil {
		t.Fatalf("save email: %v", err)
	}
	_, err = db.Emails.SaveAttachment(ctx, email.ID, &domain.AttachmentInput{
		Filename:    "report.txt",
		ContentType: "text/plain",
		Data:        []byte("hello report"),
	})
	if err != nil {
		t.Fatalf("save attachment: %v", err)
	}

	backend := &Backend{
		Users:        db.Users,
		Mailboxes:    db.Mailboxes,
		Emails:       db.Emails,
		AppPasswords: db.AppPasswords,
		Domain:       "localhost",
	}
	return db, backend, user, mb, rawToken
}

func TestIMAPServer_LoginSelectFetchAndMove(t *testing.T) {
	db, backend, _, mb, appToken := setupBridgeFixture(t)
	ctx := context.Background()

	clientConn, serverConn := net.Pipe()
	srv := NewIMAPServer(":0", backend)
	go srv.serveConn(serverConn)
	defer func() { _ = clientConn.Close(); _ = serverConn.Close() }()

	r := bufio.NewReader(clientConn)
	readUntilTag := func(tag string) string {
		var sb strings.Builder
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				t.Fatalf("imap read: %v", err)
			}
			sb.WriteString(line)
			if strings.HasPrefix(line, tag+" ") {
				return sb.String()
			}
		}
	}

	greeting, err := r.ReadString('\n')
	if err != nil || !strings.HasPrefix(greeting, "* OK") {
		t.Fatalf("unexpected greeting: %q (%v)", greeting, err)
	}

	_, _ = clientConn.Write([]byte("A1 LOGIN " + mb.Address + " " + appToken + "\r\n"))
	if resp := readUntilTag("A1"); !strings.Contains(resp, "A1 OK") {
		t.Fatalf("login failed: %s", resp)
	}

	_, _ = clientConn.Write([]byte("A2 LIST \"\" \"*\"\r\n"))
	listResp := readUntilTag("A2")
	if !strings.Contains(listResp, "\"INBOX\"") || !strings.Contains(listResp, "\"Archive\"") {
		t.Fatalf("unexpected LIST: %s", listResp)
	}

	_, _ = clientConn.Write([]byte("A3 SELECT INBOX\r\n"))
	selResp := readUntilTag("A3")
	if !strings.Contains(selResp, "* 1 EXISTS") {
		t.Fatalf("unexpected SELECT: %s", selResp)
	}

	_, _ = clientConn.Write([]byte("A4 FETCH 1 (UID ENVELOPE BODYSTRUCTURE BODY.PEEK[HEADER.FIELDS (Subject From)] BODY.PEEK[2])\r\n"))
	fetchResp := readUntilTag("A4")
	expectedAttB64 := base64.StdEncoding.EncodeToString([]byte("hello report"))
	if !strings.Contains(fetchResp, "Quarterly Report") || !strings.Contains(fetchResp, "report.txt") || !strings.Contains(fetchResp, expectedAttB64) {
		t.Fatalf("unexpected FETCH: %s", fetchResp)
	}

	_, _ = clientConn.Write([]byte("A4b UID SEARCH (UNSEEN)\r\n"))
	searchResp := readUntilTag("A4b")
	if !strings.Contains(searchResp, "* SEARCH 1") {
		t.Fatalf("unexpected UID SEARCH: %s", searchResp)
	}

	_, _ = clientConn.Write([]byte("A4c UID FETCH 999:* (UID FLAGS)\r\n"))
	emptySyncResp := readUntilTag("A4c")
	if strings.Contains(emptySyncResp, "* 1 FETCH") {
		t.Fatalf("expected empty UID sync above max UID, got: %s", emptySyncResp)
	}

	_, _ = clientConn.Write([]byte("A5 MOVE 1 Archive\r\n"))
	if mvResp := readUntilTag("A5"); !strings.Contains(mvResp, "A5 OK MOVE") {
		t.Fatalf("move failed: %s", mvResp)
	}

	updated, err := db.Emails.FindByID(ctx, "em-bridge-1")
	if err != nil || updated == nil || !updated.IsArchived {
		t.Fatalf("expected email archived after IMAP MOVE, got %+v (%v)", updated, err)
	}

	_, _ = clientConn.Write([]byte("A6 LOGOUT\r\n"))
	_ = readUntilTag("A6")
}

func TestPOP3Server_AuthStatRetrAndDelete(t *testing.T) {
	db, backend, _, _, appToken := setupBridgeFixture(t)
	ctx := context.Background()

	clientConn, serverConn := net.Pipe()
	srv := NewPOP3Server(":0", backend)
	go srv.serveConn(serverConn)
	defer func() { _ = clientConn.Close(); _ = serverConn.Close() }()

	r := bufio.NewReader(clientConn)
	readLine := func() string {
		line, err := r.ReadString('\n')
		if err != nil {
			t.Fatalf("pop3 read: %v", err)
		}
		return line
	}

	if g := readLine(); !strings.HasPrefix(g, "+OK") {
		t.Fatalf("unexpected greeting: %q", g)
	}

	_, _ = clientConn.Write([]byte("USER avi\r\n"))
	if line := readLine(); !strings.HasPrefix(line, "+OK") {
		t.Fatalf("USER failed: %q", line)
	}

	_, _ = clientConn.Write([]byte("PASS " + appToken + "\r\n"))
	if line := readLine(); !strings.HasPrefix(line, "+OK") {
		t.Fatalf("PASS failed: %q", line)
	}

	_, _ = clientConn.Write([]byte("STAT\r\n"))
	if line := readLine(); !strings.HasPrefix(line, "+OK 1 ") {
		t.Fatalf("STAT failed: %q", line)
	}

	_, _ = clientConn.Write([]byte("RETR 1\r\n"))
	var retr strings.Builder
	for {
		line := readLine()
		if line == ".\r\n" {
			break
		}
		retr.WriteString(line)
	}
	if !strings.Contains(retr.String(), "Subject: Quarterly Report") || !strings.Contains(retr.String(), "report.txt") {
		t.Fatalf("unexpected RETR payload: %s", retr.String())
	}

	_, _ = clientConn.Write([]byte("DELE 1\r\n"))
	if line := readLine(); !strings.HasPrefix(line, "+OK") {
		t.Fatalf("DELE failed: %q", line)
	}

	_, _ = clientConn.Write([]byte("QUIT\r\n"))
	_ = readLine()

	updated, err := db.Emails.FindByID(ctx, "em-bridge-1")
	if err != nil || updated == nil || !updated.IsTrashed {
		t.Fatalf("expected POP3 DELE + QUIT to move email to Trash, got %+v (%v)", updated, err)
	}
}
