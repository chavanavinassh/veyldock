package cache

import (
	"context"
	"strings"
	"time"

	"github.com/dml-labs/veyldock/internal/domain"
)

const mailboxCacheTTL = 5 * time.Minute

// CachedMailboxRepo wraps a MailboxRepository with optional Redis caching for
// hot FindByAddress lookups (used on every incoming SMTP email and API fetch).
type CachedMailboxRepo struct {
	inner domain.MailboxRepository
	cache *Cache
}

// WrapMailboxRepo returns inner directly when cache is disabled, or wraps it with Redis caching.
func WrapMailboxRepo(inner domain.MailboxRepository, c *Cache) domain.MailboxRepository {
	if c == nil || !c.Enabled() {
		return inner
	}
	return &CachedMailboxRepo{inner: inner, cache: c}
}

func cacheKeyAddr(address string) string {
	return "veyldock:mb:addr:" + strings.ToLower(strings.TrimSpace(address))
}

func (r *CachedMailboxRepo) Create(ctx context.Context, m *domain.Mailbox) error {
	if err := r.inner.Create(ctx, m); err != nil {
		return err
	}
	_ = r.cache.Set(ctx, cacheKeyAddr(m.Address), m, mailboxCacheTTL)
	return nil
}

func (r *CachedMailboxRepo) FindByAddress(ctx context.Context, address string) (*domain.Mailbox, error) {
	key := cacheKeyAddr(address)
	var cached domain.Mailbox
	if hit, err := r.cache.Get(ctx, key, &cached); err == nil && hit {
		if cached.IsExpired() {
			_ = r.cache.Delete(ctx, key)
		} else {
			return &cached, nil
		}
	}
	mb, err := r.inner.FindByAddress(ctx, address)
	if err != nil || mb == nil {
		return mb, err
	}
	if !mb.IsExpired() {
		_ = r.cache.Set(ctx, key, mb, mailboxCacheTTL)
	}
	return mb, nil
}

func (r *CachedMailboxRepo) FindByID(ctx context.Context, id string) (*domain.Mailbox, error) {
	return r.inner.FindByID(ctx, id)
}

func (r *CachedMailboxRepo) Delete(ctx context.Context, id string) error {
	mb, _ := r.inner.FindByID(ctx, id)
	if err := r.inner.Delete(ctx, id); err != nil {
		return err
	}
	if mb != nil {
		_ = r.cache.Delete(ctx, cacheKeyAddr(mb.Address))
	}
	return nil
}

func (r *CachedMailboxRepo) DeleteExpired(ctx context.Context) (int64, error) {
	return r.inner.DeleteExpired(ctx)
}

func (r *CachedMailboxRepo) ExtendExpiry(ctx context.Context, id string, expiresAt time.Time, permanent bool) error {
	if err := r.inner.ExtendExpiry(ctx, id, expiresAt, permanent); err != nil {
		return err
	}
	if mb, err := r.inner.FindByID(ctx, id); err == nil && mb != nil {
		_ = r.cache.Set(ctx, cacheKeyAddr(mb.Address), mb, mailboxCacheTTL)
	}
	return nil
}

func (r *CachedMailboxRepo) UpdateAlias(ctx context.Context, id, label, notes string, paused bool, signature string) error {
	if err := r.inner.UpdateAlias(ctx, id, label, notes, paused, signature); err != nil {
		return err
	}
	if mb, err := r.inner.FindByID(ctx, id); err == nil && mb != nil {
		_ = r.cache.Set(ctx, cacheKeyAddr(mb.Address), mb, mailboxCacheTTL)
	}
	return nil
}

func (r *CachedMailboxRepo) ListByUser(ctx context.Context, userID string, limit, offset int) ([]*domain.Mailbox, error) {
	return r.inner.ListByUser(ctx, userID, limit, offset)
}

func (r *CachedMailboxRepo) AddMember(ctx context.Context, m *domain.MailboxMember) error {
	return r.inner.AddMember(ctx, m)
}

func (r *CachedMailboxRepo) RemoveMember(ctx context.Context, mailboxID, userID string) error {
	return r.inner.RemoveMember(ctx, mailboxID, userID)
}

func (r *CachedMailboxRepo) ListMembers(ctx context.Context, mailboxID string) ([]*domain.MailboxMember, error) {
	return r.inner.ListMembers(ctx, mailboxID)
}

func (r *CachedMailboxRepo) GetMemberRole(ctx context.Context, mailboxID, userID string) (string, error) {
	return r.inner.GetMemberRole(ctx, mailboxID, userID)
}

func (r *CachedMailboxRepo) CountByUser(ctx context.Context, userID string) (int64, error) {
	return r.inner.CountByUser(ctx, userID)
}

func (r *CachedMailboxRepo) CountActiveByUser(ctx context.Context, userID string) (int64, error) {
	return r.inner.CountActiveByUser(ctx, userID)
}

func (r *CachedMailboxRepo) ListAll(ctx context.Context, limit, offset int) ([]*domain.Mailbox, error) {
	return r.inner.ListAll(ctx, limit, offset)
}

func (r *CachedMailboxRepo) CountAll(ctx context.Context) (int64, error) {
	return r.inner.CountAll(ctx)
}

func (r *CachedMailboxRepo) CountActive(ctx context.Context) (int64, error) {
	return r.inner.CountActive(ctx)
}

func (r *CachedMailboxRepo) CountExpired(ctx context.Context) (int64, error) {
	return r.inner.CountExpired(ctx)
}

func (r *CachedMailboxRepo) CountByDomain(ctx context.Context) (map[string]int64, error) {
	return r.inner.CountByDomain(ctx)
}
