package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

// ── Outbound SMTP Relays ──────────────────────────────────────────────────────

// RelayStore manages global and per-user outbound SMTP configurations.
type RelayStore struct {
	db      *sql.DB
	dialect Dialect
	keys    *keyBox
}

func (s *RelayStore) GetGlobal(ctx context.Context) (*domain.SMTPRelay, error) {
	return s.getByOwner(ctx, "global")
}

func (s *RelayStore) GetForUser(ctx context.Context, userID string) (*domain.SMTPRelay, error) {
	if userID == "" {
		return nil, nil
	}
	return s.getByOwner(ctx, "user:"+userID)
}

func (s *RelayStore) getByOwner(ctx context.Context, ownerKey string) (*domain.SMTPRelay, error) {
	const q = `SELECT id, owner_key, COALESCE(user_id, ''), host, port, username, password_enc,
                      encryption, COALESCE(delivery_mode, 'relay'), from_address, from_name, enabled, allow_users, updated_at
               FROM smtp_relays WHERE owner_key = ?`
	var (
		r                   domain.SMTPRelay
		passEnc, updatedStr string
		enabled, allowUsers int
	)
	err := queryRowSQL(ctx, s.dialect, s.db, q, ownerKey).Scan(
		&r.ID, &r.OwnerKey, &r.UserID, &r.Host, &r.Port, &r.Username, &passEnc,
		&r.Encryption, &r.DeliveryMode, &r.FromAddress, &r.FromName, &enabled, &allowUsers, &updatedStr,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("relay get %q: %w", ownerKey, err)
	}
	if r.DeliveryMode == "" {
		r.DeliveryMode = domain.DeliveryModeRelay
	}
	r.Enabled = enabled == 1
	r.AllowUsers = allowUsers == 1
	r.UpdatedAt, _ = parseTimestamp(updatedStr)
	if passEnc != "" {
		r.HasPassword = true
		if plain, err := s.keys.unseal(passEnc); err == nil {
			r.Password = plain
		}
	}
	return &r, nil
}

