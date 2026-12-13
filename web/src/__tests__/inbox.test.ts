import { describe, it, expect } from 'vitest'
import {
  applyFlagsPatch,
  findTabIdForEmail,
  flagsPatchForBulkAction,
  getAliasDisplayLabel,
  matchesEmailSearch,
  mergeAllInboxEmails,
  resolveEmailMailboxAddress,
} from '@/lib/inbox'
import type { MailboxTab } from '@/hooks/useMailboxTabs'
import type { Email, Mailbox } from '@/types'

function makeMailbox(overrides: Partial<Mailbox> = {}): Mailbox {
  return {
    id: 'mb-1',
    address: 'shop@localhost',
    localPart: 'shop',
    domain: 'localhost',
    createdAt: '2026-01-01T00:00:00Z',
    expiresAt: '2026-01-02T00:00:00Z',
    ...overrides,
  }
}

function makeEmail(overrides: Partial<Email> = {}): Email {
  return {
    id: 'e-1',
    mailboxId: 'mb-1',
    from: 'store@example.com',
    to: 'shop@localhost',
    subject: 'Order confirmation',
    bodyText: 'Thank you',
    bodyHtml: '',
    headers: {},
    size: 120,
    isRead: false,
    receivedAt: '2026-01-01T10:00:00Z',
    ...overrides,
  }
}

describe('getAliasDisplayLabel', () => {
  it('prefers custom alias label over localPart', () => {
    expect(getAliasDisplayLabel(makeMailbox({ label: 'Shopping' }))).toBe('Shopping')
    expect(getAliasDisplayLabel(makeMailbox({ label: '   ' }))).toBe('shop')
    expect(getAliasDisplayLabel(null)).toBe('')
  })
})

describe('mergeAllInboxEmails', () => {
  it('aggregates emails from multiple tabs and server emails, deduplicates, and sorts newest first', () => {
    const mb1 = makeMailbox({ id: 'mb-1', address: 'shop@localhost', localPart: 'shop', label: 'Shopping' })
    const mb2 = makeMailbox({ id: 'mb-2', address: 'bank@localhost', localPart: 'bank', label: 'Banking' })

    const tab1: MailboxTab = {
      id: 't1',
      mailbox: mb1,
      loading: false,
      wsConnected: true,
      emails: [
        makeEmail({ id: 'e-old', mailboxId: 'mb-1', to: mb1.address, receivedAt: '2026-01-01T09:00:00Z' }),
      ],
    }
    const tab2: MailboxTab = {
      id: 't2',
      mailbox: mb2,
      loading: false,
      wsConnected: true,
      emails: [
        makeEmail({ id: 'e-new', mailboxId: 'mb-2', to: mb2.address, receivedAt: '2026-01-01T12:00:00Z' }),
      ],
    }
    const serverEmails: Email[] = [
      makeEmail({ id: 'e-new', mailboxId: 'mb-2', to: mb2.address, receivedAt: '2026-01-01T12:00:00Z', isRead: true }),
      makeEmail({ id: 'e-srv', mailboxId: 'mb-3', mailboxLabel: 'Archive', to: 'old@localhost', receivedAt: '2026-01-01T11:00:00Z' }),
    ]

    const merged = mergeAllInboxEmails([tab1, tab2], serverEmails)
    expect(merged.map(e => e.id)).toEqual(['e-new', 'e-srv', 'e-old'])
    expect(merged.find(e => e.id === 'e-old')?.mailboxLabel).toBe('Shopping')
    expect(merged.find(e => e.id === 'e-new')?.mailboxLabel).toBe('Banking')
    expect(merged.find(e => e.id === 'e-srv')?.mailboxLabel).toBe('Archive')
  })
})

