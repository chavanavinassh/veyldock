// Package backup creates, lists, downloads, and schedules compressed (.tar.gz)
// snapshots of VeylDock's database state across SQLite, PostgreSQL, and MySQL.
package backup

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dml-labs/veyldock/internal/config"
	"github.com/dml-labs/veyldock/internal/objstore"
	"github.com/dml-labs/veyldock/internal/storage"
)

// Settings controls automated scheduled backups.
type Settings struct {
	Schedule  string `json:"schedule"` // "off" | "hourly" | "daily" | "weekly"
	KeepLast  int    `json:"keepLast"`
	UploadS3  bool   `json:"uploadS3"`
	LastRunAt string `json:"lastRunAt,omitempty"`
}

// Info describes a backup archive file stored in BackupDir.
type Info struct {
	Filename  string    `json:"filename"`
	SizeBytes int64     `json:"sizeBytes"`
	CreatedAt time.Time `json:"createdAt"`
	Driver    string    `json:"driver"`
	S3Key     string    `json:"s3Key,omitempty"`
}

// Manager runs manual and scheduled backups cleanly without external CLI tools.
type Manager struct {
	mu       sync.RWMutex
	dir      string
	settings Settings
	db       *storage.DB
	s3       *objstore.Client
}

// NewManager initializes a Backup Manager from Config and persisted settings.
func NewManager(ctx context.Context, cfg *config.Config, db *storage.DB, s3 *objstore.Client) *Manager {
	dir := strings.TrimSpace(cfg.BackupDir)
	if dir == "" {
		dir = "./data/backups"
	}
	s := Settings{
		Schedule: normalizeSchedule(cfg.BackupSchedule),
		KeepLast: cfg.BackupKeepLast,
		UploadS3: cfg.BackupUploadS3,
	}
	if s.KeepLast <= 0 {
		s.KeepLast = 7
	}
	if db != nil && db.Settings != nil {
		if raw, ok, err := db.Settings.Get(ctx, storage.KeyBackupSettings); err == nil && ok && raw != "" {
			var persisted Settings
			if json.Unmarshal([]byte(raw), &persisted) == nil {
				s = normalizeSettings(persisted)
			}
		}
	}
	return &Manager{
		dir:      dir,
		settings: s,
		db:       db,
		s3:       s3,
	}
}

func (m *Manager) GetSettings() Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings
}

func (m *Manager) UpdateSettings(ctx context.Context, next Settings) (Settings, error) {
	m.mu.Lock()
	norm := normalizeSettings(next)
	norm.LastRunAt = m.settings.LastRunAt
	m.settings = norm
	m.mu.Unlock()

	if m.db != nil && m.db.Settings != nil {
		raw, _ := json.Marshal(norm)
		if err := m.db.Settings.Set(ctx, storage.KeyBackupSettings, string(raw)); err != nil {
			return m.GetSettings(), err
		}
	}
	return m.GetSettings(), nil
}

// StartScheduler periodically evaluates backup cadence until ctx is cancelled.
func (m *Manager) StartScheduler(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(15 * time.Minute)
		defer ticker.Stop()

		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.maybeRunScheduled(ctx)
			}
		}
	}()
}

func (m *Manager) maybeRunScheduled(ctx context.Context) {
	st := m.GetSettings()
	var interval time.Duration
	switch st.Schedule {
	case "hourly":
		interval = time.Hour
	case "daily":
		interval = 24 * time.Hour
	case "weekly":
		interval = 7 * 24 * time.Hour
	default:
		return
	}
	if st.LastRunAt != "" {
		if last, err := time.Parse(time.RFC3339, st.LastRunAt); err == nil {
			if time.Since(last) < interval {
				return
			}
		}
	}
	if info, err := m.RunNow(ctx); err != nil {
		slog.Warn("backup: scheduled run failed", "error", err)
	} else {
		slog.Info("backup: scheduled snapshot complete", "file", info.Filename, "bytes", info.SizeBytes)
	}
}

