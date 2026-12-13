package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

// DraftStore implements domain.DraftRepository across SQLite, PostgreSQL, and MySQL.
type DraftStore struct {
	db      *sql.DB
	dialect Dialect
}

const draftColumns = `id, user_id, COALESCE(mailbox_id, ''), from_address, mode, to_addrs, cc_addrs, bcc_addrs, subject, body_text, body_html, reply_to_email_id, forward_email_id, include_attachments, attachments_json, created_at, updated_at`

func (s *DraftStore) Save(ctx context.Context, d *domain.Draft) error {
	now := time.Now().UTC()
	if d.CreatedAt.IsZero() {
		d.CreatedAt = now
	}
	d.UpdatedAt = now
	if d.Mode == "" {
		d.Mode = "compose"
	}

	toJSON, _ := json.Marshal(nonNilStrings(d.To))
	ccJSON, _ := json.Marshal(nonNilStrings(d.CC))
	bccJSON, _ := json.Marshal(nonNilStrings(d.BCC))
	atts := d.Attachments
	if atts == nil {
		atts = []domain.DraftAttachment{}
	}
	attsJSON, _ := json.Marshal(atts)

	var mailboxID any
	if d.MailboxID != "" {
		mailboxID = d.MailboxID
	}

	var q string
	if s.dialect == DialectMySQL {
		q = `INSERT INTO drafts
             (id, user_id, mailbox_id, from_address, mode, to_addrs, cc_addrs, bcc_addrs, subject, body_text, body_html, reply_to_email_id, forward_email_id, include_attachments, attachments_json, created_at, updated_at)
             VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
             ON DUPLICATE KEY UPDATE
                 mailbox_id = VALUES(mailbox_id),
                 from_address = VALUES(from_address),
                 mode = VALUES(mode),
                 to_addrs = VALUES(to_addrs),
                 cc_addrs = VALUES(cc_addrs),
                 bcc_addrs = VALUES(bcc_addrs),
                 subject = VALUES(subject),
                 body_text = VALUES(body_text),
                 body_html = VALUES(body_html),
                 reply_to_email_id = VALUES(reply_to_email_id),
                 forward_email_id = VALUES(forward_email_id),
                 include_attachments = VALUES(include_attachments),
                 attachments_json = VALUES(attachments_json),
                 updated_at = VALUES(updated_at)`
	} else {
		q = `INSERT INTO drafts
             (id, user_id, mailbox_id, from_address, mode, to_addrs, cc_addrs, bcc_addrs, subject, body_text, body_html, reply_to_email_id, forward_email_id, include_attachments, attachments_json, created_at, updated_at)
             VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
             ON CONFLICT(id) DO UPDATE SET
                 mailbox_id = excluded.mailbox_id,
                 from_address = excluded.from_address,
                 mode = excluded.mode,
                 to_addrs = excluded.to_addrs,
                 cc_addrs = excluded.cc_addrs,
                 bcc_addrs = excluded.bcc_addrs,
                 subject = excluded.subject,
                 body_text = excluded.body_text,
                 body_html = excluded.body_html,
                 reply_to_email_id = excluded.reply_to_email_id,
                 forward_email_id = excluded.forward_email_id,
                 include_attachments = excluded.include_attachments,
                 attachments_json = excluded.attachments_json,
                 updated_at = excluded.updated_at`
	}

	_, err := execSQL(ctx, s.dialect, s.db, q,
		d.ID, d.UserID, mailboxID, d.FromAddress, d.Mode,
		string(toJSON), string(ccJSON), string(bccJSON),
		d.Subject, d.BodyText, d.BodyHTML,
		d.ReplyToEmailID, d.ForwardEmailID, boolToInt(d.IncludeAttachments),
		string(attsJSON),
		d.CreatedAt.UTC().Format(time.RFC3339Nano),
		d.UpdatedAt.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return fmt.Errorf("draft save: %w", err)
	}
	return nil
}

func (s *DraftStore) FindByID(ctx context.Context, id string) (*domain.Draft, error) {
	q := `SELECT ` + draftColumns + ` FROM drafts WHERE id = ?`
	row := queryRowSQL(ctx, s.dialect, s.db, q, id)
	d, err := scanDraftInto(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("draft find: %w", err)
	}
	return d, nil
}

func (s *DraftStore) ListByUser(ctx context.Context, userID string, limit, offset int) ([]*domain.Draft, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	q := `SELECT ` + draftColumns + ` FROM drafts WHERE user_id = ? ORDER BY updated_at DESC LIMIT ? OFFSET ?`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("draft list: %w", err)
	}
	defer rows.Close()

	var out []*domain.Draft
	for rows.Next() {
		d, err := scanDraftInto(rows)
		if err != nil {
			return nil, fmt.Errorf("draft scan: %w", err)
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *DraftStore) CountByUser(ctx context.Context, userID string) (int64, error) {
	var n int64
	err := queryRowSQL(ctx, s.dialect, s.db, `SELECT COUNT(*) FROM drafts WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

func (s *DraftStore) Delete(ctx context.Context, userID, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM drafts WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

func scanDraftInto(sc mailboxScanner) (*domain.Draft, error) {
	var (
		d                                   domain.Draft
		toJSON, ccJSON, bccJSON, attsJSON   string
		includeAtt                          int
		createdStr, updatedStr              string
	)
	err := sc.Scan(
		&d.ID, &d.UserID, &d.MailboxID, &d.FromAddress, &d.Mode,
		&toJSON, &ccJSON, &bccJSON,
		&d.Subject, &d.BodyText, &d.BodyHTML,
		&d.ReplyToEmailID, &d.ForwardEmailID, &includeAtt, &attsJSON,
		&createdStr, &updatedStr,
	)
	if err != nil {
		return nil, err
	}
	d.IncludeAttachments = includeAtt == 1
	_ = json.Unmarshal([]byte(toJSON), &d.To)
	_ = json.Unmarshal([]byte(ccJSON), &d.CC)
	_ = json.Unmarshal([]byte(bccJSON), &d.BCC)
	_ = json.Unmarshal([]byte(attsJSON), &d.Attachments)
	d.CreatedAt, _ = parseTimestamp(createdStr)
	d.UpdatedAt, _ = parseTimestamp(updatedStr)
	return &d, nil
}

func nonNilStrings(list []string) []string {
	if list == nil {
		return []string{}
	}
	return list
}
