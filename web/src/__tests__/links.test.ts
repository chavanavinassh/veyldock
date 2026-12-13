import { describe, it, expect } from 'vitest'
import {
  domainsMatch,
  extractDomainFromText,
  parseListUnsubscribe,
  parsePlainTextLinks,
  sanitizeAndProcessEmailHTML,
  stripTrackingParams,
} from '@/lib/links'
import type { Email } from '@/types'

describe('stripTrackingParams', () => {
  it('removes utm_*, fbclid, and gclid while preserving real query parameters', () => {
    const res = stripTrackingParams(
      'https://shop.example.com/order?id=42&utm_source=newsletter&utm_campaign=spring&fbclid=abc&gclid=xyz#top',
    )
    expect(res.cleanUrl).toBe('https://shop.example.com/order?id=42#top')
    expect(res.stripped).toEqual(['utm_source', 'utm_campaign', 'fbclid', 'gclid'])
  })

  it('ignores non-http URLs gracefully', () => {
    const res = stripTrackingParams('mailto:test@example.com?subject=hi')
    expect(res.cleanUrl).toBe('mailto:test@example.com?subject=hi')
    expect(res.stripped).toEqual([])
  })
})

describe('extractDomainFromText and domainsMatch', () => {
  it('detects deceptive links where anchor text claims another domain', () => {
    const visible = extractDomainFromText('https://paypal.com/verify')
    expect(visible).toBe('paypal.com')
    expect(domainsMatch(visible!, 'evil-phishing.example')).toBe(false)
    expect(domainsMatch(visible!, 'account.paypal.com')).toBe(true)
    expect(domainsMatch('www.paypal.com', 'paypal.com')).toBe(true)
  })

  it('ignores normal filenames without scheme so attachments are not false positives', () => {
    expect(extractDomainFromText('invoice.pdf')).toBeNull()
    expect(extractDomainFromText('Click here to continue')).toBeNull()
  })
})

describe('parseListUnsubscribe', () => {
  it('parses RFC 8058 One-Click POST and mailto targets', () => {
    const meta = parseListUnsubscribe({
      'List-Unsubscribe': '<mailto:unsub@news.com?subject=bye>, <https://news.com/unsub?t=1>',
      'List-Unsubscribe-Post': 'List-Unsubscribe=One-Click',
    })
    expect(meta.httpUrl).toBe('https://news.com/unsub?t=1')
    expect(meta.mailto).toBe('unsub@news.com')
    expect(meta.oneClickPost).toBe(true)
  })
})

describe('parsePlainTextLinks', () => {
  it('extracts and strips tracking params on links inside plain text emails', () => {
    const chunks = parsePlainTextLinks('Open https://example.com/deal?utm_medium=email&item=9 now!')
    const linkChunk = chunks.find(c => c.type === 'link')
    expect(linkChunk?.type).toBe('link')
    if (linkChunk?.type === 'link') {
      expect(linkChunk.link.cleanHref).toBe('https://example.com/deal?item=9')
      expect(linkChunk.link.stripped).toEqual(['utm_medium'])
    }
  })
})

describe('sanitizeAndProcessEmailHTML', () => {
  it('strips scripts, removes tracking parameters, and neutralizes mismatched links', () => {
    const email: Email = {
      id: 'e1',
      mailboxId: 'mb1',
      from: 'news@example.com',
      to: 'me@example.com',
      subject: 'Deals',
      bodyText: '',
      bodyHtml: '',
      headers: {},
      size: 100,
      isRead: false,
      receivedAt: '2026-01-01T00:00:00Z',
    }
    const raw = `
      <div>
        <script>alert(1)</script>
        <a href="https://trusted.com/page?utm_source=x&fbclid=y&keep=1">Read More</a>
        <a href="https://evil.example/steal">https://paypal.com/account</a>
      </div>
    `
    const res = sanitizeAndProcessEmailHTML(raw, email, 'me@example.com', true)
    expect(res.html.toLowerCase()).not.toContain('<script>')
    expect(res.totalStripped).toBe(2)
    expect(res.mismatchCount).toBe(1)
    expect(res.links[0].cleanHref).toBe('https://trusted.com/page?keep=1')
    expect(res.links[0].mismatch).toBe(false)
    expect(res.links[1].mismatch).toBe(true)
    expect(res.links[1].visibleHost).toBe('paypal.com')
    expect(res.links[1].actualHost).toBe('evil.example')
  })
})
