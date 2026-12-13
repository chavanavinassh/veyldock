import { describe, it, expect } from 'vitest'
import { buildBookmarkletHref, generateQuickLocalPart, parseQuickHost } from '@/lib/quickAlias'

describe('parseQuickHost', () => {
  it('extracts clean slug and base domain from URLs and nested subdomains', () => {
    expect(parseQuickHost('https://gist.github.com/signup?next=1')).toEqual({
      host: 'gist.github.com',
      slug: 'github',
      label: 'github.com',
    })
    expect(parseQuickHost('www.amazon.co.uk')).toEqual({
      host: 'www.amazon.co.uk',
      slug: 'amazon',
      label: 'amazon.co.uk',
    })
    expect(parseQuickHost('Linear')).toEqual({
      host: 'linear',
      slug: 'linear',
      label: 'linear',
    })
  })
})

describe('generateQuickLocalPart', () => {
  it('produces valid VeylDock local-parts shaped <site>.<rand>', () => {
    const local = generateQuickLocalPart('https://github.com/join')
    expect(local).toMatch(/^github\.[a-z0-9]{4}$/)
    expect(local.length).toBeLessThanOrEqual(32)

    const longLocal = generateQuickLocalPart('very-long-service-domain-example.com')
    expect(longLocal.length).toBeLessThanOrEqual(32)
    expect(longLocal).toMatch(/^[a-z0-9][a-z0-9.-]{1,30}[a-z0-9]$/)
  })
})

describe('buildBookmarkletHref', () => {
  it('builds a javascript: bookmarklet pointing at ?quick= with encoded host', () => {
    const href = buildBookmarkletHref('https://mail.example.com/')
    expect(href.startsWith('javascript:')).toBe(true)
    expect(href).toContain('https://mail.example.com')
    expect(href).toContain('/?quick=')
  })
})