describe('resolveEmailMailboxAddress and findTabIdForEmail', () => {
  it('resolves the owning mailbox address and tab id for emails from non-active tabs', () => {
    const mb1 = makeMailbox({ id: 'mb-1', address: 'one@localhost' })
    const mb2 = makeMailbox({ id: 'mb-2', address: 'two@localhost' })
    const tabs: MailboxTab[] = [
      { id: 'tab-1', mailbox: mb1, emails: [], loading: false, wsConnected: true },
      { id: 'tab-2', mailbox: mb2, emails: [], loading: false, wsConnected: true },
    ]
    const emailFromTwo = makeEmail({ id: 'e-2', mailboxId: 'mb-2', to: 'two@localhost' })

    expect(resolveEmailMailboxAddress(emailFromTwo, tabs, 'one@localhost')).toBe('two@localhost')
    expect(findTabIdForEmail(emailFromTwo, tabs, 'tab-1')).toBe('tab-2')
  })
})

describe('server flags, bulk patches, and global search helpers', () => {
  it('applyFlagsPatch updates matching emails cleanly without mutating non-matching items', () => {
    const e1 = makeEmail({ id: 'a', isStarred: false, isArchived: false })
    const e2 = makeEmail({ id: 'b', isStarred: true, isArchived: false })
    const next = applyFlagsPatch([e1, e2], ['a'], { isStarred: true, isArchived: true })

    expect(next[0].isStarred).toBe(true)
    expect(next[0].isArchived).toBe(true)
    expect(next[1].isStarred).toBe(true)
    expect(next[1].isArchived).toBe(false)
  })

  it('applyFlagsPatch manages trash state and case-insensitive tag updates', () => {
    const email = makeEmail({ id: 'tag-1', tags: ['Receipts'], isTrashed: false })
    const tagged = applyFlagsPatch([email], ['tag-1'], { addTag: 'Important' })
    expect(tagged[0].tags).toEqual(['Receipts', 'Important'])

    const deduped = applyFlagsPatch(tagged, ['tag-1'], { addTag: 'receipts' })
    expect(deduped[0].tags).toEqual(['Receipts', 'Important'])

    const trashed = applyFlagsPatch(deduped, ['tag-1'], { isTrashed: true, removeTag: 'IMPORTANT' })
    expect(trashed[0].isTrashed).toBe(true)
    expect(trashed[0].tags).toEqual(['Receipts'])
  })

  it('flagsPatchForBulkAction maps bulk actions accurately', () => {
    expect(flagsPatchForBulkAction('star')).toEqual({ isStarred: true })
    expect(flagsPatchForBulkAction('unstar')).toEqual({ isStarred: false })
    expect(flagsPatchForBulkAction('archive')).toEqual({ isArchived: true })
    expect(flagsPatchForBulkAction('unarchive')).toEqual({ isArchived: false })
    expect(flagsPatchForBulkAction('read')).toEqual({ isRead: true })
    expect(flagsPatchForBulkAction('unread')).toEqual({ isRead: false })
    expect(flagsPatchForBulkAction('trash')).toEqual({ isTrashed: true })
    expect(flagsPatchForBulkAction('untrash')).toEqual({ isTrashed: false })
    expect(flagsPatchForBulkAction('tag', 'Receipts')).toEqual({ addTag: 'Receipts' })
    expect(flagsPatchForBulkAction('untag', 'Receipts')).toEqual({ removeTag: 'Receipts' })
    expect(flagsPatchForBulkAction('delete')).toBeNull()
  })

  it('matchesEmailSearch searches subject, from, to, alias label, body, tags, and attachment filenames', () => {
    const email = makeEmail({
      id: 'att-1',
      mailboxId: 'mb-work',
      from: 'billing@stripe.com',
      to: 'receipts@example.com',
      subject: 'Invoice #991',
      bodyText: 'See attached receipt',
      tags: ['Receipts', 'Finance'],
      attachments: [{ id: 'a1', emailId: 'att-1', filename: 'march-invoice.pdf', contentType: 'application/pdf', size: 1024 }],
    })
    const labels = { 'mb-work': 'Work Receipts' }

    expect(matchesEmailSearch(email, 'march-invoice', labels)).toBe(true)
    expect(matchesEmailSearch(email, 'work receipts', labels)).toBe(true)
    expect(matchesEmailSearch(email, 'finance', labels)).toBe(true)
    expect(matchesEmailSearch(email, 'stripe.com', labels)).toBe(true)
    expect(matchesEmailSearch(email, 'unrelated-keyword', labels)).toBe(false)
  })
})
