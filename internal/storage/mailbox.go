package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

// MailboxStore implements domain.MailboxRepository across SQLite, PostgreSQL, and MySQL.
type MailboxStore struct {
	db      *sql.DB
	dialect Dialect
}

const mailboxColumns = `id, COALESCE(user_id, ''), address, local_part, domain, COALESCE(label, ''), COALESCE(notes, ''), COALESCE(signature, ''), is_paused, is_permanent, expires_at, created_at`

func (s *MailboxStore) Create(ctx context.Context, m *domain.Mailbox) error {
	var userID any
	if m.UserID != "" {
		userID = m.UserID
	}
	const q = `INSERT INTO mailboxes (id, user_id, address, local_part, domain, label, notes, signature, is_paused, is_permanent, expires_at, expires_at_unix, created_at)
               VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		m.ID, userID, m.Address, m.LocalPart, m.Domain,
		m.Label, m.Notes, m.Signature, boolToInt(m.IsPaused),
		boolToInt(m.IsPermanent),
		m.ExpiresAt.UTC().Format(time.RFC3339Nano),
		m.ExpiresAt.UTC().UnixMilli(),
		m.CreatedAt.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return fmt.Errorf("mailbox create: %w", err)
	}
	return nil
}

func (s *MailboxStore) FindByAddress(ctx context.Context, address string) (*domain.Mailbox, error) {
	q := `SELECT ` + mailboxColumns + ` FROM mailboxes WHERE address = ?`
	row := queryRowSQL(ctx, s.dialect, s.db, q, address)
	return scanMailbox(row)
}

func (s *MailboxStore) FindByID(ctx context.Context, id string) (*domain.Mailbox, error) {
	q := `SELECT ` + mailboxColumns + ` FROM mailboxes WHERE id = ?`
	row := queryRowSQL(ctx, s.dialect, s.db, q, id)
	return scanMailbox(row)
}

func (s *MailboxStore) Delete(ctx context.Context, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM mailboxes WHERE id = ?`, id)
	return err
}

func (s *MailboxStore) DeleteExpired(ctx context.Context) (int64, error) {
	nowMs := time.Now().UTC().UnixMilli()
	res, err := execSQL(ctx, s.dialect, s.db,
		`DELETE FROM mailboxes WHERE is_permanent = 0 AND expires_at_unix > 0 AND expires_at_unix < ?`,
		nowMs,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *MailboxStore) ExtendExpiry(ctx context.Context, id string, expiresAt time.Time, permanent bool) error {
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE mailboxes SET is_permanent = ?, expires_at = ?, expires_at_unix = ? WHERE id = ?`,
		boolToInt(permanent),
		expiresAt.UTC().Format(time.RFC3339Nano),
		expiresAt.UTC().UnixMilli(),
		id,
	)
	return err
}

// UpdateAlias updates personal alias metadata (label, notes, paused state, and signature).
func (s *MailboxStore) UpdateAlias(ctx context.Context, id, label, notes string, paused bool, signature string) error {
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE mailboxes SET label = ?, notes = ?, signature = ?, is_paused = ? WHERE id = ?`,
		label, notes, signature, boolToInt(paused), id,
	)
	return err
}

