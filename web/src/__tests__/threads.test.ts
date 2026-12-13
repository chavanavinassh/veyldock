import { describe, it, expect } from 'vitest'
import { extractThreadKeys, groupEmailThreads, normalizeMessageId } from '@/lib/threads'
import type { Email } from '@/types'

function makeEmail(overrides: Partial<Email> = {}): Email {
  return {
    id: 'e-1',
    mailboxId: 'mb-1',
    from: 'Alice <alice@example.com>',
    to: 'me@localhost',
    subject: 'Project update',
    bodyText: 'Hello',
    bodyHtml: '',
    headers: {},
    size: 100,
    isRead: true,
    receivedAt: '2026-01-01T10:00:00Z',
    ...overrides,
  }
}

describe('normalizeMessageId and extractThreadKeys', () => {
  it('strips angle brackets and lowercases RFC-5322 Message-ID tokens', () => {
    expect(normalizeMessageId(' <Msg-123@Example.COM> ')).toBe('msg-123@example.com')
    expect(normalizeMessageId('')).toBe('')
  })

  it('collects unique keys from threadId, Message-ID, In-Reply-To, and References', () => {
    const email = makeEmail({
      threadId: 'root@example.com',
      headers: {
        'Message-ID': '<reply-2@example.com>',
        'In-Reply-To': '<reply-1@example.com>',
        References: '<root@example.com> <reply-1@example.com>',
      },
    })
    expect(extractThreadKeys(email)).toEqual([
      'root@example.com',
      'reply-2@example.com',
      'reply-1@example.com',
    ])
  })
})

describe('groupEmailThreads', () => {
  it('groups connected replies chronologically and orders threads by latest message', () => {
    const root = makeEmail({
      id: 'm1',
      from: 'Alice <alice@example.com>',
      receivedAt: '2026-01-01T09:00:00Z',
      isRead: true,
      tags: ['Important'],
      headers: { 'Message-ID': '<m1@example.com>' },
    })
    const reply1 = makeEmail({
      id: 'm2',
      from: 'Bob <bob@example.com>',
      subject: 'Re: Project update',
      receivedAt: '2026-01-01T10:00:00Z',
      isRead: false,
      tags: ['important', 'Receipts'],
      headers: {
        'Message-ID': '<m2@example.com>',
        'In-Reply-To': '<m1@example.com>',
      },
    })
    const reply2 = makeEmail({
      id: 'm3',
      from: 'Alice <alice@example.com>',
      subject: 'Re: Project update',
      receivedAt: '2026-01-01T12:00:00Z',
      isRead: false,
      isStarred: true,
      headers: {
        'Message-ID': '<m3@example.com>',
        References: '<m1@example.com> <m2@example.com>',
      },
    })
    const separate = makeEmail({
      id: 'm4',
      from: 'Billing <billing@vendor.com>',
      subject: 'Invoice',
      receivedAt: '2026-01-01T11:00:00Z',
      isRead: true,
      headers: { 'Message-ID': '<other@vendor.com>' },
    })

    const threads = groupEmailThreads([reply1, separate, root, reply2])

    expect(threads).toHaveLength(2)
    expect(threads[0].latest.id).toBe('m3')
    expect(threads[0].messages.map(m => m.id)).toEqual(['m1', 'm2', 'm3'])
    expect(threads[0].unreadCount).toBe(2)
    expect(threads[0].hasStarred).toBe(true)
    expect(threads[0].tags).toEqual(['Important', 'Receipts'])
    expect(threads[0].participants).toEqual(['Alice', 'Bob'])

    expect(threads[1].latest.id).toBe('m4')
    expect(threads[1].messages).toHaveLength(1)
  })

  it('keeps unrelated emails with identical subjects separate when headers do not link them', () => {
    const first = makeEmail({
      id: 'a',
      subject: 'Weekly digest',
      receivedAt: '2026-01-01T08:00:00Z',
      headers: { 'Message-ID': '<a@news.example>' },
    })
    const second = makeEmail({
      id: 'b',
      subject: 'Weekly digest',
      receivedAt: '2026-01-08T08:00:00Z',
      headers: { 'Message-ID': '<b@news.example>' },
    })

    const threads = groupEmailThreads([first, second])
    expect(threads).toHaveLength(2)
  })
})
