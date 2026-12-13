// Package mailbridge implements optional IMAP4rev1 and POP3 servers backed
// directly by VeylDock's SQLite mailboxes, emails, and per-user app passwords.
package mailbridge

import (
	"context"
	"crypto/tls"
	"errors"
	"sort"
	"strings"

	"github.com/dml-labs/veyldock/internal/domain"
)

// Backend connects the IMAP and POP3 protocol handlers to VeylDock repositories.
type Backend struct {
	Users        domain.UserRepository
	Mailboxes    domain.MailboxRepository
	Emails       domain.EmailRepository
	AppPasswords domain.AppPasswordRepository
	TLSConfig    *tls.Config
	Domain       string
}

var (
	// ErrInvalidCredentials is returned when login or app-password verification fails.
	ErrInvalidCredentials = errors.New("invalid username or app password")
)

// Authenticate validates login (username, user email, or owned alias address)
// against an active user's revocable application password.
func (b *Backend) Authenticate(ctx context.Context, login, appPassword string) (*domain.User, error) {
	login = strings.TrimSpace(strings.ToLower(login))
	appPassword = strings.TrimSpace(appPassword)
	if login == "" || appPassword == "" || b.Users == nil || b.AppPasswords == nil {
		return nil, ErrInvalidCredentials
	}

	user, _ := b.Users.FindByUsername(ctx, login)
	if user == nil && strings.Contains(login, "@") {
		if b.Mailboxes != nil {
			if mb, err := b.Mailboxes.FindByAddress(ctx, login); err == nil && mb != nil && mb.UserID != "" {
				user, _ = b.Users.FindByID(ctx, mb.UserID)
			}
		}
		if user == nil {
			if prefix, _, ok := strings.Cut(login, "@"); ok && prefix != "" {
				user, _ = b.Users.FindByUsername(ctx, prefix)
			}
		}
	}
	if user == nil || !user.IsActive {
		return nil, ErrInvalidCredentials
	}

	matched, err := b.AppPasswords.Verify(ctx, user.ID, appPassword)
	if err != nil || matched == nil {
		return nil, ErrInvalidCredentials
	}
	return user, nil
}

// CanonicalFolder maps client mailbox names to supported virtual folders.
func CanonicalFolder(raw string) (string, bool) {
	clean := strings.TrimSpace(raw)
	clean = strings.Trim(clean, "/")
	switch strings.ToLower(clean) {
	case "", "inbox":
		return "INBOX", true
	case "sent", "sent items", "sent messages":
		return "Sent", true
	case "archive", "archived":
		return "Archive", true
	case "starred", "flagged":
		return "Starred", true
	case "trash", "deleted", "deleted items", "bin":
		return "Trash", true
	default:
		return "", false
	}
}

// LoadFolderEmails returns all non-expired messages belonging to a virtual folder
// for userID, sorted oldest-first (by immutable IMAP UID) so sequence numbers remain stable.
func (b *Backend) LoadFolderEmails(ctx context.Context, userID, folder string) ([]*domain.Email, error) {
	canon, ok := CanonicalFolder(folder)
	if !ok {
		return nil, errors.New("mailbox not found")
	}

	filter := domain.EmailSearchFilter{Limit: 5000, Offset: 0}
	switch canon {
	case "INBOX":
		filter.Archived = "false"
		filter.Trashed = "false"
		filter.Sent = "false"
	case "Sent":
		filter.Archived = "all"
		filter.Trashed = "false"
		filter.Sent = "true"
	case "Archive":
		filter.Archived = "true"
		filter.Trashed = "false"
	case "Starred":
		starred := true
		filter.Archived = "all"
		filter.Trashed = "false"
		filter.Starred = &starred
	case "Trash":
		filter.Archived = "all"
		filter.Trashed = "true"
	}

	emails, _, err := b.Emails.SearchByUser(ctx, userID, filter)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(emails, func(i, j int) bool {
		if emails[i].IMAPUID != emails[j].IMAPUID {
			return emails[i].IMAPUID < emails[j].IMAPUID
		}
		if !emails[i].ReceivedAt.Equal(emails[j].ReceivedAt) {
			return emails[i].ReceivedAt.Before(emails[j].ReceivedAt)
		}
		return emails[i].ID < emails[j].ID
	})
	return emails, nil
}

// UpdateFlags updates persisted email flags (Read / Starred / Archived / Trashed).
func (b *Backend) UpdateFlags(ctx context.Context, email *domain.Email, patch domain.EmailFlagsPatch) error {
	_, err := b.Emails.UpdateFlags(ctx, email.MailboxID, []string{email.ID}, patch)
	return err
}

// MoveToFolder transfers an email between INBOX, Archive, and Trash.
func (b *Backend) MoveToFolder(ctx context.Context, email *domain.Email, destFolder string) error {
	canon, ok := CanonicalFolder(destFolder)
	if !ok {
		return errors.New("unknown destination folder")
	}
	tr, fl := true, false
	switch canon {
	case "INBOX":
		return b.UpdateFlags(ctx, email, domain.EmailFlagsPatch{IsArchived: &fl, IsTrashed: &fl})
	case "Archive":
		return b.UpdateFlags(ctx, email, domain.EmailFlagsPatch{IsArchived: &tr, IsTrashed: &fl})
	case "Starred":
		return b.UpdateFlags(ctx, email, domain.EmailFlagsPatch{IsStarred: &tr, IsTrashed: &fl})
	case "Trash":
		return b.UpdateFlags(ctx, email, domain.EmailFlagsPatch{IsTrashed: &tr})
	}
	return nil
}

// ExpungeEmail moves non-trashed emails to Trash, or hard-deletes items already in Trash.
func (b *Backend) ExpungeEmail(ctx context.Context, email *domain.Email, currentFolder string) error {
	if strings.EqualFold(currentFolder, "Trash") || email.IsTrashed {
		return b.Emails.Delete(ctx, email.ID)
	}
	tr := true
	return b.UpdateFlags(ctx, email, domain.EmailFlagsPatch{IsTrashed: &tr})
}

func messageUID(e *domain.Email) uint32 {
	if e.IMAPUID > 0 {
		return e.IMAPUID
	}
	// Deterministic non-zero fallback if UID is unset.
	var h uint32 = 2166136261
	for i := 0; i < len(e.ID); i++ {
		h ^= uint32(e.ID[i])
		h *= 16777619
	}
	if h == 0 {
		return 1
	}
	return h
}
