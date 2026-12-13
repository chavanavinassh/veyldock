package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/dml-labs/veyldock/internal/domain"
)

// DomainStore implements domain.DomainRepository across SQLite, PostgreSQL, and MySQL.
type DomainStore struct {
	db      *sql.DB
	dialect Dialect
	keys    *keyBox
}

const domainSelectCols = `id, domain, is_enabled, is_default, catch_all, COALESCE(catch_all_user_id, ''), source, notes, created_at,
                          dkim_enabled, dkim_selector, dkim_priv_enc, dkim_pub_key, dkim_created_at`

func (s *DomainStore) Upsert(ctx context.Context, d *domain.CustomDomain) error {
	if d.ID == "" {
		d.ID = uuid.NewString()
	}
	if d.CreatedAt.IsZero() {
		d.CreatedAt = time.Now().UTC()
	}
	if d.Source == "" {
		d.Source = "db"
	}
	if d.DKIMSelector == "" {
		d.DKIMSelector = "veyldock"
	}
	privEnc := ""
	if d.DKIMPrivateKey != "" && s.keys != nil {
		var err error
		privEnc, err = s.keys.seal(d.DKIMPrivateKey)
		if err != nil {
			return fmt.Errorf("seal dkim private key: %w", err)
		}
	}
	dkimCreatedStr := ""
	if d.DKIMCreatedAt != nil && !d.DKIMCreatedAt.IsZero() {
		dkimCreatedStr = d.DKIMCreatedAt.UTC().Format(time.RFC3339Nano)
	}
	name := strings.ToLower(strings.TrimSpace(d.Domain))
	var q string
	if s.dialect == DialectMySQL {
		q = `INSERT INTO domains (id, domain, is_enabled, is_default, catch_all, catch_all_user_id, source, notes, created_at,
                                  dkim_enabled, dkim_selector, dkim_priv_enc, dkim_pub_key, dkim_created_at)
             VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
             ON DUPLICATE KEY UPDATE
                 source = CASE WHEN domains.source = 'env' OR VALUES(source) = 'env' THEN 'env' ELSE domains.source END`
	} else {
		q = `INSERT INTO domains (id, domain, is_enabled, is_default, catch_all, catch_all_user_id, source, notes, created_at,
                                  dkim_enabled, dkim_selector, dkim_priv_enc, dkim_pub_key, dkim_created_at)
             VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
             ON CONFLICT(domain) DO UPDATE SET
                 source = CASE WHEN domains.source = 'env' OR excluded.source = 'env' THEN 'env' ELSE domains.source END`
	}
	_, err := execSQL(ctx, s.dialect, s.db, q,
		d.ID, name, boolToInt(d.IsEnabled), boolToInt(d.IsDefault), boolToInt(d.CatchAll), d.CatchAllUserID,
		d.Source, d.Notes, d.CreatedAt.UTC().Format(time.RFC3339Nano),
		boolToInt(d.DKIMEnabled), d.DKIMSelector, privEnc, d.DKIMPublicKey, dkimCreatedStr,
	)
	if err != nil {
		return fmt.Errorf("domain upsert: %w", err)
	}
	return nil
}

