package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/dml-labs/veyldock/internal/domain"
)

// QueueStore implements domain.QueueRepository for persistent outbound retry & bounce delivery.
type QueueStore struct {
	db      *sql.DB
	dialect Dialect
	keys    *keyBox
}

func (s *QueueStore) Enqueue(ctx context.Context, job *domain.OutboundJob) error {
	if job == nil {
		return nil
	}
	if job.ID == "" {
		job.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	if job.CreatedAt.IsZero() {
		job.CreatedAt = now
	}
	if job.UpdatedAt.IsZero() {
		job.UpdatedAt = now
	}
	if job.NextRunAt.IsZero() {
		job.NextRunAt = now
	}
	if job.Status == "" {
		job.Status = domain.JobStatusPending
	}
	if job.MaxAttempts <= 0 {
		job.MaxAttempts = 5
	}
	if job.DeliveryMode == "" {
		job.DeliveryMode = domain.DeliveryModeRelay
	}
	rcptsBytes, _ := json.Marshal(job.Recipients)
	if len(rcptsBytes) == 0 {
		rcptsBytes = []byte("[]")
	}

	rawMIME := job.RawMIME
	if rawMIME != "" && s.keys != nil {
		if sealed, err := s.keys.seal(rawMIME); err == nil {
			rawMIME = sealed
		}
	}
	payload := job.PayloadJSON
	if payload == "" {
		payload = "{}"
	} else if s.keys != nil {
		if sealed, err := s.keys.seal(payload); err == nil {
			payload = sealed
		}
	}

	const q = `INSERT INTO outbound_queue
		(id, kind, user_id, mailbox_id, from_addr, envelope_from, recipients_json, subject,
		 raw_mime, payload_json, relay_owner_key, delivery_mode, channel_id, email_id,
		 status, attempts, max_attempts, last_error, next_run_unix, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		job.ID, job.Kind, job.UserID, job.MailboxID, job.FromAddr, job.EnvelopeFrom,
		string(rcptsBytes), job.Subject, rawMIME, payload, job.RelayOwnerKey,
		job.DeliveryMode, job.ChannelID, job.EmailID, job.Status, job.Attempts, job.MaxAttempts,
		job.LastError, job.NextRunAt.UnixMilli(),
		job.CreatedAt.UTC().Format(time.RFC3339Nano),
		job.UpdatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (s *QueueStore) ClaimDue(ctx context.Context, now time.Time, limit int) ([]*domain.OutboundJob, error) {
	if limit <= 0 {
		limit = 20
	}
	// Reset stale "processing" rows older than 5 minutes so crashes recover automatically.
	staleBefore := now.Add(-5 * time.Minute).UTC().Format(time.RFC3339Nano)
	_, _ = execSQL(ctx, s.dialect, s.db,
		`UPDATE outbound_queue SET status = ? WHERE status = ? AND updated_at < ?`,
		domain.JobStatusPending, domain.JobStatusProcessing, staleBefore,
	)

	q := fmt.Sprintf(`SELECT id, kind, user_id, mailbox_id, from_addr, envelope_from, recipients_json,
                             subject, raw_mime, payload_json, relay_owner_key, delivery_mode, channel_id, email_id,
                             status, attempts, max_attempts, last_error, next_run_unix, created_at, updated_at
                      FROM outbound_queue
                      WHERE status = ? AND next_run_unix <= ?
                      ORDER BY next_run_unix ASC
                      LIMIT %d`, limit)
	rows, err := querySQL(ctx, s.dialect, s.db, q, domain.JobStatusPending, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var jobs []*domain.OutboundJob
	for rows.Next() {
		j, err := s.scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	nowStr := now.UTC().Format(time.RFC3339Nano)
	claimed := make([]*domain.OutboundJob, 0, len(jobs))
	for _, j := range jobs {
		res, err := execSQL(ctx, s.dialect, s.db,
			`UPDATE outbound_queue SET status = ?, updated_at = ? WHERE id = ? AND status = ?`,
			domain.JobStatusProcessing, nowStr, j.ID, domain.JobStatusPending,
		)
		if err != nil {
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 {
			j.Status = domain.JobStatusProcessing
			claimed = append(claimed, j)
		}
	}
	return claimed, nil
}

func (s *QueueStore) MarkSent(ctx context.Context, id string) error {
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	// Clear large encrypted MIME payload after successful delivery to preserve storage.
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE outbound_queue SET status = ?, raw_mime = '', payload_json = '{}', last_error = '', updated_at = ? WHERE id = ?`,
		domain.JobStatusSent, nowStr, id,
	)
	return err
}

func (s *QueueStore) MarkRetry(ctx context.Context, id, errMsg string, attempts int, nextRunAt time.Time) error {
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE outbound_queue SET status = ?, last_error = ?, attempts = ?, next_run_unix = ?, updated_at = ? WHERE id = ?`,
		domain.JobStatusPending, truncateErr(errMsg), attempts, nextRunAt.UnixMilli(), nowStr, id,
	)
	return err
}

func (s *QueueStore) MarkFailed(ctx context.Context, id, errMsg string, attempts int) error {
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE outbound_queue SET status = ?, last_error = ?, attempts = ?, updated_at = ? WHERE id = ?`,
		domain.JobStatusFailed, truncateErr(errMsg), attempts, nowStr, id,
	)
	return err
}

