package storage

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/dml-labs/veyldock/internal/domain"
)

// AppPasswordStore implements domain.AppPasswordRepository across SQLite, PostgreSQL, and MySQL.
type AppPasswordStore struct {
	db      *sql.DB
	dialect Dialect
}

// Create generates a high-entropy application password for userID, returning the
// metadata record and the plaintext secret once. Only a SHA-256 digest is stored.
func (s *AppPasswordStore) Create(ctx context.Context, userID, name string) (*domain.AppPassword, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "Mail Client"
	}

	rawBytes := make([]byte, 20)
	if _, err := rand.Read(rawBytes); err != nil {
		return nil, "", fmt.Errorf("app password random: %w", err)
	}
	rawToken := "mt_" + base64.RawURLEncoding.EncodeToString(rawBytes)
	prefix := rawToken
	if len(prefix) > 10 {
		prefix = prefix[:10]
	}

	sum := sha256.Sum256([]byte(rawToken))
	hashHex := hex.EncodeToString(sum[:])

	now := time.Now().UTC()
	rec := &domain.AppPassword{
		ID:          uuid.NewString(),
		UserID:      userID,
		Name:        name,
		TokenPrefix: prefix,
		TokenHash:   hashHex,
		CreatedAt:   now,
	}

	const q = `INSERT INTO user_app_passwords (id, user_id, name, token_prefix, token_hash, created_at, last_used_at)
               VALUES (?, ?, ?, ?, ?, ?, '')`
	if _, err := execSQL(ctx, s.dialect, s.db, q,
		rec.ID, rec.UserID, rec.Name, rec.TokenPrefix, rec.TokenHash, now.Format(time.RFC3339Nano),
	); err != nil {
		return nil, "", fmt.Errorf("create app password: %w", err)
	}
	return rec, rawToken, nil
}

// ListByUser returns all application passwords registered by userID (newest first).
func (s *AppPasswordStore) ListByUser(ctx context.Context, userID string) ([]*domain.AppPassword, error) {
	const q = `SELECT id, user_id, name, token_prefix, created_at, last_used_at
               FROM user_app_passwords
               WHERE user_id = ?
               ORDER BY created_at DESC`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID)
	if err != nil {
		return nil, fmt.Errorf("list app passwords: %w", err)
	}
	defer rows.Close()

	var list []*domain.AppPassword
	for rows.Next() {
		var (
			ap         domain.AppPassword
			createdRaw string
			usedRaw    string
		)
		if err := rows.Scan(&ap.ID, &ap.UserID, &ap.Name, &ap.TokenPrefix, &createdRaw, &usedRaw); err != nil {
			return nil, err
		}
		ap.CreatedAt, _ = parseTimestamp(createdRaw)
		if usedRaw != "" {
			if t, err := parseTimestamp(usedRaw); err == nil {
				ap.LastUsedAt = &t
			}
		}
		list = append(list, &ap)
	}
	return list, rows.Err()
}

// Delete revokes an application password scoped to userID.
func (s *AppPasswordStore) Delete(ctx context.Context, userID, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM user_app_passwords WHERE id = ? AND user_id = ?`, id, userID)
	return err
}

// Verify checks whether rawToken matches any active app password for userID and stamps last_used_at.
func (s *AppPasswordStore) Verify(ctx context.Context, userID, rawToken string) (*domain.AppPassword, error) {
	rawToken = strings.TrimSpace(rawToken)
	if userID == "" || rawToken == "" {
		return nil, nil
	}
	sum := sha256.Sum256([]byte(rawToken))
	candidateHash := hex.EncodeToString(sum[:])

	const q = `SELECT id, user_id, name, token_prefix, token_hash, created_at
               FROM user_app_passwords WHERE user_id = ?`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID)
	if err != nil {
		return nil, fmt.Errorf("verify app password: %w", err)
	}
	var matched *domain.AppPassword
	for rows.Next() {
		var (
			ap         domain.AppPassword
			createdRaw string
		)
		if err := rows.Scan(&ap.ID, &ap.UserID, &ap.Name, &ap.TokenPrefix, &ap.TokenHash, &createdRaw); err != nil {
			rows.Close()
			return nil, err
		}
		if subtle.ConstantTimeCompare([]byte(ap.TokenHash), []byte(candidateHash)) == 1 && matched == nil {
			ap.CreatedAt, _ = parseTimestamp(createdRaw)
			copyRec := ap
			matched = &copyRec
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()

	if matched == nil {
		return nil, nil
	}
	now := time.Now().UTC()
	_, _ = execSQL(ctx, s.dialect, s.db,
		`UPDATE user_app_passwords SET last_used_at = ? WHERE id = ?`,
		now.Format(time.RFC3339Nano), matched.ID,
	)
	matched.LastUsedAt = &now
	return matched, nil
}
