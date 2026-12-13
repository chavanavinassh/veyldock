package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
)

// Setting key constants.
const (
	KeyAdminPasswordHash = "admin_password_hash"
	KeySessionSecret     = "session_secret"
	KeyAccessMode        = "access_mode"
	KeyAllowPermanent    = "allow_permanent_mailboxes"
	KeySignupMode        = "signup_mode"
	KeySpamSettings      = "spam_settings"
	KeyBackupSettings    = "backup_settings"
)

// SettingsStore is a simple key-value store backed by the settings table.
type SettingsStore struct {
	db      *sql.DB
	dialect Dialect
}

// Get retrieves a setting by key. Returns ("", false, nil) when the key does not exist.
func (s *SettingsStore) Get(ctx context.Context, key string) (string, bool, error) {
	var value string
	colKey := s.dialect.Ident("key")
	err := queryRowSQL(ctx, s.dialect, s.db, `SELECT value FROM settings WHERE `+colKey+` = ?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("settings get %q: %w", key, err)
	}
	return value, true, nil
}

// Set inserts or replaces a setting.
func (s *SettingsStore) Set(ctx context.Context, key, value string) error {
	colKey := s.dialect.Ident("key")
	var q string
	if s.dialect == DialectMySQL {
		q = `INSERT INTO settings (` + colKey + `, value) VALUES (?, ?)
		     ON DUPLICATE KEY UPDATE value = VALUES(value)`
	} else {
		q = `INSERT INTO settings (` + colKey + `, value) VALUES (?, ?)
		     ON CONFLICT(` + colKey + `) DO UPDATE SET value = excluded.value`
	}
	_, err := execSQL(ctx, s.dialect, s.db, q, key, value)
	if err != nil {
		return fmt.Errorf("settings set %q: %w", key, err)
	}
	return nil
}

// EnsureSessionSecret returns override if non-empty, or loads/generates a
// persistent 32-byte random hex secret from SQLite.
func (s *SettingsStore) EnsureSessionSecret(ctx context.Context, override string) (string, error) {
	if override != "" {
		return override, nil
	}
	if existing, ok, err := s.Get(ctx, KeySessionSecret); err == nil && ok && existing != "" {
		return existing, nil
	}
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("generate session secret: %w", err)
	}
	secret := hex.EncodeToString(buf)
	if err := s.Set(ctx, KeySessionSecret, secret); err != nil {
		return "", err
	}
	return secret, nil
}
