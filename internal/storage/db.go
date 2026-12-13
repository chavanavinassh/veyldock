// Package storage implements multi-database repositories (SQLite, PostgreSQL,
// and MySQL/MariaDB) for VeylDock using pure-Go drivers with zero CGO dependency.
package storage

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"
)

// OpenOptions configures database connectivity and dialect selection.
type OpenOptions struct {
	Driver string
	DSN    string
}

// DB wraps *sql.DB, dialect metadata, and exposes all repositories.
type DB struct {
	path          string
	dialect       Dialect
	sql           *sql.DB
	keys          *keyBox
	Mailboxes     *MailboxStore
	Emails        *EmailStore
	Settings      *SettingsStore
	Users         *UserStore
	Domains       *DomainStore
	Relays        *RelayStore
	Forwarding    *ForwardingStore
	Notifications *NotificationStore
	Privacy       *PrivacyStore
	AppPasswords  *AppPasswordStore
	Drafts        *DraftStore
	Queue         *QueueStore
	Invites       *InviteStore
	Resets        *ResetStore
	TwoFA         *TwoFAStore
}

// Open opens (or creates) a database from a file path or DSN, auto-detecting SQLite, PostgreSQL, or MySQL.
func Open(pathOrDSN string) (*DB, error) {
	return OpenWithOptions(OpenOptions{DSN: pathOrDSN})
}

// OpenWithOptions opens the configured database backend, applies schemas, and runs migrations.
func OpenWithOptions(opts OpenOptions) (*DB, error) {
	dsn := strings.TrimSpace(opts.DSN)
	if dsn == "" {
		dsn = "./data/veyldock.db"
	}

	dialect, err := DetectDialect(opts.Driver, dsn)
	if err != nil {
		return nil, err
	}

	var (
		driverName string
		connStr    = dsn
	)
	switch dialect {
	case DialectSQLite:
		driverName = "sqlite"
		if connStr != ":memory:" && !strings.HasPrefix(connStr, "file:") {
			if err := os.MkdirAll(filepath.Dir(connStr), 0o755); err != nil {
				return nil, fmt.Errorf("storage: create data dir: %w", err)
			}
		}
	case DialectPostgres:
		driverName = "pgx"
	case DialectMySQL:
		driverName = "mysql"
		connStr, err = NormalizeMySQLDSN(dsn)
		if err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("storage: unsupported dialect %q", dialect)
	}

	sqldb, err := sql.Open(driverName, connStr)
	if err != nil {
		return nil, fmt.Errorf("storage: open %s: %w", dialect, err)
	}

	if dialect == DialectSQLite {
		// Single writer, multiple readers — serialize in-process SQLite writes cleanly.
		sqldb.SetMaxOpenConns(1)
	} else {
		sqldb.SetMaxOpenConns(25)
		sqldb.SetMaxIdleConns(10)
		sqldb.SetConnMaxLifetime(30 * time.Minute)
		sqldb.SetConnMaxIdleTime(5 * time.Minute)

		pingCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		err = sqldb.PingContext(pingCtx)
		cancel()
		if err != nil {
			_ = sqldb.Close()
			return nil, fmt.Errorf("storage: ping %s: %w", dialect, err)
		}
	}

	ctx := context.Background()
	if err := applySchema(ctx, dialect, sqldb); err != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("storage: migrate base schema: %w", err)
	}
	if err := migrateSchema(ctx, dialect, sqldb); err != nil {
		_ = sqldb.Close()
		return nil, fmt.Errorf("storage: migrate columns: %w", err)
	}

	keys := newKeyBox([]byte(dsn))
	settingsStore := &SettingsStore{db: sqldb, dialect: dialect}
	if secretHex, ok, err := settingsStore.Get(ctx, KeySessionSecret); err == nil && ok && secretHex != "" {
		keys.set([]byte(secretHex))
	}

	return &DB{
		path:          dsn,
		dialect:       dialect,
		sql:           sqldb,
		keys:          keys,
		Mailboxes:     &MailboxStore{db: sqldb, dialect: dialect},
		Emails:        &EmailStore{db: sqldb, dialect: dialect},
		Settings:      settingsStore,
		Users:         &UserStore{db: sqldb, dialect: dialect},
		Domains:       &DomainStore{db: sqldb, dialect: dialect, keys: keys},
		Relays:        &RelayStore{db: sqldb, dialect: dialect, keys: keys},
		Forwarding:    &ForwardingStore{db: sqldb, dialect: dialect},
		Notifications: &NotificationStore{db: sqldb, dialect: dialect, keys: keys},
		Privacy:       &PrivacyStore{db: sqldb, dialect: dialect},
		AppPasswords:  &AppPasswordStore{db: sqldb, dialect: dialect},
		Drafts:        &DraftStore{db: sqldb, dialect: dialect},
		Queue:         &QueueStore{db: sqldb, dialect: dialect, keys: keys},
		Invites:       &InviteStore{db: sqldb, dialect: dialect},
		Resets:        &ResetStore{db: sqldb, dialect: dialect},
		TwoFA:         &TwoFAStore{db: sqldb, dialect: dialect, keys: keys},
	}, nil
}