func (s *DomainStore) FindByName(ctx context.Context, name string) (*domain.CustomDomain, error) {
	q := `SELECT ` + domainSelectCols + ` FROM domains WHERE domain = ?`
	row := queryRowSQL(ctx, s.dialect, s.db, q, strings.ToLower(strings.TrimSpace(name)))
	d, err := s.scanDomain(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return d, err
}

func (s *DomainStore) List(ctx context.Context) ([]*domain.CustomDomain, error) {
	q := `SELECT ` + domainSelectCols + ` FROM domains ORDER BY is_default DESC, created_at ASC`
	return s.queryDomains(ctx, q)
}

func (s *DomainStore) ListEnabled(ctx context.Context) ([]*domain.CustomDomain, error) {
	q := `SELECT ` + domainSelectCols + ` FROM domains WHERE is_enabled = 1 ORDER BY is_default DESC, created_at ASC`
	return s.queryDomains(ctx, q)
}

func (s *DomainStore) queryDomains(ctx context.Context, q string) ([]*domain.CustomDomain, error) {
	rows, err := querySQL(ctx, s.dialect, s.db, q)
	if err != nil {
		return nil, fmt.Errorf("domain list: %w", err)
	}
	defer rows.Close()
	var out []*domain.CustomDomain
	for rows.Next() {
		d, err := s.scanDomain(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *DomainStore) SetDefault(ctx context.Context, name string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := execSQL(ctx, s.dialect, tx, `UPDATE domains SET is_default = 0`); err != nil {
		return err
	}
	res, err := execSQL(ctx, s.dialect, tx, `UPDATE domains SET is_default = 1, is_enabled = 1 WHERE domain = ?`, name)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("domain %q not found", name)
	}
	return tx.Commit()
}

func (s *DomainStore) Update(ctx context.Context, name string, enabled, catchAll bool, notes string) error {
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE domains SET is_enabled = ?, catch_all = ?, notes = ? WHERE domain = ?`,
		boolToInt(enabled), boolToInt(catchAll), notes, strings.ToLower(strings.TrimSpace(name)),
	)
	return err
}

func (s *DomainStore) SetCatchAllUser(ctx context.Context, name, userID string) error {
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE domains SET catch_all_user_id = ? WHERE domain = ?`,
		strings.TrimSpace(userID), strings.ToLower(strings.TrimSpace(name)),
	)
	return err
}

func (s *DomainStore) UpdateDKIM(ctx context.Context, name, selector, privateKeyPEM, publicKeyB64 string, enabled bool, createdAt time.Time) error {
	privEnc := privateKeyPEM
	if privateKeyPEM != "" && s.keys != nil {
		var err error
		privEnc, err = s.keys.seal(privateKeyPEM)
		if err != nil {
			return fmt.Errorf("seal dkim private key: %w", err)
		}
	}
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE domains
         SET dkim_selector = ?, dkim_priv_enc = ?, dkim_pub_key = ?, dkim_enabled = ?, dkim_created_at = ?
         WHERE domain = ?`,
		selector, privEnc, publicKeyB64, boolToInt(enabled),
		createdAt.UTC().Format(time.RFC3339Nano), strings.ToLower(strings.TrimSpace(name)),
	)
	return err
}

func (s *DomainStore) SetDKIMEnabled(ctx context.Context, name string, enabled bool) error {
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE domains SET dkim_enabled = ? WHERE domain = ?`,
		boolToInt(enabled), strings.ToLower(strings.TrimSpace(name)),
	)
	return err
}

func (s *DomainStore) Delete(ctx context.Context, name string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM domains WHERE domain = ?`, strings.ToLower(strings.TrimSpace(name)))
	return err
}

func (s *DomainStore) scanDomain(sc mailboxScanner) (*domain.CustomDomain, error) {
	var (
		d                         domain.CustomDomain
		enabled, def, catch, dkim int
		createdAt                 string
		privEnc, dkimCreatedStr   string
	)
	err := sc.Scan(
		&d.ID, &d.Domain, &enabled, &def, &catch, &d.CatchAllUserID, &d.Source, &d.Notes, &createdAt,
		&dkim, &d.DKIMSelector, &privEnc, &d.DKIMPublicKey, &dkimCreatedStr,
	)
	if err != nil {
		return nil, err
	}
	d.IsEnabled = enabled == 1
	d.IsDefault = def == 1
	d.CatchAll = catch == 1
	d.DKIMEnabled = dkim == 1
	if d.DKIMSelector == "" {
		d.DKIMSelector = "veyldock"
	}
	d.CreatedAt, _ = parseTimestamp(createdAt)
	if privEnc != "" {
		d.DKIMHasKey = true
		if s.keys != nil {
			if plain, err := s.keys.unseal(privEnc); err == nil {
				d.DKIMPrivateKey = plain
			}
		}
	}
	if d.DKIMPublicKey != "" {
		d.DKIMTXTRecord = "v=DKIM1; k=rsa; p=" + strings.TrimSpace(d.DKIMPublicKey)
	}
	if dkimCreatedStr != "" {
		if t, err := parseTimestamp(dkimCreatedStr); err == nil {
			d.DKIMCreatedAt = &t
		}
	}
	return &d, nil
}
