package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

// PrivacyStore manages user-defined sender blocklists and automated email rules.
type PrivacyStore struct {
	db      *sql.DB
	dialect Dialect
}

// ── Blocked Senders ───────────────────────────────────────────────────────────

func (s *PrivacyStore) CreateBlocked(ctx context.Context, b *domain.BlockedSender) error {
	var mbID any
	if b.MailboxID != "" {
		mbID = b.MailboxID
	}
	if b.CreatedAt.IsZero() {
		b.CreatedAt = time.Now().UTC()
	}
	const q = `INSERT INTO blocked_senders (id, user_id, mailbox_id, pattern, created_at)
               VALUES (?, ?, ?, ?, ?)`
	_, err := execSQL(ctx, s.dialect, s.db, q, b.ID, b.UserID, mbID, b.Pattern, b.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *PrivacyStore) FindBlockedByID(ctx context.Context, id string) (*domain.BlockedSender, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), pattern, created_at FROM blocked_senders WHERE id = ?`
	var (
		b       domain.BlockedSender
		created string
	)
	err := queryRowSQL(ctx, s.dialect, s.db, q, id).Scan(&b.ID, &b.UserID, &b.MailboxID, &b.Pattern, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b.CreatedAt, _ = parseTimestamp(created)
	return &b, nil
}

func (s *PrivacyStore) ListBlockedByUser(ctx context.Context, userID string) ([]*domain.BlockedSender, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), pattern, created_at
               FROM blocked_senders WHERE user_id = ? ORDER BY created_at DESC`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBlockedSenders(rows)
}

func (s *PrivacyStore) ListActiveBlockedForMailbox(ctx context.Context, userID, mailboxID string) ([]*domain.BlockedSender, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), pattern, created_at
               FROM blocked_senders WHERE user_id = ? AND (mailbox_id IS NULL OR mailbox_id = ?)`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID, mailboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanBlockedSenders(rows)
}

func (s *PrivacyStore) DeleteBlocked(ctx context.Context, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM blocked_senders WHERE id = ?`, id)
	return err
}

func scanBlockedSenders(rows *sql.Rows) ([]*domain.BlockedSender, error) {
	var out []*domain.BlockedSender
	for rows.Next() {
		var (
			b       domain.BlockedSender
			created string
		)
		if err := rows.Scan(&b.ID, &b.UserID, &b.MailboxID, &b.Pattern, &created); err != nil {
			return nil, err
		}
		b.CreatedAt, _ = parseTimestamp(created)
		out = append(out, &b)
	}
	return out, rows.Err()
}

// ── Automated Email Rules ─────────────────────────────────────────────────────

func (s *PrivacyStore) CreateRule(ctx context.Context, r *domain.EmailRule) error {
	var mbID any
	if r.MailboxID != "" {
		mbID = r.MailboxID
	}
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now().UTC()
	}
	const q = `INSERT INTO email_rules
               (id, user_id, mailbox_id, name, match_from, match_subject, match_otp, match_newsletter, action, tag_name, delete_after_mins, enabled, created_at)
               VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		r.ID, r.UserID, mbID, r.Name, r.MatchFrom, r.MatchSubject,
		boolToInt(r.MatchOTP), boolToInt(r.MatchNewsletter), r.Action, r.TagName, r.DeleteAfterMins,
		boolToInt(r.Enabled), r.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return fmt.Errorf("create email rule: %w", err)
	}
	return nil
}

func (s *PrivacyStore) FindRuleByID(ctx context.Context, id string) (*domain.EmailRule, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), name, match_from, match_subject,
                      match_otp, match_newsletter, action, COALESCE(tag_name, ''), delete_after_mins, enabled, created_at
               FROM email_rules WHERE id = ?`
	var (
		r                            domain.EmailRule
		matchOTP, matchNews, enabled int
		created                      string
	)
	err := queryRowSQL(ctx, s.dialect, s.db, q, id).Scan(
		&r.ID, &r.UserID, &r.MailboxID, &r.Name, &r.MatchFrom, &r.MatchSubject,
		&matchOTP, &matchNews, &r.Action, &r.TagName, &r.DeleteAfterMins, &enabled, &created,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.MatchOTP = matchOTP == 1
	r.MatchNewsletter = matchNews == 1
	r.Enabled = enabled == 1
	r.CreatedAt, _ = parseTimestamp(created)
	return &r, nil
}

func (s *PrivacyStore) ListRulesByUser(ctx context.Context, userID string) ([]*domain.EmailRule, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), name, match_from, match_subject,
                      match_otp, match_newsletter, action, COALESCE(tag_name, ''), delete_after_mins, enabled, created_at
               FROM email_rules WHERE user_id = ? ORDER BY created_at DESC`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanEmailRules(rows)
}

func (s *PrivacyStore) ListActiveRulesForMailbox(ctx context.Context, userID, mailboxID string) ([]*domain.EmailRule, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), name, match_from, match_subject,
                      match_otp, match_newsletter, action, COALESCE(tag_name, ''), delete_after_mins, enabled, created_at
               FROM email_rules
               WHERE user_id = ? AND enabled = 1 AND (mailbox_id IS NULL OR mailbox_id = ?)
               ORDER BY created_at ASC`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID, mailboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanEmailRules(rows)
}

func (s *PrivacyStore) UpdateRule(ctx context.Context, r *domain.EmailRule) error {
	var mbID any
	if r.MailboxID != "" {
		mbID = r.MailboxID
	}
	const q = `UPDATE email_rules
               SET mailbox_id = ?, name = ?, match_from = ?, match_subject = ?,
                   match_otp = ?, match_newsletter = ?, action = ?, tag_name = ?, delete_after_mins = ?, enabled = ?
               WHERE id = ? AND user_id = ?`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		mbID, r.Name, r.MatchFrom, r.MatchSubject,
		boolToInt(r.MatchOTP), boolToInt(r.MatchNewsletter), r.Action, r.TagName, r.DeleteAfterMins,
		boolToInt(r.Enabled), r.ID, r.UserID,
	)
	return err
}

func (s *PrivacyStore) DeleteRule(ctx context.Context, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM email_rules WHERE id = ?`, id)
	return err
}

func scanEmailRules(rows *sql.Rows) ([]*domain.EmailRule, error) {
	var out []*domain.EmailRule
	for rows.Next() {
		var (
			r                            domain.EmailRule
			matchOTP, matchNews, enabled int
			created                      string
		)
		err := rows.Scan(
			&r.ID, &r.UserID, &r.MailboxID, &r.Name, &r.MatchFrom, &r.MatchSubject,
			&matchOTP, &matchNews, &r.Action, &r.TagName, &r.DeleteAfterMins, &enabled, &created,
		)
		if err != nil {
			return nil, err
		}
		r.MatchOTP = matchOTP == 1
		r.MatchNewsletter = matchNews == 1
		r.Enabled = enabled == 1
		r.CreatedAt, _ = parseTimestamp(created)
		out = append(out, &r)
	}
	return out, rows.Err()
}
