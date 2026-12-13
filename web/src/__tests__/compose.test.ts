import { describe, it, expect, beforeEach } from 'vitest'
import {
  buildComposeBodyWithSignature,
  deleteLocalDraft,
  extractBareAddress,
  extractLocalContacts,
  htmlToPlainText,
  isValidEmailAddress,
  loadLocalDrafts,
  parseEmailAddressTokens,
  plainTextToHTML,
  sanitizeComposerHTML,
  saveLocalDraft,
} from '@/lib/compose'
import type { Email } from '@/types'

describe('compose helpers', () => {
  beforeEach(() => {
    localStorage.clear()
  })

  it('validates and extracts email address tokens', () => {
    expect(isValidEmailAddress('alice@example.com')).toBe(true)
    expect(isValidEmailAddress('Alice <alice@example.com>')).toBe(true)
    expect(isValidEmailAddress('not-an-email')).toBe(false)
    expect(extractBareAddress('  "Bob" <BOB@Example.COM> ')).toBe('bob@example.com')

    expect(parseEmailAddressTokens('Alice <a@b.com>, c@d.org; invalid; a@b.com')).toEqual([
      'a@b.com',
      'c@d.org',
    ])
  })

  it('sanitizes rich HTML while preserving safe formatting tags and http/mailto links', () => {
    const dirty =
      '<p onclick="evil()">Hello <strong>world</strong></p>' +
      '<script>alert(1)</script>' +
      '<iframe src="https://evil.test"></iframe>' +
      '<a href="javascript:alert(2)">Bad</a>' +
      '<a href="https://veyldock.dev" style="color:red">Docs</a>'

    const clean = sanitizeComposerHTML(dirty)
    expect(clean).toContain('<strong>world</strong>')
    expect(clean).not.toContain('<script')
    expect(clean).not.toContain('<iframe')
    expect(clean).not.toContain('onclick')
    expect(clean).not.toContain('javascript:')
    expect(clean).toContain('href="https://veyldock.dev"')
    expect(clean).toContain('rel="noopener noreferrer"')
  })

  it('converts between plain text and HTML cleanly and inserts per-alias signatures before quotes', () => {
    const built = buildComposeBodyWithSignature('Thanks!', 'Best,\nShop Team', 'On Mon, a@b wrote:\n> hi')
    expect(built.bodyText).toContain('Thanks!')
    expect(built.bodyText).toContain('-- \nBest,\nShop Team')
    expect(built.bodyText).toContain('> hi')
    expect(built.bodyText.indexOf('Best,')).toBeLessThan(built.bodyText.indexOf('On Mon'))
    expect(built.bodyHtml).toContain('<blockquote>')

    const text = htmlToPlainText('<p>Line 1</p><ul><li>Item A</li></ul><blockquote>Quoted</blockquote>')
    expect(text).toContain('Line 1')
    expect(text).toContain('• Item A')
    expect(text).toContain('> Quoted')

    expect(plainTextToHTML('Hi\nthere')).toBe('<p>Hi<br>there</p>')
  })

  it('extracts deduplicated local contacts excluding own alias inbox recipients', () => {
    const emails: Email[] = [
      {
        id: '1',
        mailboxId: 'mb1',
        from: 'Stripe Billing <billing@stripe.com>',
        to: 'shop@my.domain',
        subject: 'Invoice',
        bodyText: '',
        bodyHtml: '',
        headers: { Cc: 'finance@partner.io' },
        size: 100,
        isRead: true,
        receivedAt: '2026-12-10T10:00:00Z',
      },
      {
        id: '2',
        mailboxId: 'mb1',
        from: 'shop@my.domain',
        to: 'vendor@acme.com',
        subject: 'Question',
        bodyText: '',
        bodyHtml: '',
        headers: { Bcc: 'audit@internal.dev' },
        size: 100,
        isRead: true,
        isSent: true,
        receivedAt: '2026-12-12T10:00:00Z',
      },
    ]

    const contacts = extractLocalContacts(emails)
    const addrs = contacts.map(c => c.email)
    expect(addrs).toContain('vendor@acme.com')
    expect(addrs).toContain('billing@stripe.com')
    expect(addrs).toContain('finance@partner.io')
    expect(addrs).toContain('audit@internal.dev')
    expect(addrs).not.toContain('shop@my.domain')
    expect(contacts.find(c => c.email === 'billing@stripe.com')?.name).toBe('Stripe Billing')
  })

  it('persists and deletes local draft fallbacks in order', () => {
    saveLocalDraft({
      id: 'd1',
      fromAddress: 'a@b.com',
      mode: 'compose',
      to: ['x@y.com'],
      cc: [],
      bcc: [],
      subject: 'Draft 1',
      bodyText: 'Hello',
      bodyHtml: '<p>Hello</p>',
      includeAttachments: true,
      updatedAt: '2026-12-10T10:00:00Z',
    })
    expect(loadLocalDrafts()).toHaveLength(1)
    deleteLocalDraft('d1')
    expect(loadLocalDrafts()).toHaveLength(0)
  })
})
