package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/mail"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/dml-labs/veyldock/internal/domain"
)

// AttachmentObjectStore defines optional external object-storage offloading (S3 / MinIO / R2).
type AttachmentObjectStore interface {
	Enabled() bool
	PutAttachment(ctx context.Context, emailID, attachmentID, filename, contentType string, data []byte) (string, error)
	GetAttachment(ctx context.Context, key string) ([]byte, error)
	DeleteAttachment(ctx context.Context, key string) error
}

// EmailStore implements domain.EmailRepository across SQLite, PostgreSQL, and MySQL.
type EmailStore struct {
	db       *sql.DB
	dialect  Dialect
	uidMu    sync.Mutex
	objStore AttachmentObjectStore
}

// SetObjectStore configures optional S3/MinIO/R2 attachment offloading.
func (s *EmailStore) SetObjectStore(store AttachmentObjectStore) {
	s.objStore = store
}

const (
	emailColumns     = `id, mailbox_id, from_addr, to_addr, subject, body_text, body_html, headers, size, is_read, is_starred, is_archived, is_trashed, COALESCE(is_sent, 0), trashed_at, COALESCE(tags, '[]'), COALESCE(message_id, ''), COALESCE(thread_id, ''), COALESCE(imap_uid, 0), auto_delete_at, received_at`
	emailJoinColumns = `e.id, e.mailbox_id, e.from_addr, e.to_addr, e.subject, e.body_text, e.body_html, e.headers, e.size, e.is_read, e.is_starred, e.is_archived, e.is_trashed, COALESCE(e.is_sent, 0), e.trashed_at, COALESCE(e.tags, '[]'), COALESCE(e.message_id, ''), COALESCE(e.thread_id, ''), COALESCE(e.imap_uid, 0), e.auto_delete_at, e.received_at, COALESCE(m.label, '')`
)