func (s *MailboxStore) AddMember(ctx context.Context, m *domain.MailboxMember) error {
	if m.Role == "" {
		m.Role = "editor"
	}
	if m.AddedAt.IsZero() {
		m.AddedAt = time.Now().UTC()
	}
	var q string
	if s.dialect == DialectMySQL {
		q = `INSERT INTO mailbox_members (mailbox_id, user_id, role, added_at)
             VALUES (?, ?, ?, ?)
             ON DUPLICATE KEY UPDATE role = VALUES(role)`
	} else {
		q = `INSERT INTO mailbox_members (mailbox_id, user_id, role, added_at)
             VALUES (?, ?, ?, ?)
             ON CONFLICT(mailbox_id, user_id) DO UPDATE SET role = excluded.role`
	}
	_, err := execSQL(ctx, s.dialect, s.db, q, m.MailboxID, m.UserID, m.Role, m.AddedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *MailboxStore) RemoveMember(ctx context.Context, mailboxID, userID string) error {
	_, err := execSQL(ctx, s.dialect, s.db,
		`DELETE FROM mailbox_members WHERE mailbox_id = ? AND user_id = ?`,
		mailboxID, userID,
	)
	return err
}

func (s *MailboxStore) ListMembers(ctx context.Context, mailboxID string) ([]*domain.MailboxMember, error) {
	const q = `SELECT mm.mailbox_id, mm.user_id, u.username, COALESCE(u.display_name, ''), mm.role, mm.added_at
               FROM mailbox_members mm
               INNER JOIN users u ON u.id = mm.user_id
               WHERE mm.mailbox_id = ?
               ORDER BY mm.added_at ASC`
	rows, err := querySQL(ctx, s.dialect, s.db, q, mailboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*domain.MailboxMember
	for rows.Next() {
		var mem domain.MailboxMember
		var addedStr string
		if err := rows.Scan(&mem.MailboxID, &mem.UserID, &mem.Username, &mem.DisplayName, &mem.Role, &addedStr); err != nil {
			return nil, err
		}
		mem.AddedAt, _ = parseTimestamp(addedStr)
		list = append(list, &mem)
	}
	return list, rows.Err()
}

func (s *MailboxStore) GetMemberRole(ctx context.Context, mailboxID, userID string) (string, error) {
	var role string
	err := queryRowSQL(ctx, s.dialect, s.db,
		`SELECT role FROM mailbox_members WHERE mailbox_id = ? AND user_id = ?`,
		mailboxID, userID,
	).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return role, err
}

func (s *MailboxStore) ListByUser(ctx context.Context, userID string, limit, offset int) ([]*domain.Mailbox, error) {
	nowMs := time.Now().UTC().UnixMilli()
	const q = `SELECT m.id, COALESCE(m.user_id, ''), m.address, m.local_part, m.domain,
                      COALESCE(m.label, ''), COALESCE(m.notes, ''), COALESCE(m.signature, ''),
                      m.is_paused, m.is_permanent, m.expires_at, m.created_at,
                      CASE WHEN m.user_id = ? THEN 'owner' ELSE COALESCE(mm.role, 'viewer') END AS access_role,
                      COALESCE(ou.username, ''),
                      (SELECT COUNT(*) FROM mailbox_members mm2 WHERE mm2.mailbox_id = m.id)
               FROM mailboxes m
               LEFT JOIN mailbox_members mm ON mm.mailbox_id = m.id AND mm.user_id = ?
               LEFT JOIN users ou ON ou.id = m.user_id
               WHERE (m.user_id = ? OR mm.user_id IS NOT NULL)
                 AND (m.is_permanent = 1 OR m.expires_at_unix >= ?)
               ORDER BY m.created_at DESC LIMIT ? OFFSET ?`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID, userID, userID, nowMs, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("mailbox list by user: %w", err)
	}
	defer rows.Close()
	var out []*domain.Mailbox
	for rows.Next() {
		var (
			m                    domain.Mailbox
			isPaused, isPerm     int
			expiresAt, createdAt string
		)
		if err := rows.Scan(
			&m.ID, &m.UserID, &m.Address, &m.LocalPart, &m.Domain,
			&m.Label, &m.Notes, &m.Signature, &isPaused, &isPerm, &expiresAt, &createdAt,
			&m.AccessRole, &m.OwnerUsername, &m.SharedCount,
		); err != nil {
			return nil, fmt.Errorf("mailbox scan row: %w", err)
		}
		m.IsPaused = isPaused == 1
		m.IsPermanent = isPerm == 1
		m.ExpiresAt, _ = parseTimestamp(expiresAt)
		m.CreatedAt, _ = parseTimestamp(createdAt)
		if m.AccessRole == "owner" {
			m.OwnerUsername = ""
		}
		out = append(out, &m)
	}
	return out, rows.Err()
}

func (s *MailboxStore) CountByUser(ctx context.Context, userID string) (int64, error) {
	var n int64
	err := queryRowSQL(ctx, s.dialect, s.db, `SELECT COUNT(*) FROM mailboxes WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}

func (s *MailboxStore) CountActiveByUser(ctx context.Context, userID string) (int64, error) {
	var n int64
	nowMs := time.Now().UTC().UnixMilli()
	err := queryRowSQL(ctx, s.dialect, s.db,
		`SELECT COUNT(*) FROM mailboxes WHERE user_id = ? AND (is_permanent = 1 OR expires_at_unix >= ?)`,
		userID, nowMs,
	).Scan(&n)
	return n, err
}

// ListAll returns all mailboxes ordered by creation date descending.
func (s *MailboxStore) ListAll(ctx context.Context, limit, offset int) ([]*domain.Mailbox, error) {
	q := `SELECT ` + mailboxColumns + ` FROM mailboxes ORDER BY created_at DESC LIMIT ? OFFSET ?`
	rows, err := querySQL(ctx, s.dialect, s.db, q, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("mailbox list all: %w", err)
	}
	defer rows.Close()
	return scanMailboxRows(rows)
}

// CountAll returns the total number of mailboxes in the database.
func (s *MailboxStore) CountAll(ctx context.Context) (int64, error) {
	var n int64
	err := queryRowSQL(ctx, s.dialect, s.db, `SELECT COUNT(*) FROM mailboxes`).Scan(&n)
	return n, err
}

// CountActive returns the total number of non-expired mailboxes globally.
func (s *MailboxStore) CountActive(ctx context.Context) (int64, error) {
	var n int64
	nowMs := time.Now().UTC().UnixMilli()
	err := queryRowSQL(ctx, s.dialect, s.db,
		`SELECT COUNT(*) FROM mailboxes WHERE is_permanent = 1 OR expires_at_unix >= ?`,
		nowMs,
	).Scan(&n)
	return n, err
}

// CountExpired returns the total number of expired mailboxes globally.
func (s *MailboxStore) CountExpired(ctx context.Context) (int64, error) {
	var n int64
	nowMs := time.Now().UTC().UnixMilli()
	err := queryRowSQL(ctx, s.dialect, s.db,
		`SELECT COUNT(*) FROM mailboxes WHERE is_permanent = 0 AND expires_at_unix > 0 AND expires_at_unix < ?`,
		nowMs,
	).Scan(&n)
	return n, err
}

// CountByDomain returns total mailbox counts grouped by domain.
func (s *MailboxStore) CountByDomain(ctx context.Context) (map[string]int64, error) {
	rows, err := querySQL(ctx, s.dialect, s.db, `SELECT domain, COUNT(*) FROM mailboxes GROUP BY domain`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int64)
	for rows.Next() {
		var dom string
		var cnt int64
		if err := rows.Scan(&dom, &cnt); err != nil {
			return nil, err
		}
		out[dom] = cnt
	}
	return out, rows.Err()
}

type mailboxScanner interface {
	Scan(dest ...any) error
}

func scanMailboxInto(sc mailboxScanner) (*domain.Mailbox, error) {
	var (
		m                    domain.Mailbox
		isPaused, isPerm     int
		expiresAt, createdAt string
	)
	err := sc.Scan(
		&m.ID, &m.UserID, &m.Address, &m.LocalPart, &m.Domain,
		&m.Label, &m.Notes, &m.Signature, &isPaused, &isPerm, &expiresAt, &createdAt,
	)
	if err != nil {
		return nil, err
	}
	m.IsPaused = isPaused == 1
	m.IsPermanent = isPerm == 1
	m.ExpiresAt, _ = parseTimestamp(expiresAt)
	m.CreatedAt, _ = parseTimestamp(createdAt)
	return &m, nil
}

func scanMailbox(row *sql.Row) (*domain.Mailbox, error) {
	m, err := scanMailboxInto(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("mailbox scan: %w", err)
	}
	return m, nil
}

func scanMailboxRows(rows *sql.Rows) ([]*domain.Mailbox, error) {
	var out []*domain.Mailbox
	for rows.Next() {
		m, err := scanMailboxInto(rows)
		if err != nil {
			return nil, fmt.Errorf("mailbox scan row: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