// RunNow creates a compressed .tar.gz backup archive in m.dir and prunes old archives.
func (m *Manager) RunNow(ctx context.Context) (*Info, error) {
	if err := os.MkdirAll(m.dir, 0o750); err != nil {
		return nil, fmt.Errorf("create backup dir: %w", err)
	}
	now := time.Now().UTC()
	filename := fmt.Sprintf("veyldock-backup-%s.tar.gz", now.Format("20060102-150405"))
	outPath := filepath.Join(m.dir, filename)

	driver := "sqlite"
	if m.db != nil {
		driver = string(m.db.Dialect())
	}

	var entries []tarEntry
	manifest, _ := json.MarshalIndent(map[string]any{
		"app":       "VeylDock",
		"driver":    driver,
		"createdAt": now.Format(time.RFC3339),
	}, "", "  ")
	entries = append(entries, tarEntry{name: "manifest.json", data: manifest})

	if driver == string(storage.DialectSQLite) && m.db != nil && m.db.SQLDB() != nil &&
		m.db.DBPath() != ":memory:" && !strings.HasPrefix(m.db.DBPath(), "file:") {
		tmpDB := filepath.Join(m.dir, fmt.Sprintf(".snap-%d.db", now.UnixNano()))
		escaped := strings.ReplaceAll(tmpDB, "'", "''")
		if _, err := m.db.SQLDB().ExecContext(ctx, fmt.Sprintf("VACUUM INTO '%s'", escaped)); err == nil {
			if dbBytes, rErr := os.ReadFile(tmpDB); rErr == nil {
				entries = append(entries, tarEntry{name: "veyldock.db", data: dbBytes})
			}
			_ = os.Remove(tmpDB)
		}
	}
	// If non-SQLite (or :memory:), export structured JSON snapshot of all core tables.
	if len(entries) == 1 && m.db != nil && m.db.SQLDB() != nil {
		snapBytes, err := exportJSONSnapshot(ctx, m.db)
		if err != nil {
			return nil, fmt.Errorf("export DB snapshot: %w", err)
		}
		entries = append(entries, tarEntry{name: "database-snapshot.json", data: snapBytes})
	}

	if err := writeTarGz(outPath, entries); err != nil {
		return nil, err
	}

	stat, err := os.Stat(outPath)
	if err != nil {
		return nil, err
	}

	info := &Info{
		Filename:  filename,
		SizeBytes: stat.Size(),
		CreatedAt: now,
		Driver:    driver,
	}

	st := m.GetSettings()
	if st.UploadS3 && m.s3 != nil && m.s3.Enabled() {
		if rawArchive, err := os.ReadFile(outPath); err == nil {
			s3Key := "backups/" + filename
			if err := m.s3.PutObject(ctx, s3Key, "application/gzip", rawArchive); err == nil {
				info.S3Key = s3Key
			} else {
				slog.Warn("backup: S3 upload failed", "key", s3Key, "error", err)
			}
		}
	}

	m.mu.Lock()
	m.settings.LastRunAt = now.Format(time.RFC3339)
	updated := m.settings
	m.mu.Unlock()
	if m.db != nil && m.db.Settings != nil {
		if b, err := json.Marshal(updated); err == nil {
			_ = m.db.Settings.Set(ctx, storage.KeyBackupSettings, string(b))
		}
	}

	m.pruneOld(st.KeepLast)
	return info, nil
}

// List returns available local backup archives sorted newest-first.
func (m *Manager) List() ([]Info, error) {
	entries, err := os.ReadDir(m.dir)
	if errors.Is(err, os.ErrNotExist) {
		return []Info{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]Info, 0)
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".tar.gz") {
			continue
		}
		if st, err := e.Info(); err == nil {
			out = append(out, Info{
				Filename:  e.Name(),
				SizeBytes: st.Size(),
				CreatedAt: st.ModTime().UTC(),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// ResolvePath safely resolves a backup filename inside m.dir against path traversal.
func (m *Manager) ResolvePath(filename string) (string, error) {
	base := filepath.Base(strings.TrimSpace(filename))
	if base == "" || base == "." || !strings.HasSuffix(base, ".tar.gz") {
		return "", errors.New("invalid backup filename")
	}
	p := filepath.Join(m.dir, base)
	if _, err := os.Stat(p); err != nil {
		return "", err
	}
	return p, nil
}

// Delete removes a backup archive by filename.
func (m *Manager) Delete(filename string) error {
	p, err := m.ResolvePath(filename)
	if err != nil {
		return err
	}
	return os.Remove(p)
}

func (m *Manager) pruneOld(keepLast int) {
	if keepLast <= 0 {
		return
	}
	list, err := m.List()
	if err != nil || len(list) <= keepLast {
		return
	}
	for _, item := range list[keepLast:] {
		_ = os.Remove(filepath.Join(m.dir, item.Filename))
	}
}

type tarEntry struct {
	name string
	data []byte
}

func writeTarGz(path string, entries []tarEntry) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()

	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	now := time.Now().UTC()

	for _, e := range entries {
		hdr := &tar.Header{
			Name:    e.name,
			Mode:    0o600,
			Size:    int64(len(e.data)),
			ModTime: now,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return err
		}
		if _, err := tw.Write(e.data); err != nil {
			_ = tw.Close()
			_ = gz.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		_ = gz.Close()
		return err
	}
	return gz.Close()
}

func exportJSONSnapshot(ctx context.Context, db *storage.DB) ([]byte, error) {
	tables := []string{
		"users", "domains", "mailboxes", "mailbox_members",
		"forwarding_rules", "blocked_senders", "email_rules",
	}
	snapshot := make(map[string]any)
	sqldb := db.SQLDB()
	for _, tbl := range tables {
		rows, err := sqldb.QueryContext(ctx, "SELECT * FROM "+tbl)
		if err != nil {
			continue
		}
		cols, _ := rows.Columns()
		var items []map[string]any
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if rows.Scan(ptrs...) != nil {
				continue
			}
			rowMap := make(map[string]any, len(cols))
			for i, col := range cols {
				if b, ok := vals[i].([]byte); ok {
					rowMap[col] = string(b)
				} else {
					rowMap[col] = vals[i]
				}
			}
			items = append(items, rowMap)
		}
		rows.Close()
		snapshot[tbl] = items
	}
	return json.MarshalIndent(snapshot, "", "  ")
}

func normalizeSchedule(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "hourly", "daily", "weekly":
		return strings.ToLower(strings.TrimSpace(v))
	default:
		return "off"
	}
}

func normalizeSettings(s Settings) Settings {
	s.Schedule = normalizeSchedule(s.Schedule)
	if s.KeepLast <= 0 {
		s.KeepLast = 7
	}
	return s
}