func (s *EmailStore) Save(ctx context.Context, e *domain.Email) error {
	hdrs, _ := json.Marshal(e.Headers)
	e.MessageID = normalizeMsgID(findHeaderCI(e.Headers, "Message-ID"))
	if e.ThreadID == "" {
		e.ThreadID = s.resolveThreadID(ctx, e)
	}
	if e.IMAPUID == 0 {
		s.uidMu.Lock()
		defer s.uidMu.Unlock()
		var maxUID int64
		if err := queryRowSQL(ctx, s.dialect, s.db, `SELECT COALESCE(MAX(imap_uid), 0) FROM emails`).Scan(&maxUID); err == nil {
			e.IMAPUID = uint32(maxUID + 1)
		} else {
			e.IMAPUID = 1
		}
	}
	tags := normalizeTags(e.Tags)
	tagsJSON, _ := json.Marshal(tags)

	var trashedMs, autoDelMs int64
	if e.IsTrashed {
		if e.TrashedAt != nil && !e.TrashedAt.IsZero() {
			trashedMs = e.TrashedAt.UTC().UnixMilli()
		} else {
			now := time.Now().UTC()
			e.TrashedAt = &now
			trashedMs = now.UnixMilli()
		}
	}
	if e.AutoDeleteAt != nil && !e.AutoDeleteAt.IsZero() {
		autoDelMs = e.AutoDeleteAt.UTC().UnixMilli()
	}

	const q = `INSERT INTO emails
               (id, mailbox_id, from_addr, to_addr, subject, body_text, body_html, headers, size, is_read, is_starred, is_archived, is_trashed, is_sent, trashed_at, tags, message_id, thread_id, imap_uid, auto_delete_at, received_at)
               VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		e.ID, e.MailboxID, e.From, e.To, e.Subject,
		e.BodyText, e.BodyHTML, string(hdrs), e.Size,
		boolToInt(e.IsRead), boolToInt(e.IsStarred), boolToInt(e.IsArchived),
		boolToInt(e.IsTrashed), boolToInt(e.IsSent), trashedMs, string(tagsJSON), e.MessageID, e.ThreadID, int64(e.IMAPUID), autoDelMs,
		e.ReceivedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}

func (s *EmailStore) resolveThreadID(ctx context.Context, e *domain.Email) string {
	refs := collectThreadRefs(e.Headers)
	if len(refs) > 0 {
		placeholders, args := makeInClause(refs)
		qArgs := append([]any{e.MailboxID}, args...)
		qArgs = append(qArgs, args...)
		q := `SELECT thread_id FROM emails
              WHERE mailbox_id = ? AND (message_id IN (` + placeholders + `) OR thread_id IN (` + placeholders + `))
              ORDER BY received_at ASC LIMIT 1`
		var tid string
		if err := queryRowSQL(ctx, s.dialect, s.db, q, qArgs...).Scan(&tid); err == nil && tid != "" {
			return tid
		}
		return refs[0]
	}
	if e.MessageID != "" {
		return e.MessageID
	}
	return e.ID
}

func (s *EmailStore) ListByMailbox(ctx context.Context, mailboxID string, limit, offset int) ([]*domain.Email, error) {
	q := `SELECT ` + emailColumns + ` FROM emails WHERE mailbox_id = ? ORDER BY received_at DESC LIMIT ? OFFSET ?`
	rows, err := querySQL(ctx, s.dialect, s.db, q, mailboxID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("email list: %w", err)
	}
	defer rows.Close()
	emails, err := scanEmails(rows)
	if err != nil {
		return nil, err
	}
	s.attachBatch(ctx, emails)
	return emails, nil
}

// ListByUser returns emails across all non-expired mailboxes owned by userID, newest first,
// populating MailboxLabel on each returned email.
func (s *EmailStore) ListByUser(ctx context.Context, userID string, limit, offset int) ([]*domain.Email, error) {
	emails, _, err := s.SearchByUser(ctx, userID, domain.EmailSearchFilter{
		Archived: "all",
		Limit:    limit,
		Offset:   offset,
	})
	return emails, err
}

// SearchByUser performs filtered global search across all active mailboxes owned by userID.
func (s *EmailStore) SearchByUser(ctx context.Context, userID string, filter domain.EmailSearchFilter) ([]*domain.Email, int64, error) {
	nowMs := time.Now().UTC().UnixMilli()
	where := []string{
		`(m.user_id = ? OR EXISTS (SELECT 1 FROM mailbox_members mm WHERE mm.mailbox_id = m.id AND mm.user_id = ?))`,
		`(m.is_permanent = 1 OR m.expires_at_unix >= ?)`,
	}
	args := []any{userID, userID, nowMs}

	switch strings.ToLower(strings.TrimSpace(filter.Trashed)) {
	case "true":
		where = append(where, `e.is_trashed = 1`)
	case "all":
		// include trashed & active
	default:
		where = append(where, `e.is_trashed = 0`)
	}
	switch strings.ToLower(strings.TrimSpace(filter.Archived)) {
	case "true":
		where = append(where, `e.is_archived = 1`)
	case "false":
		where = append(where, `e.is_archived = 0`)
	}
	switch strings.ToLower(strings.TrimSpace(filter.Sent)) {
	case "true":
		where = append(where, `COALESCE(e.is_sent, 0) = 1`)
	case "false":
		where = append(where, `COALESCE(e.is_sent, 0) = 0`)
	}
	if tag := strings.TrimSpace(filter.Tag); tag != "" {
		switch s.dialect {
		case DialectPostgres:
			where = append(where, `EXISTS (SELECT 1 FROM jsonb_array_elements_text(CASE WHEN COALESCE(NULLIF(e.tags, ''), '[]') ~ '^\s*\[' THEN e.tags::jsonb ELSE '[]'::jsonb END) AS t(val) WHERE LOWER(t.val) = LOWER(?))`)
		case DialectMySQL:
			where = append(where, `JSON_SEARCH(LOWER(CASE WHEN e.tags LIKE '[%' THEN e.tags ELSE '[]' END), 'one', LOWER(?)) IS NOT NULL`)
		default:
			where = append(where, `EXISTS (SELECT 1 FROM json_each(COALESCE(e.tags, '[]')) WHERE LOWER(value) = LOWER(?))`)
		}
		args = append(args, tag)
	}
	if filter.Starred != nil {
		where = append(where, `e.is_starred = ?`)
		args = append(args, boolToInt(*filter.Starred))
	}
	if filter.IsRead != nil {
		where = append(where, `e.is_read = ?`)
		args = append(args, boolToInt(*filter.IsRead))
	}
	if filter.HasAttachments {
		where = append(where, `EXISTS (SELECT 1 FROM attachments a WHERE a.email_id = e.id)`)
	}
	if addr := strings.ToLower(strings.TrimSpace(filter.MailboxAddress)); addr != "" {
		where = append(where, `m.address = ?`)
		args = append(args, addr)
	}
	if qStr := strings.ToLower(strings.TrimSpace(filter.Query)); qStr != "" {
		pat := "%" + escapeLike(qStr) + "%"
		switch s.dialect {
		case DialectPostgres:
			where = append(where, `(
				to_tsvector('simple', COALESCE(e.subject, '') || ' ' || COALESCE(e.from_addr, '') || ' ' || COALESCE(e.to_addr, '') || ' ' || COALESCE(e.body_text, '')) @@ websearch_to_tsquery('simple', ?) OR
				e.subject ILIKE ? ESCAPE '!' OR
				e.from_addr ILIKE ? ESCAPE '!' OR
				e.to_addr ILIKE ? ESCAPE '!' OR
				e.body_text ILIKE ? ESCAPE '!' OR
				COALESCE(m.label, '') ILIKE ? ESCAPE '!' OR
				COALESCE(e.tags, '[]') ILIKE ? ESCAPE '!' OR
				EXISTS (SELECT 1 FROM attachments a WHERE a.email_id = e.id AND a.filename ILIKE ? ESCAPE '!')
			)`)
			args = append(args, qStr, pat, pat, pat, pat, pat, pat, pat)
		case DialectMySQL:
			where = append(where, `(
				LOWER(e.subject) LIKE ? ESCAPE '!' OR
				LOWER(e.from_addr) LIKE ? ESCAPE '!' OR
				LOWER(e.to_addr) LIKE ? ESCAPE '!' OR
				LOWER(e.body_text) LIKE ? ESCAPE '!' OR
				LOWER(COALESCE(m.label, '')) LIKE ? ESCAPE '!' OR
				LOWER(COALESCE(e.tags, '[]')) LIKE ? ESCAPE '!' OR
				EXISTS (SELECT 1 FROM attachments a WHERE a.email_id = e.id AND LOWER(a.filename) LIKE ? ESCAPE '!')
			)`)
			args = append(args, pat, pat, pat, pat, pat, pat, pat)
		default:
			ftsQuery := buildFTS5Query(qStr)
			if ftsQuery != "" {
				where = append(where, `(
					e.id IN (SELECT email_id FROM emails_fts WHERE emails_fts MATCH ?) OR
					LOWER(COALESCE(m.label, '')) LIKE ? ESCAPE '!' OR
					EXISTS (SELECT 1 FROM json_each(COALESCE(e.tags, '[]')) WHERE LOWER(value) LIKE ? ESCAPE '!') OR
					EXISTS (SELECT 1 FROM attachments a WHERE a.email_id = e.id AND LOWER(a.filename) LIKE ? ESCAPE '!')
				)`)
				args = append(args, ftsQuery, pat, pat, pat)
			} else {
				where = append(where, `(
					LOWER(e.subject) LIKE ? ESCAPE '!' OR
					LOWER(e.from_addr) LIKE ? ESCAPE '!' OR
					LOWER(e.to_addr) LIKE ? ESCAPE '!' OR
					LOWER(e.body_text) LIKE ? ESCAPE '!' OR
					LOWER(COALESCE(m.label, '')) LIKE ? ESCAPE '!' OR
					EXISTS (SELECT 1 FROM attachments a WHERE a.email_id = e.id AND LOWER(a.filename) LIKE ? ESCAPE '!')
				)`)
				args = append(args, pat, pat, pat, pat, pat, pat)
			}
		}
	}

	fromWhere := `FROM emails e INNER JOIN mailboxes m ON m.id = e.mailbox_id WHERE ` + strings.Join(where, " AND ")

	var total int64
	if err := queryRowSQL(ctx, s.dialect, s.db, `SELECT COUNT(*) `+fromWhere, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("email search count: %w", err)
	}

	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}

	q := `SELECT ` + emailJoinColumns + ` ` + fromWhere + ` ORDER BY e.received_at DESC LIMIT ? OFFSET ?`
	queryArgs := append(append([]any(nil), args...), limit, offset)
	rows, err := querySQL(ctx, s.dialect, s.db, q, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("email search: %w", err)
	}
	defer rows.Close()

	emails, err := scanJoinedEmails(rows)
	if err != nil {
		return nil, 0, err
	}
	s.attachBatch(ctx, emails)
	return emails, total, nil
}

// ListByIDsForUser resolves non-expired user-owned emails matching ids.
func (s *EmailStore) ListByIDsForUser(ctx context.Context, userID string, ids []string) ([]*domain.Email, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	nowMs := time.Now().UTC().UnixMilli()
	placeholders, idArgs := makeInClause(ids)
	q := `SELECT ` + emailJoinColumns + `
          FROM emails e
          INNER JOIN mailboxes m ON m.id = e.mailbox_id
          WHERE (m.user_id = ? OR EXISTS (SELECT 1 FROM mailbox_members mm WHERE mm.mailbox_id = m.id AND mm.user_id = ?))
            AND (m.is_permanent = 1 OR m.expires_at_unix >= ?)
            AND e.id IN (` + placeholders + `)`
	args := make([]any, 0, 3+len(idArgs))
	args = append(args, userID, userID, nowMs)
	args = append(args, idArgs...)
	rows, err := querySQL(ctx, s.dialect, s.db, q, args...)
	if err != nil {
		return nil, fmt.Errorf("email list by ids: %w", err)
	}
	defer rows.Close()
	return scanJoinedEmails(rows)
}

// CountByUser returns total emails across all non-expired mailboxes owned by userID.
func (s *EmailStore) CountByUser(ctx context.Context, userID string) (int64, error) {
	nowMs := time.Now().UTC().UnixMilli()
	var n int64
	err := queryRowSQL(ctx, s.dialect, s.db,
		`SELECT COUNT(*) FROM emails e
         INNER JOIN mailboxes m ON m.id = e.mailbox_id
         WHERE (m.user_id = ? OR EXISTS (SELECT 1 FROM mailbox_members mm WHERE mm.mailbox_id = m.id AND mm.user_id = ?))
           AND (m.is_permanent = 1 OR m.expires_at_unix >= ?)`,
		userID, userID, nowMs,
	).Scan(&n)
	return n, err
}

func (s *EmailStore) attachBatch(ctx context.Context, emails []*domain.Email) {
	if len(emails) == 0 {
		return
	}
	attMap, err := s.loadAttachmentsBatch(ctx, emails)
	if err == nil {
		for _, e := range emails {
			e.Attachments = attMap[e.ID]
		}
	}
}

func (s *EmailStore) FindByID(ctx context.Context, id string) (*domain.Email, error) {
	q := `SELECT ` + emailColumns + ` FROM emails WHERE id = ?`
	row := queryRowSQL(ctx, s.dialect, s.db, q, id)
	e, err := scanEmail(row)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	e.Attachments, _ = s.loadAttachments(ctx, e.ID)
	return e, nil
}

func (s *EmailStore) MarkRead(ctx context.Context, id string) error {
	_, err := execSQL(ctx, s.dialect, s.db, `UPDATE emails SET is_read = 1 WHERE id = ?`, id)
	return err
}

// UpdateFlags applies partial read/starred/archived flag updates to emails in mailboxID.
func (s *EmailStore) UpdateFlags(ctx context.Context, mailboxID string, ids []string, patch domain.EmailFlagsPatch) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	var set []string
	var args []any
	if patch.IsRead != nil {
		set = append(set, `is_read = ?`)
		args = append(args, boolToInt(*patch.IsRead))
	}
	if patch.IsStarred != nil {
		set = append(set, `is_starred = ?`)
		args = append(args, boolToInt(*patch.IsStarred))
	}
	if patch.IsArchived != nil {
		set = append(set, `is_archived = ?`)
		args = append(args, boolToInt(*patch.IsArchived))
	}
	if patch.IsTrashed != nil {
		set = append(set, `is_trashed = ?`)
		args = append(args, boolToInt(*patch.IsTrashed))
		if *patch.IsTrashed {
			set = append(set, `trashed_at = ?`)
			args = append(args, time.Now().UTC().UnixMilli())
		} else {
			set = append(set, `trashed_at = 0`)
		}
	}
	if patch.Tags != nil {
		tagsJSON, _ := json.Marshal(normalizeTags(patch.Tags))
		set = append(set, `tags = ?`)
		args = append(args, string(tagsJSON))
	}
	if len(set) > 0 {
		placeholders, idArgs := makeInClause(ids)
		q := `UPDATE emails SET ` + strings.Join(set, ", ") + ` WHERE mailbox_id = ? AND id IN (` + placeholders + `)`
		qArgs := append(append([]any(nil), args...), mailboxID)
		qArgs = append(qArgs, idArgs...)
		res, err := execSQL(ctx, s.dialect, s.db, q, qArgs...)
		if err != nil {
			return 0, err
		}
		if patch.AddTag == "" && patch.RemoveTag == "" {
			return res.RowsAffected()
		}
	}

	var tagUpdated int64
	if patch.AddTag != "" {
		n, err := s.UpdateEmailTag(ctx, mailboxID, ids, patch.AddTag, true)
		if err != nil {
			return 0, err
		}
		tagUpdated = n
	}
	if patch.RemoveTag != "" {
		n, err := s.UpdateEmailTag(ctx, mailboxID, ids, patch.RemoveTag, false)
		if err != nil {
			return 0, err
		}
		if n > tagUpdated {
			tagUpdated = n
		}
	}
	if len(set) > 0 && tagUpdated == 0 {
		return int64(len(ids)), nil
	}
	return tagUpdated, nil
}

// UpdateEmailTag adds or removes a tag cleanly from matching emails in mailboxID.
func (s *EmailStore) UpdateEmailTag(ctx context.Context, mailboxID string, ids []string, tag string, add bool) (int64, error) {
	tag = strings.TrimSpace(tag)
	if len(ids) == 0 || tag == "" {
		return 0, nil
	}
	placeholders, idArgs := makeInClause(ids)
	qArgs := append([]any{mailboxID}, idArgs...)
	rows, err := querySQL(ctx, s.dialect, s.db,
		`SELECT id, COALESCE(tags, '[]') FROM emails WHERE mailbox_id = ? AND id IN (`+placeholders+`)`,
		qArgs...,
	)
	if err != nil {
		return 0, err
	}
	type item struct {
		id   string
		tags []string
	}
	var pending []item
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err == nil {
			var tags []string
			_ = json.Unmarshal([]byte(raw), &tags)
			pending = append(pending, item{id: id, tags: tags})
		}
	}
	rows.Close()

	var count int64
	for _, it := range pending {
		var next []string
		if add {
			next = appendTagUnique(it.tags, tag)
		} else {
			next = removeTagCI(it.tags, tag)
		}
		raw, _ := json.Marshal(next)
		if _, err := execSQL(ctx, s.dialect, s.db, `UPDATE emails SET tags = ? WHERE id = ?`, string(raw), it.id); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func (s *EmailStore) Delete(ctx context.Context, id string) error {
	s.cleanupS3AttachmentsByWhere(ctx, `email_id = ?`, id)
	_, err := execSQL(ctx, s.dialect, s.db, `DELETE FROM emails WHERE id = ?`, id)
	return err
}

// DeleteMany deletes multiple emails scoped to mailboxID and returns deleted row count.
func (s *EmailStore) DeleteMany(ctx context.Context, mailboxID string, ids []string) (int64, error) {
	if len(ids) == 0 {
		return 0, nil
	}
	placeholders, idArgs := makeInClause(ids)
	s.cleanupS3AttachmentsByWhere(ctx, `email_id IN (SELECT id FROM emails WHERE mailbox_id = ? AND id IN (`+placeholders+`))`, append([]any{mailboxID}, idArgs...)...)
	q := `DELETE FROM emails WHERE mailbox_id = ? AND id IN (` + placeholders + `)`
	args := make([]any, 0, 1+len(idArgs))
	args = append(args, mailboxID)
	args = append(args, idArgs...)
	res, err := execSQL(ctx, s.dialect, s.db, q, args...)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func (s *EmailStore) CountByMailbox(ctx context.Context, mailboxID string) (int64, error) {
	var n int64
	err := queryRowSQL(ctx, s.dialect, s.db,
		`SELECT COUNT(*) FROM emails WHERE mailbox_id = ?`, mailboxID,
	).Scan(&n)
	return n, err
}

// SaveAttachment stores binary attachment data (in SQL or optional S3/MinIO/R2 object store) and returns metadata.
func (s *EmailStore) SaveAttachment(ctx context.Context, emailID string, input *domain.AttachmentInput) (*domain.Attachment, error) {
	id := uuid.NewString()
	backend := "sql"
	storageKey := ""
	sqlData := input.Data
	if sqlData == nil {
		sqlData = []byte{}
	}

	if s.objStore != nil && s.objStore.Enabled() && len(input.Data) > 0 {
		if key, err := s.objStore.PutAttachment(ctx, emailID, id, input.Filename, input.ContentType, input.Data); err == nil && key != "" {
			backend = "s3"
			storageKey = key
			sqlData = []byte{}
		}
	}

	const q = `INSERT INTO attachments (id, email_id, filename, content_type, size, content_id, is_inline, storage_backend, storage_key, data)
               VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`
	_, err := execSQL(ctx, s.dialect, s.db, q,
		id, emailID, input.Filename, input.ContentType, int64(len(input.Data)),
		input.ContentID, boolToInt(input.IsInline), backend, storageKey, sqlData,
	)
	if err != nil {
		if backend == "s3" && storageKey != "" && s.objStore != nil {
			_ = s.objStore.DeleteAttachment(ctx, storageKey)
		}
		return nil, fmt.Errorf("save attachment: %w", err)
	}
	return &domain.Attachment{
		ID:             id,
		EmailID:        emailID,
		Filename:       input.Filename,
		ContentType:    input.ContentType,
		Size:           int64(len(input.Data)),
		ContentID:      input.ContentID,
		IsInline:       input.IsInline,
		StorageBackend: backend,
		StorageKey:     storageKey,
	}, nil
}

// GetAttachment retrieves attachment metadata AND binary data (resolving S3 objects when offloaded).
func (s *EmailStore) GetAttachment(ctx context.Context, attachmentID string) (*domain.AttachmentData, error) {
	const q = `SELECT id, email_id, filename, content_type, size, content_id, is_inline,
                      COALESCE(storage_backend, 'sql'), COALESCE(storage_key, ''), data
               FROM attachments WHERE id = ?`
	var a domain.AttachmentData
	var isInline int
	err := queryRowSQL(ctx, s.dialect, s.db, q, attachmentID).Scan(
		&a.ID, &a.EmailID, &a.Filename, &a.ContentType, &a.Size, &a.ContentID, &isInline,
		&a.StorageBackend, &a.StorageKey, &a.Data,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get attachment: %w", err)
	}
	a.IsInline = isInline == 1
	if a.StorageBackend == "s3" && a.StorageKey != "" {
		if s.objStore == nil || !s.objStore.Enabled() {
			return nil, errors.New("attachment is stored in S3/object storage which is currently not configured")
		}
		data, s3Err := s.objStore.GetAttachment(ctx, a.StorageKey)
		if s3Err != nil {
			return nil, fmt.Errorf("fetch S3 attachment: %w", s3Err)
		}
		a.Data = data
	}
	return &a, nil
}

// ListAttachmentsDataByEmail retrieves all attachment records including binary data for emailID.
func (s *EmailStore) ListAttachmentsDataByEmail(ctx context.Context, emailID string) ([]*domain.AttachmentData, error) {
	const q = `SELECT id, email_id, filename, content_type, size, content_id, is_inline,
                      COALESCE(storage_backend, 'sql'), COALESCE(storage_key, ''), data
               FROM attachments WHERE email_id = ?`
	rows, err := querySQL(ctx, s.dialect, s.db, q, emailID)
	if err != nil {
		return nil, fmt.Errorf("list attachments data: %w", err)
	}
	defer rows.Close()
	var list []*domain.AttachmentData
	for rows.Next() {
		var a domain.AttachmentData
		var isInline int
		if err := rows.Scan(&a.ID, &a.EmailID, &a.Filename, &a.ContentType, &a.Size, &a.ContentID, &isInline,
			&a.StorageBackend, &a.StorageKey, &a.Data); err != nil {
			return nil, err
		}
		a.IsInline = isInline == 1
		list = append(list, &a)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, a := range list {
		if a.StorageBackend == "s3" && a.StorageKey != "" && s.objStore != nil && s.objStore.Enabled() {
			if data, s3Err := s.objStore.GetAttachment(ctx, a.StorageKey); s3Err == nil {
				a.Data = data
			}
		}
	}
	return list, nil
}

func (s *EmailStore) cleanupS3AttachmentsByWhere(ctx context.Context, whereSQL string, args ...any) {
	if s.objStore == nil || !s.objStore.Enabled() {
		return
	}
	rows, err := querySQL(ctx, s.dialect, s.db,
		`SELECT storage_key FROM attachments WHERE storage_backend = 's3' AND storage_key <> '' AND `+whereSQL,
		args...,
	)
	if err != nil {
		return
	}
	var keys []string
	for rows.Next() {
		var k string
		if err := rows.Scan(&k); err == nil && k != "" {
			keys = append(keys, k)
		}
	}
	rows.Close()
	for _, k := range keys {
		_ = s.objStore.DeleteAttachment(ctx, k)
	}
}

func (s *EmailStore) loadAttachments(ctx context.Context, emailID string) ([]*domain.Attachment, error) {
	const q = `SELECT id, email_id, filename, content_type, size, content_id, is_inline FROM attachments WHERE email_id = ?`
	rows, err := querySQL(ctx, s.dialect, s.db, q, emailID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var atts []*domain.Attachment
	for rows.Next() {
		var a domain.Attachment
		var isInline int
		if err := rows.Scan(&a.ID, &a.EmailID, &a.Filename, &a.ContentType, &a.Size, &a.ContentID, &isInline); err != nil {
			return nil, err
		}
		a.IsInline = isInline == 1
		atts = append(atts, &a)
	}
	return atts, rows.Err()
}

func (s *EmailStore) loadAttachmentsBatch(ctx context.Context, emails []*domain.Email) (map[string][]*domain.Attachment, error) {
	placeholders := make([]string, len(emails))
	args := make([]any, len(emails))
	for i, e := range emails {
		placeholders[i] = "?"
		args[i] = e.ID
	}
	q := `SELECT id, email_id, filename, content_type, size, content_id, is_inline
          FROM attachments WHERE email_id IN (` + strings.Join(placeholders, ",") + `)`
	rows, err := querySQL(ctx, s.dialect, s.db, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	res := make(map[string][]*domain.Attachment, len(emails))
	for rows.Next() {
		var a domain.Attachment
		var isInline int
		if err := rows.Scan(&a.ID, &a.EmailID, &a.Filename, &a.ContentType, &a.Size, &a.ContentID, &isInline); err != nil {
			return nil, err
		}
		a.IsInline = isInline == 1
		res[a.EmailID] = append(res[a.EmailID], &a)
	}
	return res, rows.Err()
}

func scanEmails(rows *sql.Rows) ([]*domain.Email, error) {
	var out []*domain.Email
	for rows.Next() {
		e, err := scanEmailInto(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func scanJoinedEmails(rows *sql.Rows) ([]*domain.Email, error) {
	var out []*domain.Email
	for rows.Next() {
		var (
			e                                                domain.Email
			hdrs, receivedAt, tagsJSON                       string
			isRead, isStarred, isArchived, isTrashed, isSent int
			imapUID, trashedMs, autoDelMs                    int64
		)
		err := rows.Scan(
			&e.ID, &e.MailboxID, &e.From, &e.To, &e.Subject,
			&e.BodyText, &e.BodyHTML, &hdrs, &e.Size,
			&isRead, &isStarred, &isArchived, &isTrashed, &isSent, &trashedMs,
			&tagsJSON, &e.MessageID, &e.ThreadID, &imapUID, &autoDelMs, &receivedAt,
			&e.MailboxLabel,
		)
		if err != nil {
			return nil, err
		}
		if imapUID > 0 {
			e.IMAPUID = uint32(imapUID)
		}
		decodeEmailFields(&e, hdrs, receivedAt, tagsJSON, isRead, isStarred, isArchived, isTrashed, isSent, trashedMs, autoDelMs)
		out = append(out, &e)
	}
	return out, rows.Err()
}

func scanEmail(row *sql.Row) (*domain.Email, error) {
	return scanEmailInto(row)
}

func scanEmailInto(sc mailboxScanner) (*domain.Email, error) {
	var (
		e                                                domain.Email
		hdrs, receivedAt, tagsJSON                       string
		isRead, isStarred, isArchived, isTrashed, isSent int
		imapUID, trashedMs, autoDelMs                    int64
	)
	err := sc.Scan(
		&e.ID, &e.MailboxID, &e.From, &e.To, &e.Subject,
		&e.BodyText, &e.BodyHTML, &hdrs, &e.Size,
		&isRead, &isStarred, &isArchived, &isTrashed, &isSent, &trashedMs,
		&tagsJSON, &e.MessageID, &e.ThreadID, &imapUID, &autoDelMs, &receivedAt,
	)
	if err != nil {
		return nil, err
	}
	if imapUID > 0 {
		e.IMAPUID = uint32(imapUID)
	}
	decodeEmailFields(&e, hdrs, receivedAt, tagsJSON, isRead, isStarred, isArchived, isTrashed, isSent, trashedMs, autoDelMs)
	return &e, nil
}

func decodeEmailFields(e *domain.Email, hdrs, receivedAt, tagsJSON string, isRead, isStarred, isArchived, isTrashed, isSent int, trashedMs, autoDelMs int64) {
	e.IsRead = isRead == 1
	e.IsStarred = isStarred == 1
	e.IsArchived = isArchived == 1
	e.IsTrashed = isTrashed == 1
	e.IsSent = isSent == 1
	if trashedMs > 0 {
		t := time.UnixMilli(trashedMs).UTC()
		e.TrashedAt = &t
	}
	if autoDelMs > 0 {
		t := time.UnixMilli(autoDelMs).UTC()
		e.AutoDeleteAt = &t
	}
	_ = json.Unmarshal([]byte(tagsJSON), &e.Tags)
	e.ReceivedAt, _ = parseTimestamp(receivedAt)
	_ = json.Unmarshal([]byte(hdrs), &e.Headers)
	if e.Headers == nil {
		e.Headers = map[string]string{}
	}
}

// DeleteAutoExpired removes emails whose auto_delete_at timestamp has passed.
func (s *EmailStore) DeleteAutoExpired(ctx context.Context) (int64, error) {
	nowMs := time.Now().UTC().UnixMilli()
	res, err := execSQL(ctx, s.dialect, s.db,
		`DELETE FROM emails WHERE auto_delete_at > 0 AND auto_delete_at <= ?`, nowMs,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// DeleteOldTrashed permanently removes emails trashed longer than maxAge ago.
func (s *EmailStore) DeleteOldTrashed(ctx context.Context, maxAge time.Duration) (int64, error) {
	cutoff := time.Now().UTC().Add(-maxAge).UnixMilli()
	res, err := execSQL(ctx, s.dialect, s.db,
		`DELETE FROM emails WHERE is_trashed = 1 AND trashed_at > 0 AND trashed_at <= ?`, cutoff,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// EmptyTrashByUser permanently deletes all trashed emails across userID's mailboxes.
func (s *EmailStore) EmptyTrashByUser(ctx context.Context, userID string) (int64, error) {
	s.cleanupS3AttachmentsByWhere(ctx,
		`email_id IN (SELECT e.id FROM emails e INNER JOIN mailboxes m ON m.id = e.mailbox_id WHERE e.is_trashed = 1 AND (m.user_id = ? OR EXISTS (SELECT 1 FROM mailbox_members mm WHERE mm.mailbox_id = m.id AND mm.user_id = ?)))`,
		userID, userID,
	)
	res, err := execSQL(ctx, s.dialect, s.db,
		`DELETE FROM emails
         WHERE is_trashed = 1
           AND mailbox_id IN (SELECT id FROM mailboxes WHERE user_id = ? UNION SELECT mailbox_id FROM mailbox_members WHERE user_id = ?)`,
		userID, userID,
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

func buildFTS5Query(raw string) string {
	fields := strings.Fields(raw)
	if len(fields) == 0 {
		return ""
	}
	terms := make([]string, 0, len(fields))
	for _, f := range fields {
		cleaned := strings.ReplaceAll(f, `"`, "")
		if cleaned == "" {
			continue
		}
		terms = append(terms, `"`+cleaned+`"*`)
	}
	return strings.Join(terms, " ")
}