func (s *QueueStore) RetryNow(ctx context.Context, id string) error {
	now := time.Now().UTC()
	_, err := execSQL(ctx, s.dialect, s.db,
		`UPDATE outbound_queue SET status = ?, next_run_unix = ?, updated_at = ? WHERE id = ?`,
		domain.JobStatusPending, now.UnixMilli(), now.Format(time.RFC3339Nano), id,
	)
	return err
}

func (s *QueueStore) Delete(ctx context.Context, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM outbound_queue WHERE id = ?`, id)
	return err
}

func (s *QueueStore) List(ctx context.Context, status string, limit, offset int) ([]*domain.OutboundJob, int64, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	where := ""
	var args []any
	if st := strings.ToLower(strings.TrimSpace(status)); st != "" && st != "all" {
		where = "WHERE status = ?"
		args = append(args, st)
	}

	var total int64
	if err := queryRowSQL(ctx, s.dialect, s.db, `SELECT COUNT(*) FROM outbound_queue `+where, args...).Scan(&total); err != nil {
		return nil, 0, err
	}

	q := fmt.Sprintf(`SELECT id, kind, user_id, mailbox_id, from_addr, envelope_from, recipients_json,
                             subject, '', '{}', relay_owner_key, delivery_mode, channel_id, email_id,
                             status, attempts, max_attempts, last_error, next_run_unix, created_at, updated_at
                      FROM outbound_queue %s ORDER BY created_at DESC LIMIT %d OFFSET %d`, where, limit, offset)
	rows, err := querySQL(ctx, s.dialect, s.db, q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var list []*domain.OutboundJob
	for rows.Next() {
		j, err := s.scanJob(rows)
		if err != nil {
			return nil, 0, err
		}
		list = append(list, j)
	}
	return list, total, rows.Err()
}

func (s *QueueStore) Stats(ctx context.Context) (*domain.OutboundQueueStats, error) {
	rows, err := querySQL(ctx, s.dialect, s.db, `SELECT status, COUNT(*) FROM outbound_queue GROUP BY status`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	st := &domain.OutboundQueueStats{}
	for rows.Next() {
		var status string
		var cnt int64
		if err := rows.Scan(&status, &cnt); err != nil {
			continue
		}
		switch status {
		case domain.JobStatusPending:
			st.Pending = cnt
		case domain.JobStatusProcessing:
			st.Processing = cnt
		case domain.JobStatusSent:
			st.Sent = cnt
		case domain.JobStatusFailed:
			st.Failed = cnt
		}
	}
	return st, rows.Err()
}

func (s *QueueStore) PruneCompleted(ctx context.Context, olderThan time.Duration) (int64, error) {
	cutoff := time.Now().UTC().Add(-olderThan).Format(time.RFC3339Nano)
	res, err := execSQL(ctx, s.dialect, s.db,
		`DELETE FROM outbound_queue WHERE status IN (?, ?) AND updated_at < ?`,
		domain.JobStatusSent, domain.JobStatusFailed, cutoff,
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func (s *QueueStore) scanJob(sc mailboxScanner) (*domain.OutboundJob, error) {
	var (
		j                          domain.OutboundJob
		rcptsJSON, rawEnc, payEnc  string
		nextRunUnix                int64
		createdStr, updatedStr     string
	)
	err := sc.Scan(
		&j.ID, &j.Kind, &j.UserID, &j.MailboxID, &j.FromAddr, &j.EnvelopeFrom, &rcptsJSON,
		&j.Subject, &rawEnc, &payEnc, &j.RelayOwnerKey, &j.DeliveryMode, &j.ChannelID, &j.EmailID,
		&j.Status, &j.Attempts, &j.MaxAttempts, &j.LastError, &nextRunUnix, &createdStr, &updatedStr,
	)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(rcptsJSON), &j.Recipients)
	if rawEnc != "" {
		if strings.HasPrefix(rawEnc, "v1:") && s.keys != nil {
			if plain, err := s.keys.unseal(rawEnc); err == nil {
				j.RawMIME = plain
			}
		} else {
			j.RawMIME = rawEnc
		}
	}
	if payEnc != "" {
		if strings.HasPrefix(payEnc, "v1:") && s.keys != nil {
			if plain, err := s.keys.unseal(payEnc); err == nil {
				j.PayloadJSON = plain
			}
		} else {
			j.PayloadJSON = payEnc
		}
	}
	if nextRunUnix > 0 {
		j.NextRunAt = time.UnixMilli(nextRunUnix).UTC()
	}
	j.CreatedAt, _ = parseTimestamp(createdStr)
	j.UpdatedAt, _ = parseTimestamp(updatedStr)
	return &j, nil
}

func truncateErr(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 800 {
		return s[:797] + "..."
	}
	return s
}