// Dialect returns the active database dialect ("sqlite", "postgres", or "mysql").
func (db *DB) Dialect() Dialect {
	if db == nil || db.dialect == "" {
		return DialectSQLite
	}
	return db.dialect
}

// SetSealSecret updates the AES-256-GCM secret used to protect stored relay passwords
// and webhook/bot tokens at rest.
func (db *DB) SetSealSecret(secret []byte) {
	if len(secret) > 0 && db.keys != nil {
		db.keys.set(secret)
	}
}

// SetAttachmentObjectStore attaches an optional S3-compatible object store for attachment offloading.
func (db *DB) SetAttachmentObjectStore(store AttachmentObjectStore) {
	if db != nil && db.Emails != nil {
		db.Emails.SetObjectStore(store)
	}
}

// SQLDB exposes the underlying *sql.DB handle for atomic backup snapshots.
func (db *DB) SQLDB() *sql.DB {
	if db == nil {
		return nil
	}
	return db.sql
}

// DBPath returns the SQLite file path or DSN string used to open this database.
func (db *DB) DBPath() string {
	if db == nil {
		return ""
	}
	return db.path
}

type columnMigration struct {
	table      string
	column     string
	sqliteDef  string
	pgDef      string
	mysqlDef   string
}

// migrateSchema adds new columns to pre-existing VeylDock databases safely across SQL dialects.
func migrateSchema(ctx context.Context, d Dialect, db *sql.DB) error {
	migrations := []columnMigration{
		{"mailboxes", "user_id", `TEXT REFERENCES users(id) ON DELETE CASCADE`, `TEXT REFERENCES users(id) ON DELETE CASCADE`, `VARCHAR(64) NULL`},
		{"mailboxes", "label", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `VARCHAR(255) NOT NULL DEFAULT ''`},
		{"mailboxes", "notes", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL`},
		{"mailboxes", "signature", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL`},
		{"mailboxes", "is_paused", `INTEGER NOT NULL DEFAULT 0`, `INTEGER NOT NULL DEFAULT 0`, `INT NOT NULL DEFAULT 0`},
		{"mailboxes", "is_permanent", `INTEGER NOT NULL DEFAULT 0`, `INTEGER NOT NULL DEFAULT 0`, `INT NOT NULL DEFAULT 0`},
		{"mailboxes", "expires_at_unix", `INTEGER NOT NULL DEFAULT 0`, `BIGINT NOT NULL DEFAULT 0`, `BIGINT NOT NULL DEFAULT 0`},
		{"emails", "is_starred", `INTEGER NOT NULL DEFAULT 0`, `INTEGER NOT NULL DEFAULT 0`, `INT NOT NULL DEFAULT 0`},
		{"emails", "is_archived", `INTEGER NOT NULL DEFAULT 0`, `INTEGER NOT NULL DEFAULT 0`, `INT NOT NULL DEFAULT 0`},
		{"emails", "is_trashed", `INTEGER NOT NULL DEFAULT 0`, `INTEGER NOT NULL DEFAULT 0`, `INT NOT NULL DEFAULT 0`},
		{"emails", "is_sent", `INTEGER NOT NULL DEFAULT 0`, `INTEGER NOT NULL DEFAULT 0`, `INT NOT NULL DEFAULT 0`},
		{"emails", "trashed_at", `INTEGER NOT NULL DEFAULT 0`, `BIGINT NOT NULL DEFAULT 0`, `BIGINT NOT NULL DEFAULT 0`},
		{"emails", "tags", `TEXT NOT NULL DEFAULT '[]'`, `TEXT NOT NULL DEFAULT '[]'`, `TEXT NOT NULL`},
		{"emails", "message_id", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `VARCHAR(255) NOT NULL DEFAULT ''`},
		{"emails", "thread_id", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `VARCHAR(255) NOT NULL DEFAULT ''`},
		{"emails", "imap_uid", `INTEGER NOT NULL DEFAULT 0`, `BIGINT NOT NULL DEFAULT 0`, `BIGINT NOT NULL DEFAULT 0`},
		{"emails", "auto_delete_at", `INTEGER NOT NULL DEFAULT 0`, `BIGINT NOT NULL DEFAULT 0`, `BIGINT NOT NULL DEFAULT 0`},
		{"email_rules", "tag_name", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `VARCHAR(128) NOT NULL DEFAULT ''`},
		{"attachments", "content_id", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `VARCHAR(255) NOT NULL DEFAULT ''`},
		{"attachments", "is_inline", `INTEGER NOT NULL DEFAULT 0`, `INTEGER NOT NULL DEFAULT 0`, `INT NOT NULL DEFAULT 0`},
		{"attachments", "storage_backend", `TEXT NOT NULL DEFAULT 'sql'`, `TEXT NOT NULL DEFAULT 'sql'`, `VARCHAR(16) NOT NULL DEFAULT 'sql'`},
		{"attachments", "storage_key", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `VARCHAR(512) NOT NULL DEFAULT ''`},
		{"domains", "catch_all_user_id", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `VARCHAR(64) NOT NULL DEFAULT ''`},
		{"domains", "dkim_enabled", `INTEGER NOT NULL DEFAULT 0`, `INTEGER NOT NULL DEFAULT 0`, `INT NOT NULL DEFAULT 0`},
		{"domains", "dkim_selector", `TEXT NOT NULL DEFAULT 'veyldock'`, `TEXT NOT NULL DEFAULT 'veyldock'`, `VARCHAR(64) NOT NULL DEFAULT 'veyldock'`},
		{"domains", "dkim_priv_enc", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL`},
		{"domains", "dkim_pub_key", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL`},
		{"domains", "dkim_created_at", `TEXT NOT NULL DEFAULT ''`, `TEXT NOT NULL DEFAULT ''`, `VARCHAR(64) NOT NULL DEFAULT ''`},
		{"smtp_relays", "delivery_mode", `TEXT NOT NULL DEFAULT 'relay'`, `TEXT NOT NULL DEFAULT 'relay'`, `VARCHAR(32) NOT NULL DEFAULT 'relay'`},
	}

	for _, m := range migrations {
		exists, err := columnExists(ctx, d, db, m.table, m.column)
		if err != nil {
			return err
		}
		if !exists {
			colDef := m.sqliteDef
			switch d {
			case DialectPostgres:
				colDef = m.pgDef
			case DialectMySQL:
				colDef = m.mysqlDef
			}
			stmt := fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, m.table, m.column, colDef)
			if _, err := db.ExecContext(ctx, stmt); err != nil {
				return fmt.Errorf("alter %s.%s: %w", m.table, m.column, err)
			}
		}
	}

	if d != DialectMySQL {
		// Ensure indexes on newly added columns exist on upgraded SQLite/PostgreSQL DBs.
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_mailboxes_expires_unix ON mailboxes(expires_at_unix)`)
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_mailboxes_user_id ON mailboxes(user_id)`)
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_emails_mailbox_archived ON emails(mailbox_id, is_archived)`)
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_emails_mailbox_trashed ON emails(mailbox_id, is_trashed)`)
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_emails_is_sent ON emails(is_sent)`)
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_emails_is_starred ON emails(is_starred)`)
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_emails_message_id ON emails(message_id)`)
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_emails_thread_id ON emails(thread_id)`)
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_emails_imap_uid ON emails(imap_uid)`)
		_, _ = db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_emails_auto_delete ON emails(auto_delete_at)`)
	}

	// Backfill thread IDs and immutable IMAP UIDs across dialects.
	_, _ = execSQL(ctx, d, db, `UPDATE emails SET thread_id = id WHERE thread_id = ''`)
	if uidRows, err := querySQL(ctx, d, db, `SELECT id FROM emails WHERE imap_uid <= 0 ORDER BY received_at ASC, id ASC`); err == nil {
		var missingIDs []string
		for uidRows.Next() {
			var eid string
			if err := uidRows.Scan(&eid); err == nil {
				missingIDs = append(missingIDs, eid)
			}
		}
		uidRows.Close()
		if len(missingIDs) > 0 {
			var maxUID int64
			_ = queryRowSQL(ctx, d, db, `SELECT COALESCE(MAX(imap_uid), 0) FROM emails`).Scan(&maxUID)
			for _, eid := range missingIDs {
				maxUID++
				_, _ = execSQL(ctx, d, db, `UPDATE emails SET imap_uid = ? WHERE id = ?`, maxUID, eid)
			}
		}
	}

	if d == DialectSQLite {
		_, _ = db.ExecContext(ctx, `
			INSERT INTO emails_fts(email_id, subject, from_addr, to_addr, body_text)
			SELECT id, subject, from_addr, to_addr, body_text FROM emails
			WHERE id NOT IN (SELECT email_id FROM emails_fts)
		`)
	}

	// Backfill expires_at_unix for rows written by older versions.
	rows, err := querySQL(ctx, d, db, `SELECT id, expires_at FROM mailboxes WHERE expires_at_unix = 0`)
	if err != nil {
		return nil
	}
	type pair struct {
		id  string
		exp int64
	}
	var pending []pair
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err == nil {
			if t, err := parseTimestamp(raw); err == nil {
				pending = append(pending, pair{id: id, exp: t.UnixMilli()})
			}
		}
	}
	rows.Close()
	for _, p := range pending {
		_, _ = execSQL(ctx, d, db, `UPDATE mailboxes SET expires_at_unix = ? WHERE id = ?`, p.exp, p.id)
	}
	return nil
}