func findHeaderCI(headers map[string]string, name string) string {
	for k, v := range headers {
		if strings.EqualFold(k, name) {
			return v
		}
	}
	return ""
}

func normalizeMsgID(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if start := strings.IndexByte(s, '<'); start != -1 {
		if end := strings.IndexByte(s[start:], '>'); end != -1 {
			s = s[start+1 : start+end]
		}
	}
	return strings.TrimSpace(strings.Trim(s, "<>"))
}

func collectThreadRefs(headers map[string]string) []string {
	seen := make(map[string]struct{})
	var refs []string
	addRaw := func(raw string) {
		for _, tok := range strings.Fields(raw) {
			id := normalizeMsgID(tok)
			if id == "" {
				continue
			}
			if _, ok := seen[id]; !ok {
				seen[id] = struct{}{}
				refs = append(refs, id)
			}
		}
	}
	addRaw(findHeaderCI(headers, "References"))
	addRaw(findHeaderCI(headers, "In-Reply-To"))
	return refs
}

func normalizeTags(tags []string) []string {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" {
			continue
		}
		dup := false
		for _, ex := range out {
			if strings.EqualFold(ex, t) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, t)
		}
	}
	return out
}

func appendTagUnique(tags []string, tag string) []string {
	for _, existing := range tags {
		if strings.EqualFold(existing, tag) {
			return tags
		}
	}
	return append(append([]string(nil), tags...), tag)
}