func (s *RelayStore) Upsert(ctx context.Context, r *domain.SMTPRelay) error {
	passEnc, err := s.keys.seal(r.Password)
	if err != nil {
		return fmt.Errorf("seal relay password: %w", err)
	}
	var userID any
	if r.UserID != "" {
		userID = r.UserID
	}
	mode := r.DeliveryMode
	if mode == "" {
		mode = domain.DeliveryModeRelay
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	var q string
	if s.dialect == DialectMySQL {
		q = `INSERT INTO smtp_relays
             (id, owner_key, user_id, host, port, username, password_enc, encryption, delivery_mode, from_address, from_name, enabled, allow_users, updated_at)
             VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
             ON DUPLICATE KEY UPDATE
                 host = VALUES(host),
                 port = VALUES(port),
                 username = VALUES(username),
                 password_enc = VALUES(password_enc),
                 encryption = VALUES(encryption),
                 delivery_mode = VALUES(delivery_mode),
                 from_address = VALUES(from_address),
                 from_name = VALUES(from_name),
                 enabled = VALUES(enabled),
                 allow_users = VALUES(allow_users),
                 updated_at = VALUES(updated_at)`
	} else {
		q = `INSERT INTO smtp_relays
             (id, owner_key, user_id, host, port, username, password_enc, encryption, delivery_mode, from_address, from_name, enabled, allow_users, updated_at)
             VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
             ON CONFLICT(owner_key) DO UPDATE SET
                 host = excluded.host,
                 port = excluded.port,
                 username = excluded.username,
                 password_enc = excluded.password_enc,
                 encryption = excluded.encryption,
                 delivery_mode = excluded.delivery_mode,
                 from_address = excluded.from_address,
                 from_name = excluded.from_name,
                 enabled = excluded.enabled,
                 allow_users = excluded.allow_users,
                 updated_at = excluded.updated_at`
	}
	_, err = execSQL(ctx, s.dialect, s.db, q,
		r.ID, r.OwnerKey, userID, r.Host, r.Port, r.Username, passEnc,
		r.Encryption, mode, r.FromAddress, r.FromName, boolToInt(r.Enabled), boolToInt(r.AllowUsers), nowStr,
	)
	if err != nil {
		return fmt.Errorf("relay upsert: %w", err)
	}
	r.HasPassword = r.Password != ""
	return nil
}

func (s *RelayStore) Delete(ctx context.Context, ownerKey string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM smtp_relays WHERE owner_key = ?`, ownerKey)
	return err
}

// ── Auto-Forwarding Rules ─────────────────────────────────────────────────────

// ForwardingStore manages per-user forwarding rules across SQLite, PostgreSQL, and MySQL.
type ForwardingStore struct {
	db      *sql.DB
	dialect Dialect
}

func (s *ForwardingStore) Create(ctx context.Context, rule *domain.ForwardingRule) error {
	var mbID any
	if rule.MailboxID != "" {
		mbID = rule.MailboxID
	}
	if rule.CreatedAt.IsZero() {
		rule.CreatedAt = time.Now().UTC()
	}
	const q = `INSERT INTO forwarding_rules
               (id, user_id, mailbox_id, name, match_from, match_subject, target_address, enabled, created_at)
               VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		rule.ID, rule.UserID, mbID, rule.Name, rule.MatchFrom, rule.MatchSubject,
		rule.TargetAddress, boolToInt(rule.Enabled), rule.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (s *ForwardingStore) FindByID(ctx context.Context, id string) (*domain.ForwardingRule, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), name, match_from, match_subject, target_address, enabled, created_at
               FROM forwarding_rules WHERE id = ?`
	var (
		r       domain.ForwardingRule
		enabled int
		created string
	)
	err := queryRowSQL(ctx, s.dialect, s.db, q, id).Scan(
		&r.ID, &r.UserID, &r.MailboxID, &r.Name, &r.MatchFrom, &r.MatchSubject, &r.TargetAddress, &enabled, &created,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	r.Enabled = enabled == 1
	r.CreatedAt, _ = parseTimestamp(created)
	return &r, nil
}

func (s *ForwardingStore) ListByUser(ctx context.Context, userID string) ([]*domain.ForwardingRule, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), name, match_from, match_subject, target_address, enabled, created_at
               FROM forwarding_rules WHERE user_id = ? ORDER BY created_at DESC`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanForwardingRules(rows)
}

func (s *ForwardingStore) ListActiveForMailbox(ctx context.Context, userID, mailboxID string) ([]*domain.ForwardingRule, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), name, match_from, match_subject, target_address, enabled, created_at
               FROM forwarding_rules
               WHERE user_id = ? AND enabled = 1 AND (mailbox_id IS NULL OR mailbox_id = ?)
               ORDER BY created_at ASC`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID, mailboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanForwardingRules(rows)
}

func (s *ForwardingStore) Update(ctx context.Context, rule *domain.ForwardingRule) error {
	var mbID any
	if rule.MailboxID != "" {
		mbID = rule.MailboxID
	}
	const q = `UPDATE forwarding_rules
               SET mailbox_id = ?, name = ?, match_from = ?, match_subject = ?, target_address = ?, enabled = ?
               WHERE id = ? AND user_id = ?`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		mbID, rule.Name, rule.MatchFrom, rule.MatchSubject, rule.TargetAddress,
		boolToInt(rule.Enabled), rule.ID, rule.UserID,
	)
	return err
}

func (s *ForwardingStore) Delete(ctx context.Context, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM forwarding_rules WHERE id = ?`, id)
	return err
}

func scanForwardingRules(rows *sql.Rows) ([]*domain.ForwardingRule, error) {
	var out []*domain.ForwardingRule
	for rows.Next() {
		var (
			r       domain.ForwardingRule
			enabled int
			created string
		)
		if err := rows.Scan(&r.ID, &r.UserID, &r.MailboxID, &r.Name, &r.MatchFrom, &r.MatchSubject, &r.TargetAddress, &enabled, &created); err != nil {
			return nil, err
		}
		r.Enabled = enabled == 1
		r.CreatedAt, _ = parseTimestamp(created)
		out = append(out, &r)
	}
	return out, rows.Err()
}

// ── Notification Channels ─────────────────────────────────────────────────────

// NotificationStore manages encrypted alert channels (ntfy, Telegram, Discord, Webhook).
type NotificationStore struct {
	db      *sql.DB
	dialect Dialect
	keys    *keyBox
}