func columnExists(ctx context.Context, d Dialect, db *sql.DB, table, column string) (bool, error) {
	switch d {
	case DialectPostgres:
		var n int
		err := db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2`,
			table, column,
		).Scan(&n)
		return n > 0, err
	case DialectMySQL:
		var n int
		err := db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM information_schema.columns WHERE table_schema = DATABASE() AND table_name = ? AND column_name = ?`,
			table, column,
		).Scan(&n)
		return n > 0, err
	default:
		rows, err := db.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info(%s)`, table))
		if err != nil {
			return false, err
		}
		defer rows.Close()
		for rows.Next() {
			var (
				cid         int
				name, ctype string
				notnull     int
				dflt        sql.NullString
				pk          int
			)
			if err := rows.Scan(&cid, &name, &ctype, &notnull, &dflt, &pk); err != nil {
				return false, err
			}
			if strings.EqualFold(name, column) {
				return true, nil
			}
		}
		return false, rows.Err()
	}
}

func parseTimestamp(raw string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, nil
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, nil
	}
	return time.Parse("2006-01-02 15:04:05", raw)
}

// Vacuum reclaims unused storage or optimizes tables depending on the active database backend.
func (db *DB) Vacuum(ctx context.Context) error {
	switch db.Dialect() {
	case DialectPostgres:
		_, err := db.sql.ExecContext(ctx, `VACUUM ANALYZE`)
		return err
	case DialectMySQL:
		rows, err := db.sql.QueryContext(ctx, `OPTIMIZE TABLE emails, attachments, mailboxes, domains, users`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			// Consume status result set returned by MySQL OPTIMIZE TABLE.
		}
		return rows.Err()
	default:
		_, err := db.sql.ExecContext(ctx, `VACUUM`)
		return err
	}
}

// SizeBytes returns the approximate database size on disk or reported by the DB engine.
func (db *DB) SizeBytes() int64 {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	switch db.Dialect() {
	case DialectPostgres:
		var total int64
		if err := db.sql.QueryRowContext(ctx, `SELECT pg_database_size(current_database())`).Scan(&total); err == nil {
			return total
		}
		return 0
	case DialectMySQL:
		var total int64
		if err := db.sql.QueryRowContext(ctx, `SELECT COALESCE(SUM(data_length + index_length), 0) FROM information_schema.tables WHERE table_schema = DATABASE()`).Scan(&total); err == nil {
			return total
		}
		return 0
	default:
		if db.path == "" || db.path == ":memory:" || strings.HasPrefix(db.path, "file:") {
			return 0
		}
		var total int64
		for _, p := range []string{db.path, db.path + "-wal", db.path + "-shm"} {
			if st, err := os.Stat(p); err == nil {
				total += st.Size()
			}
		}
		return total
	}
}

// Close releases the database connection.
func (db *DB) Close() error { return db.sql.Close() }
