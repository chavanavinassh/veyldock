package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
	"github.com/google/uuid"
)

// ── Invite Tokens ─────────────────────────────────────────────────────────────

// InviteStore persists invitation links across SQLite, PostgreSQL, and MySQL.
type InviteStore struct {
	db      *sql.DB
	dialect Dialect
}

func (s *InviteStore) Create(ctx context.Context, inv *domain.InviteToken) error {
	if inv.ID == "" {
		inv.ID = uuid.NewString()
	}
	if inv.CreatedAt.IsZero() {
		inv.CreatedAt = time.Now().UTC()
	}
	const q = `INSERT INTO invite_tokens
               (id, token_prefix, token_hash, email, role, max_mailboxes, allowed_domains,
                max_uses, uses_count, created_by, expires_at, created_at, last_used_at)
               VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '')`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		inv.ID, inv.TokenPrefix, inv.TokenHash, strings.ToLower(strings.TrimSpace(inv.Email)),
		inv.Role, inv.MaxMailboxes, strings.Join(inv.AllowedDomains, ","),
		inv.MaxUses, inv.UsesCount, inv.CreatedBy,
		inv.ExpiresAt.UTC().Format(time.RFC3339Nano),
		inv.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (s *InviteStore) FindByTokenHash(ctx context.Context, hash string) (*domain.InviteToken, error) {
	const q = `SELECT id, token_prefix, token_hash, email, role, max_mailboxes, allowed_domains,
                      max_uses, uses_count, created_by, expires_at, created_at, last_used_at
               FROM invite_tokens WHERE token_hash = ?`
	inv, err := scanInvite(queryRowSQL(ctx, s.dialect, s.db, q, hash))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return inv, err
}

func (s *InviteStore) List(ctx context.Context) ([]*domain.InviteToken, error) {
	const q = `SELECT id, token_prefix, token_hash, email, role, max_mailboxes, allowed_domains,
                      max_uses, uses_count, created_by, expires_at, created_at, last_used_at
               FROM invite_tokens ORDER BY created_at DESC LIMIT 100`
	rows, err := querySQL(ctx, s.dialect, s.db, q)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*domain.InviteToken
	for rows.Next() {
		inv, err := scanInvite(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, inv)
	}
	return out, rows.Err()
}

func (s *InviteStore) IncrementUse(ctx context.Context, id string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE invite_tokens SET uses_count = uses_count + 1, last_used_at = ? WHERE id = ?`,
		now, id,
	)
	return err
}

func (s *InviteStore) Delete(ctx context.Context, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM invite_tokens WHERE id = ?`, id)
	return err
}

func scanInvite(sc mailboxScanner) (*domain.InviteToken, error) {
	var (
		inv                     domain.InviteToken
		domainsRaw              string
		expStr, created, lastAt string
	)
	err := sc.Scan(
		&inv.ID, &inv.TokenPrefix, &inv.TokenHash, &inv.Email, &inv.Role,
		&inv.MaxMailboxes, &domainsRaw, &inv.MaxUses, &inv.UsesCount, &inv.CreatedBy,
		&expStr, &created, &lastAt,
	)
	if err != nil {
		return nil, err
	}
	if domainsRaw != "" {
		for _, p := range strings.Split(domainsRaw, ",") {
			if d := strings.TrimSpace(p); d != "" {
				inv.AllowedDomains = append(inv.AllowedDomains, d)
			}
		}
	}
	inv.ExpiresAt, _ = parseTimestamp(expStr)
	inv.CreatedAt, _ = parseTimestamp(created)
	if lastAt != "" {
		if t, err := parseTimestamp(lastAt); err == nil {
			inv.LastUsedAt = &t
		}
	}
	return &inv, nil
}

// ── Password Reset Tokens ─────────────────────────────────────────────────────

// ResetStore manages one-time email password reset tokens.
type ResetStore struct {
	db      *sql.DB
	dialect Dialect
}

