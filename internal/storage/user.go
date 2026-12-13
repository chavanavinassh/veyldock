package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

// UserStore implements domain.UserRepository across SQLite, PostgreSQL, and MySQL.
type UserStore struct {
	db      *sql.DB
	dialect Dialect
}

const userColumns = `id, username, display_name, email, password_hash, role, is_active, max_mailboxes, allowed_domains, token_version, created_at, updated_at, last_login_at`

func (s *UserStore) Create(ctx context.Context, u *domain.User) error {
	now := time.Now().UTC()
	if u.CreatedAt.IsZero() {
		u.CreatedAt = now
	}
	if u.UpdatedAt.IsZero() {
		u.UpdatedAt = now
	}
	if u.TokenVersion <= 0 {
		u.TokenVersion = 1
	}
	const q = `INSERT INTO users
               (id, username, display_name, email, password_hash, role, is_active, max_mailboxes, allowed_domains, token_version, created_at, updated_at, last_login_at)
               VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		u.ID,
		strings.ToLower(strings.TrimSpace(u.Username)),
		u.DisplayName,
		u.Email,
		u.PasswordHash,
		u.Role,
		boolToInt(u.IsActive),
		u.MaxMailboxes,
		strings.Join(u.AllowedDomains, ","),
		u.TokenVersion,
		u.CreatedAt.UTC().Format(time.RFC3339Nano),
		u.UpdatedAt.UTC().Format(time.RFC3339Nano),
		u.LastLoginAt,
	)
	if err != nil {
		return fmt.Errorf("user create: %w", err)
	}
	return nil
}

func (s *UserStore) FindByID(ctx context.Context, id string) (*domain.User, error) {
	q := `SELECT ` + userColumns + ` FROM users WHERE id = ?`
	u, err := scanUser(queryRowSQL(ctx, s.dialect, s.db, q, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func (s *UserStore) FindByUsername(ctx context.Context, username string) (*domain.User, error) {
	q := `SELECT ` + userColumns + ` FROM users WHERE username = ?`
	u, err := scanUser(queryRowSQL(ctx, s.dialect, s.db, q, strings.ToLower(strings.TrimSpace(username))))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func (s *UserStore) FindByEmail(ctx context.Context, email string) (*domain.User, error) {
	target := strings.ToLower(strings.TrimSpace(email))
	if target == "" {
		return nil, nil
	}
	q := `SELECT ` + userColumns + ` FROM users WHERE LOWER(email) = ? LIMIT 1`
	u, err := scanUser(queryRowSQL(ctx, s.dialect, s.db, q, target))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func (s *UserStore) List(ctx context.Context, search, role string, limit, offset int) ([]*domain.User, int64, error) {
	var conds []string
	var args []any
	if search = strings.TrimSpace(strings.ToLower(search)); search != "" {
		like := "%" + search + "%"
		conds = append(conds, `(LOWER(username) LIKE ? OR LOWER(display_name) LIKE ? OR LOWER(email) LIKE ?)`)
		args = append(args, like, like, like)
	}
	if role != "" && role != "all" {
		conds = append(conds, `role = ?`)
		args = append(args, role)
	}

	where := ""
	if len(conds) > 0 {
		where = "WHERE " + strings.Join(conds, " AND ")
	}

	var total int64
	if err := queryRowSQL(ctx, s.dialect, s.db, `SELECT COUNT(*) FROM users `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("user count: %w", err)
	}

	q := `SELECT ` + userColumns + ` FROM users ` + where + ` ORDER BY created_at DESC LIMIT ? OFFSET ?`
	listArgs := append(append([]any{}, args...), limit, offset)
	rows, err := querySQL(ctx, s.dialect, s.db, q, listArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("user list: %w", err)
	}
	defer rows.Close()

	var users []*domain.User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, u)
	}
	return users, total, rows.Err()
}

func (s *UserStore) Update(ctx context.Context, u *domain.User) error {
	u.UpdatedAt = time.Now().UTC()
	const q = `UPDATE users
               SET display_name = ?, email = ?, role = ?, is_active = ?, max_mailboxes = ?,
                   allowed_domains = ?, token_version = ?, updated_at = ?
               WHERE id = ?`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		u.DisplayName,
		u.Email,
		u.Role,
		boolToInt(u.IsActive),
		u.MaxMailboxes,
		strings.Join(u.AllowedDomains, ","),
		u.TokenVersion,
		u.UpdatedAt.Format(time.RFC3339Nano),
		u.ID,
	)
	return err
}

func (s *UserStore) UpdatePassword(ctx context.Context, id, passwordHash string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE users SET password_hash = ?, token_version = token_version + 1, updated_at = ? WHERE id = ?`,
		passwordHash, now, id,
	)
	return err
}

func (s *UserStore) UpdateLastLogin(ctx context.Context, id string, at time.Time) error {
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE users SET last_login_at = ? WHERE id = ?`,
		at.UTC().Format(time.RFC3339Nano), id,
	)
	return err
}

func (s *UserStore) Delete(ctx context.Context, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM users WHERE id = ?`, id)
	return err
}

func (s *UserStore) CountAll(ctx context.Context) (int64, error) {
	var n int64
	err := queryRowSQL(ctx, s.dialect, s.db, `SELECT COUNT(*) FROM users`).Scan(&n)
	return n, err
}

func (s *UserStore) CountActiveAdmins(ctx context.Context) (int64, error) {
	var n int64
	err := queryRowSQL(ctx, s.dialect, s.db, `SELECT COUNT(*) FROM users WHERE role = 'admin' AND is_active = 1`).Scan(&n)
	return n, err
}

func scanUser(sc mailboxScanner) (*domain.User, error) {
	var (
		u                     domain.User
		isActive              int
		allowedCSV            string
		createdAt, updatedAt  string
	)
	err := sc.Scan(
		&u.ID, &u.Username, &u.DisplayName, &u.Email, &u.PasswordHash,
		&u.Role, &isActive, &u.MaxMailboxes, &allowedCSV, &u.TokenVersion,
		&createdAt, &updatedAt, &u.LastLoginAt,
	)
	if err != nil {
		return nil, err
	}
	u.IsActive = isActive == 1
	u.CreatedAt, _ = parseTimestamp(createdAt)
	u.UpdatedAt, _ = parseTimestamp(updatedAt)
	if strings.TrimSpace(allowedCSV) != "" {
		for _, d := range strings.Split(allowedCSV, ",") {
			d = strings.ToLower(strings.TrimSpace(d))
			if d != "" {
				u.AllowedDomains = append(u.AllowedDomains, d)
			}
		}
	} else {
		u.AllowedDomains = []string{}
	}
	return &u, nil
}
