package storage

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"

	mysqldrv "github.com/go-sql-driver/mysql"
)

// Dialect identifies the active relational database backend.
type Dialect string

const (
	DialectSQLite   Dialect = "sqlite"
	DialectPostgres Dialect = "postgres"
	DialectMySQL    Dialect = "mysql"
)

// DetectDialect resolves the target SQL dialect from an optional explicit driver
// name ("sqlite", "postgres", "mysql") and connection string/path.
func DetectDialect(driver, dsn string) (Dialect, error) {
	normDriver := strings.ToLower(strings.TrimSpace(driver))
	switch normDriver {
	case "", "auto":
		// Infer below from DSN.
	case "sqlite", "sqlite3":
		return DialectSQLite, nil
	case "postgres", "postgresql", "pg", "pgx":
		return DialectPostgres, nil
	case "mysql", "mariadb":
		return DialectMySQL, nil
	default:
		return "", fmt.Errorf("storage: unsupported database driver %q (expected sqlite, postgres, or mysql)", driver)
	}

	lowDSN := strings.ToLower(strings.TrimSpace(dsn))
	switch {
	case strings.HasPrefix(lowDSN, "postgres://"), strings.HasPrefix(lowDSN, "postgresql://"):
		return DialectPostgres, nil
	case strings.HasPrefix(lowDSN, "mysql://"), strings.HasPrefix(lowDSN, "mariadb://"),
		strings.Contains(lowDSN, "@tcp("), strings.Contains(lowDSN, "@unix("):
		return DialectMySQL, nil
	default:
		return DialectSQLite, nil
	}
}

// Ident quotes a SQL identifier safely for the dialect (for reserved words such as `key`).
func (d Dialect) Ident(name string) string {
	if d == DialectMySQL {
		return "`" + name + "`"
	}
	return `"` + name + `"`
}

// NormalizeMySQLDSN converts URL-style MySQL DSNs (`mysql://user:pass@host:3306/db`)
// into native go-sql-driver/mysql format while preserving Go DSN strings cleanly.
func NormalizeMySQLDSN(raw string) (string, error) {
	trimmed := strings.TrimSpace(raw)
	low := strings.ToLower(trimmed)

	if strings.HasPrefix(low, "mysql://") || strings.HasPrefix(low, "mariadb://") {
		u, err := url.Parse(trimmed)
		if err != nil {
			return "", fmt.Errorf("storage: invalid mysql url: %w", err)
		}
		cfg := mysqldrv.NewConfig()
		cfg.Net = "tcp"
		host := u.Hostname()
		if host == "" {
			host = "127.0.0.1"
		}
		port := u.Port()
		if port == "" {
			port = "3306"
		}
		cfg.Addr = net.JoinHostPort(host, port)
		if u.User != nil {
			cfg.User = u.User.Username()
			if pass, hasPass := u.User.Password(); hasPass {
				cfg.Passwd = pass
			}
		}
		cfg.DBName = strings.TrimPrefix(u.Path, "/")
		cfg.ParseTime = true
		cfg.Params = map[string]string{
			"charset": "utf8mb4",
		}

		q := u.Query()
		for k, vals := range q {
			if len(vals) == 0 {
				continue
			}
			v := vals[0]
			switch strings.ToLower(k) {
			case "parsetime":
				cfg.ParseTime = strings.EqualFold(v, "true") || v == "1"
			case "tls":
				cfg.TLSConfig = v
			case "collation":
				cfg.Collation = v
			default:
				cfg.Params[k] = v
			}
		}
		if cfg.Collation == "" {
			cfg.Collation = "utf8mb4_unicode_ci"
		}
		return cfg.FormatDSN(), nil
	}

	// Native go-sql-driver/mysql DSN: parse & ensure safe defaults.
	cfg, err := mysqldrv.ParseDSN(trimmed)
	if err == nil {
		cfg.ParseTime = true
		if cfg.Collation == "" {
			cfg.Collation = "utf8mb4_unicode_ci"
		}
		return cfg.FormatDSN(), nil
	}
	return trimmed, nil
}

// RedactDSN masks embedded database credentials before logging or returning status via HTTP.
func RedactDSN(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	low := strings.ToLower(trimmed)
	if strings.HasPrefix(low, "postgres://") || strings.HasPrefix(low, "postgresql://") ||
		strings.HasPrefix(low, "mysql://") || strings.HasPrefix(low, "mariadb://") {
		if u, err := url.Parse(trimmed); err == nil && u.User != nil {
			if _, hasPass := u.User.Password(); hasPass {
				u.User = url.UserPassword(u.User.Username(), "****")
				return u.String()
			}
			return u.String()
		}
	}
	if cfg, err := mysqldrv.ParseDSN(trimmed); err == nil && cfg.Addr != "" {
		if cfg.Passwd != "" {
			cfg.Passwd = "****"
		}
		return cfg.FormatDSN()
	}
	return trimmed
}

// rebindQuery translates positional `?` placeholders to `$1, $2, ...` for PostgreSQL,
// ignoring `?` inside single-quoted SQL string literals.
func rebindQuery(d Dialect, query string) string {
	if d != DialectPostgres || !strings.ContainsRune(query, '?') {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 16)
	idx := 1
	inSingle := false
	for i := 0; i < len(query); i++ {
		ch := query[i]
		if ch == '\'' {
			b.WriteByte(ch)
			if inSingle && i+1 < len(query) && query[i+1] == '\'' {
				b.WriteByte('\'')
				i++
				continue
			}
			inSingle = !inSingle
			continue
		}
		if ch == '?' && !inSingle {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(idx))
			idx++
			continue
		}
		b.WriteByte(ch)
	}
	return b.String()
}

type sqlExecer interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func execSQL(ctx context.Context, d Dialect, ex sqlExecer, query string, args ...any) (sql.Result, error) {
	return ex.ExecContext(ctx, rebindQuery(d, query), args...)
}

func querySQL(ctx context.Context, d Dialect, ex sqlExecer, query string, args ...any) (*sql.Rows, error) {
	return ex.QueryContext(ctx, rebindQuery(d, query), args...)
}

func queryRowSQL(ctx context.Context, d Dialect, ex sqlExecer, query string, args ...any) *sql.Row {
	return ex.QueryRowContext(ctx, rebindQuery(d, query), args...)
}