func (s *NotificationStore) Create(ctx context.Context, ch *domain.NotificationChannel) error {
	enc, err := s.keys.seal(ch.Config)
	if err != nil {
		return fmt.Errorf("seal notification config: %w", err)
	}
	var mbID any
	if ch.MailboxID != "" {
		mbID = ch.MailboxID
	}
	if ch.CreatedAt.IsZero() {
		ch.CreatedAt = time.Now().UTC()
	}
	const q = `INSERT INTO notification_channels
               (id, user_id, mailbox_id, type, name, config_enc, otp_only, enabled, created_at)
               VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err = execSQL(ctx, s.dialect, s.db, q,
		ch.ID, ch.UserID, mbID, ch.Type, ch.Name, enc,
		boolToInt(ch.OTPOnly), boolToInt(ch.Enabled), ch.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (s *NotificationStore) FindByID(ctx context.Context, id string) (*domain.NotificationChannel, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), type, name, config_enc, otp_only, enabled, created_at
               FROM notification_channels WHERE id = ?`
	var (
		ch               domain.NotificationChannel
		enc, created     string
		otpOnly, enabled int
	)
	err := queryRowSQL(ctx, s.dialect, s.db, q, id).Scan(
		&ch.ID, &ch.UserID, &ch.MailboxID, &ch.Type, &ch.Name, &enc, &otpOnly, &enabled, &created,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	ch.OTPOnly = otpOnly == 1
	ch.Enabled = enabled == 1
	ch.CreatedAt, _ = parseTimestamp(created)
	if plain, err := s.keys.unseal(enc); err == nil {
		ch.Config = plain
	}
	return &ch, nil
}

func (s *NotificationStore) ListByUser(ctx context.Context, userID string) ([]*domain.NotificationChannel, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), type, name, config_enc, otp_only, enabled, created_at
               FROM notification_channels WHERE user_id = ? ORDER BY created_at DESC`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return s.scanChannels(rows)
}

func (s *NotificationStore) ListActiveForMailbox(ctx context.Context, userID, mailboxID string) ([]*domain.NotificationChannel, error) {
	const q = `SELECT id, user_id, COALESCE(mailbox_id, ''), type, name, config_enc, otp_only, enabled, created_at
               FROM notification_channels
               WHERE user_id = ? AND enabled = 1 AND (mailbox_id IS NULL OR mailbox_id = ?)
               ORDER BY created_at ASC`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID, mailboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return s.scanChannels(rows)
}

func (s *NotificationStore) Update(ctx context.Context, ch *domain.NotificationChannel) error {
	enc, err := s.keys.seal(ch.Config)
	if err != nil {
		return fmt.Errorf("seal notification config: %w", err)
	}
	var mbID any
	if ch.MailboxID != "" {
		mbID = ch.MailboxID
	}
	const q = `UPDATE notification_channels
               SET mailbox_id = ?, name = ?, config_enc = ?, otp_only = ?, enabled = ?
               WHERE id = ? AND user_id = ?`
	_, err = execSQL(ctx, s.dialect, s.db, q,
		mbID, ch.Name, enc, boolToInt(ch.OTPOnly), boolToInt(ch.Enabled), ch.ID, ch.UserID,
	)
	return err
}

func (s *NotificationStore) Delete(ctx context.Context, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM notification_channels WHERE id = ?`, id)
	return err
}

func (s *NotificationStore) scanChannels(rows *sql.Rows) ([]*domain.NotificationChannel, error) {
	var out []*domain.NotificationChannel
	for rows.Next() {
		var (
			ch               domain.NotificationChannel
			enc, created     string
			otpOnly, enabled int
		)
		if err := rows.Scan(&ch.ID, &ch.UserID, &ch.MailboxID, &ch.Type, &ch.Name, &enc, &otpOnly, &enabled, &created); err != nil {
			return nil, err
		}
		ch.OTPOnly = otpOnly == 1
		ch.Enabled = enabled == 1
		ch.CreatedAt, _ = parseTimestamp(created)
		if plain, err := s.keys.unseal(enc); err == nil {
			ch.Config = plain
		}
		out = append(out, &ch)
	}
	return out, rows.Err()
}