func removeTagCI(tags []string, tag string) []string {
	out := make([]string, 0, len(tags))
	for _, existing := range tags {
		if !strings.EqualFold(existing, tag) {
			out = append(out, existing)
		}
	}
	return out
}

func makeInClause(ids []string) (string, []any) {
	placeholders := make([]string, len(ids))
	args := make([]any, len(ids))
	for i, id := range ids {
		placeholders[i] = "?"
		args[i] = id
	}
	return strings.Join(placeholders, ","), args
}

func escapeLike(s string) string {
	s = strings.ReplaceAll(s, `!`, `!!`)
	s = strings.ReplaceAll(s, `%`, `!%`)
	s = strings.ReplaceAll(s, `_`, `!_`)
	return s
}

// CountAll returns the total number of emails stored across all mailboxes.
func (s *EmailStore) CountAll(ctx context.Context) (int64, error) {
	var n int64
	err := queryRowSQL(ctx, s.dialect, s.db, `SELECT COUNT(*) FROM emails`).Scan(&n)
	return n, err
}

// ListContactsByUser returns deduplicated recent contacts discovered across a user's sent and received emails.
func (s *EmailStore) ListContactsByUser(ctx context.Context, userID, query string, limit int) ([]domain.ContactSuggestion, error) {
	if userID == "" {
		return nil, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	nowMs := time.Now().UTC().UnixMilli()
	const q = `SELECT e.from_addr, e.to_addr, e.headers, COALESCE(e.is_sent, 0), e.received_at, m.address
               FROM emails e
               INNER JOIN mailboxes m ON m.id = e.mailbox_id
               WHERE (m.user_id = ? OR EXISTS (SELECT 1 FROM mailbox_members mm WHERE mm.mailbox_id = m.id AND mm.user_id = ?))
                 AND (m.is_permanent = 1 OR m.expires_at_unix >= ?)
                 AND e.is_trashed = 0
               ORDER BY e.received_at DESC LIMIT 500`
	rows, err := querySQL(ctx, s.dialect, s.db, q, userID, userID, nowMs)
	if err != nil {
		return nil, fmt.Errorf("list contacts: %w", err)
	}
	defer rows.Close()

	byEmail := make(map[string]domain.ContactSuggestion)
	addRaw := func(raw string, ts time.Time, ownAddr string) {
		for _, c := range parseContactAddresses(raw) {
			if strings.EqualFold(c.Email, ownAddr) {
				continue
			}
			ex, exists := byEmail[c.Email]
			if !exists {
				c.LastUsedAt = ts
				byEmail[c.Email] = c
				continue
			}
			if ts.After(ex.LastUsedAt) {
				ex.LastUsedAt = ts
			}
			if ex.Name == "" && c.Name != "" {
				ex.Name = c.Name
			}
			byEmail[c.Email] = ex
		}
	}

	for rows.Next() {
		var fromAddr, toAddr, hdrsJSON, recStr, ownAddr string
		var isSent int
		if err := rows.Scan(&fromAddr, &toAddr, &hdrsJSON, &isSent, &recStr, &ownAddr); err != nil {
			continue
		}
		ts, _ := parseTimestamp(recStr)
		var hdrs map[string]string
		_ = json.Unmarshal([]byte(hdrsJSON), &hdrs)

		if isSent == 1 {
			addRaw(toAddr, ts, ownAddr)
			addRaw(findHeaderCI(hdrs, "Cc"), ts, ownAddr)
			addRaw(findHeaderCI(hdrs, "Bcc"), ts, ownAddr)
		} else {
			addRaw(fromAddr, ts, ownAddr)
			addRaw(findHeaderCI(hdrs, "Reply-To"), ts, ownAddr)
			addRaw(findHeaderCI(hdrs, "Cc"), ts, ownAddr)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	needle := strings.ToLower(strings.TrimSpace(query))
	out := make([]domain.ContactSuggestion, 0, len(byEmail))
	for _, c := range byEmail {
		if needle != "" &&
			!strings.Contains(strings.ToLower(c.Email), needle) &&
			!strings.Contains(strings.ToLower(c.Name), needle) {
			continue
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].LastUsedAt.Equal(out[j].LastUsedAt) {
			return out[i].LastUsedAt.After(out[j].LastUsedAt)
		}
		return out[i].Email < out[j].Email
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func parseContactAddresses(raw string) []domain.ContactSuggestion {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if list, err := mail.ParseAddressList(raw); err == nil {
		out := make([]domain.ContactSuggestion, 0, len(list))
		for _, a := range list {
			addr := strings.ToLower(strings.TrimSpace(a.Address))
			if strings.Contains(addr, "@") {
				out = append(out, domain.ContactSuggestion{Email: addr, Name: strings.TrimSpace(a.Name)})
			}
		}
		return out
	}
	var out []domain.ContactSuggestion
	for _, part := range strings.Split(raw, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if a, err := mail.ParseAddress(part); err == nil {
			addr := strings.ToLower(strings.TrimSpace(a.Address))
			if strings.Contains(addr, "@") {
				out = append(out, domain.ContactSuggestion{Email: addr, Name: strings.TrimSpace(a.Name)})
			}
		} else if strings.Contains(part, "@") && !strings.ContainsAny(part, " \t\r\n") {
			out = append(out, domain.ContactSuggestion{Email: strings.ToLower(part)})
		}
	}
	return out
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