func (s *ResetStore) Create(ctx context.Context, tok *domain.PasswordResetToken) error {
	if tok.ID == "" {
		tok.ID = uuid.NewString()
	}
	if tok.CreatedAt.IsZero() {
		tok.CreatedAt = time.Now().UTC()
	}
	_, err := execSQL(ctx, s.dialect, s.db,
		`INSERT INTO password_resets (id, user_id, token_hash, expires_at, used_at, created_at) VALUES (?, ?, ?, ?, '', ?)`,
		tok.ID, tok.UserID, tok.TokenHash,
		tok.ExpiresAt.UTC().Format(time.RFC3339Nano),
		tok.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (s *ResetStore) FindByTokenHash(ctx context.Context, hash string) (*domain.PasswordResetToken, error) {
	var (
		tok                    domain.PasswordResetToken
		expStr, usedStr, crStr string
	)
	err := queryRowSQL(ctx, s.dialect, s.db,
		`SELECT id, user_id, token_hash, expires_at, used_at, created_at FROM password_resets WHERE token_hash = ?`,
		hash,
	).Scan(&tok.ID, &tok.UserID, &tok.TokenHash, &expStr, &usedStr, &crStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	tok.ExpiresAt, _ = parseTimestamp(expStr)
	tok.CreatedAt, _ = parseTimestamp(crStr)
	if usedStr != "" {
		if t, err := parseTimestamp(usedStr); err == nil {
			tok.UsedAt = &t
		}
	}
	return &tok, nil
}

func (s *ResetStore) MarkUsed(ctx context.Context, id string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := execSQL(ctx, s.dialect, s.db, `UPDATE password_resets SET used_at = ? WHERE id = ?`, now, id)
	return err
}

func (s *ResetStore) DeleteExpired(ctx context.Context) error {
	_, err := execSQL(ctx, s.dialect, s.db,
		`DELETE FROM password_resets WHERE used_at <> '' OR expires_at < ?`,
		time.Now().UTC().Add(-24*time.Hour).Format(time.RFC3339Nano),
	)
	return err
}

// ── TOTP & WebAuthn Passkeys ──────────────────────────────────────────────────

// TwoFAStore persists encrypted TOTP secrets, hashed backup codes, and passkeys.
type TwoFAStore struct {
	db      *sql.DB
	dialect Dialect
	keys    *keyBox
}

func (s *TwoFAStore) GetTOTP(ctx context.Context, userID string) (*domain.UserTOTP, error) {
	var (
		t                    domain.UserTOTP
		secEnc, recJSON      string
		enabled              int
		createdStr, verifStr string
	)
	err := queryRowSQL(ctx, s.dialect, s.db,
		`SELECT user_id, secret_enc, enabled, recovery_hashes, created_at, verified_at FROM user_totp WHERE user_id = ?`,
		userID,
	).Scan(&t.UserID, &secEnc, &enabled, &recJSON, &createdStr, &verifStr)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get totp: %w", err)
	}
	if secEnc != "" && s.keys != nil {
		if plain, err := s.keys.unseal(secEnc); err == nil {
			t.Secret = plain
		}
	}
	t.Enabled = enabled == 1
	_ = json.Unmarshal([]byte(recJSON), &t.RecoveryHashes)
	t.RecoveryCount = len(t.RecoveryHashes)
	t.CreatedAt, _ = parseTimestamp(createdStr)
	if verifStr != "" {
		if tm, err := parseTimestamp(verifStr); err == nil {
			t.VerifiedAt = &tm
		}
	}
	return &t, nil
}

func (s *TwoFAStore) SaveTOTP(ctx context.Context, totp *domain.UserTOTP) error {
	secEnc := totp.Secret
	if secEnc != "" && s.keys != nil {
		var err error
		secEnc, err = s.keys.seal(totp.Secret)
		if err != nil {
			return fmt.Errorf("seal totp secret: %w", err)
		}
	}
	if totp.CreatedAt.IsZero() {
		totp.CreatedAt = time.Now().UTC()
	}
	verStr := ""
	if totp.VerifiedAt != nil && !totp.VerifiedAt.IsZero() {
		verStr = totp.VerifiedAt.UTC().Format(time.RFC3339Nano)
	}
	recBytes, _ := json.Marshal(totp.RecoveryHashes)
	if len(recBytes) == 0 {
		recBytes = []byte("[]")
	}
	var q string
	if s.dialect == DialectMySQL {
		q = `INSERT INTO user_totp (user_id, secret_enc, enabled, recovery_hashes, created_at, verified_at)
             VALUES (?, ?, ?, ?, ?, ?)
             ON DUPLICATE KEY UPDATE
                 secret_enc = VALUES(secret_enc),
                 enabled = VALUES(enabled),
                 recovery_hashes = VALUES(recovery_hashes),
                 verified_at = VALUES(verified_at)`
	} else {
		q = `INSERT INTO user_totp (user_id, secret_enc, enabled, recovery_hashes, created_at, verified_at)
             VALUES (?, ?, ?, ?, ?, ?)
             ON CONFLICT(user_id) DO UPDATE SET
                 secret_enc = excluded.secret_enc,
                 enabled = excluded.enabled,
                 recovery_hashes = excluded.recovery_hashes,
                 verified_at = excluded.verified_at`
	}
	_, err := execSQL(ctx, s.dialect, s.db, q,
		totp.UserID, secEnc, boolToInt(totp.Enabled), string(recBytes),
		totp.CreatedAt.UTC().Format(time.RFC3339Nano), verStr,
	)
	return err
}

func (s *TwoFAStore) UpdateRecoveryHashes(ctx context.Context, userID string, hashes []string) error {
	recBytes, _ := json.Marshal(hashes)
	if len(recBytes) == 0 {
		recBytes = []byte("[]")
	}
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE user_totp SET recovery_hashes = ? WHERE user_id = ?`,
		string(recBytes), userID,
	)
	return err
}

func (s *TwoFAStore) DeleteTOTP(ctx context.Context, userID string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM user_totp WHERE user_id = ?`, userID)
	return err
}

func (s *TwoFAStore) AddPasskey(ctx context.Context, cred *domain.WebAuthnCredential) error {
	if cred.ID == "" {
		cred.ID = uuid.NewString()
	}
	if cred.CreatedAt.IsZero() {
		cred.CreatedAt = time.Now().UTC()
	}
	trJSON, _ := json.Marshal(cred.Transports)
	if len(trJSON) == 0 {
		trJSON = []byte("[]")
	}
	const q = `INSERT INTO user_passkeys
               (id, user_id, name, credential_id, algorithm, public_key_pem, sign_count, transports, created_at, last_used_at)
               VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, '')`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		cred.ID, cred.UserID, cred.Name, cred.CredentialID, cred.Algorithm,
		cred.PublicKeyPEM, cred.SignCount, string(trJSON),
		cred.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (s *TwoFAStore) ListPasskeys(ctx context.Context, userID string) ([]*domain.WebAuthnCredential, error) {
	const q = `SELECT id, user_id, name, credential_id, algorithm, public_key_pem, sign_count, transports, created_at, last_used_at
               FROM user_passkeys WHERE user_id = ? ORDER BY created_at DESC`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*domain.WebAuthnCredential
	for rows.Next() {
		c, err := scanPasskey(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

func (s *TwoFAStore) FindPasskeyByCredentialID(ctx context.Context, credID string) (*domain.WebAuthnCredential, error) {
	const q = `SELECT id, user_id, name, credential_id, algorithm, public_key_pem, sign_count, transports, created_at, last_used_at
               FROM user_passkeys WHERE credential_id = ?`
	c, err := scanPasskey(queryRowSQL(ctx, s.dialect, s.db, q, credID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return c, err
}

func (s *TwoFAStore) UpdatePasskeyCounter(ctx context.Context, id string, signCount uint32, usedAt time.Time) error {
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE user_passkeys SET sign_count = ?, last_used_at = ? WHERE id = ?`,
		signCount, usedAt.UTC().Format(time.RFC3339Nano), id,
	)
	return err
}

func (s *TwoFAStore) DeletePasskey(ctx context.Context, userID, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db,
		`DELETE FROM user_passkeys WHERE id = ? AND user_id = ?`,
		id, userID,
	)
	return err
}

func scanPasskey(sc mailboxScanner) (*domain.WebAuthnCredential, error) {
	var (
		c            domain.WebAuthnCredential
		trJSON       string
		crStr, luStr string
		cnt          int64
	)
	err := sc.Scan(
		&c.ID, &c.UserID, &c.Name, &c.CredentialID, &c.Algorithm,
		&c.PublicKeyPEM, &cnt, &trJSON, &crStr, &luStr,
	)
	if err != nil {
		return nil, err
	}
	if cnt >= 0 {
		c.SignCount = uint32(cnt)
	}
	_ = json.Unmarshal([]byte(trJSON), &c.Transports)
	c.CreatedAt, _ = parseTimestamp(crStr)
	if luStr != "" {
		if t, err := parseTimestamp(luStr); err == nil {
			c.LastUsedAt = &t
		}
	}
	return &c, nil
}
