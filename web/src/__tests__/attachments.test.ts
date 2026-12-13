import { describe, it, expect } from 'vitest'
import { classifyAttachment, formatPreviewText, parseIcsEvents } from '@/lib/attachments'
import { buildPrintableEmailHTML } from '@/lib/print'
import type { Email } from '@/types'

describe('classifyAttachment', () => {
  it('classifies images, PDFs, JSON, ICS, and text files accurately by MIME or extension', () => {
    expect(classifyAttachment({ filename: 'photo.png', contentType: 'image/png' })).toBe('image')
    expect(classifyAttachment({ filename: 'photo.webp', contentType: 'application/octet-stream' })).toBe('image')
    expect(classifyAttachment({ filename: 'invoice.pdf', contentType: 'application/pdf' })).toBe('pdf')
    expect(classifyAttachment({ filename: 'invite.ics', contentType: 'text/calendar' })).toBe('ics')
    expect(classifyAttachment({ filename: 'event.ics', contentType: 'application/octet-stream' })).toBe('ics')
    expect(classifyAttachment({ filename: 'payload.json', contentType: 'application/json' })).toBe('json')
    expect(classifyAttachment({ filename: 'notes.md', contentType: 'application/octet-stream' })).toBe('text')
    expect(classifyAttachment({ filename: 'vector.svg', contentType: 'image/svg+xml' })).toBe('text')
    expect(classifyAttachment({ filename: 'archive.zip', contentType: 'application/zip' })).toBe('unsupported')
  })
})

describe('formatPreviewText', () => {
  it('pretty-prints valid JSON and preserves invalid JSON safely', () => {
    const valid = formatPreviewText('json', '{"a":1,"b":[2,3]}')
    expect(valid.validJson).toBe(true)
    expect(valid.text).toContain('\n  "a": 1')

    const invalid = formatPreviewText('json', '{not valid')
    expect(invalid.validJson).toBe(false)
    expect(invalid.text).toBe('{not valid')
  })

  it('truncates oversized plain-text previews', () => {
    const big = 'x'.repeat(200)
    const out = formatPreviewText('text', big, 50)
    expect(out.truncated).toBe(true)
    expect(out.text).toHaveLength(50)
  })
})

describe('parseIcsEvents', () => {
  it('unfolds lines and extracts summary, location, organizer, attendees, and description', () => {
    const sample = [
      'BEGIN:VCALENDAR',
      'VERSION:2.0',
      'BEGIN:VEVENT',
      'UID:evt-123@example.com',
      'SUMMARY:Design Review\\, Q4',
      'DTSTART;TZID=UTC:20261215T140000Z',
      'DTEND;TZID=UTC:20261215T150000Z',
      'LOCATION:Room 4B',
      'ORGANIZER;CN=Alice:mailto:alice@example.com',
      'ATTENDEE;CN=Bob;PARTSTAT=ACCEPTED:mailto:bob@example.com',
      'DESCRIPTION:Line one\\n',
      ' continued line\\; details',
      'STATUS:CONFIRMED',
      'END:VEVENT',
      'END:VCALENDAR',
    ].join('\r\n')

    const events = parseIcsEvents(sample)
    expect(events).toHaveLength(1)
    expect(events[0].uid).toBe('evt-123@example.com')
    expect(events[0].summary).toBe('Design Review, Q4')
    expect(events[0].location).toBe('Room 4B')
    expect(events[0].organizer).toBe('Alice <alice@example.com>')
    expect(events[0].status).toBe('CONFIRMED')
    expect(events[0].allDay).toBe(false)
    expect(events[0].attendees).toEqual([{ email: 'bob@example.com', name: 'Bob', partStat: 'ACCEPTED' }])
    expect(events[0].description).toBe('Line one\ncontinued line; details')
  })
})

describe('buildPrintableEmailHTML', () => {
  it('builds a clean self-contained HTML print sheet with stripped scripts', () => {
    const email: Email = {
      id: 'e-print-1',
      mailboxId: 'mb-1',
      from: 'Billing <billing@example.com>',
      to: 'shop@localhost',
      subject: 'Your <Invoice> #42',
      bodyText: 'Total: $19.99',
      bodyHtml: '<p>Hello <b>world</b></p><script>alert(1)</script>',
      headers: {},
      size: 200,
      isRead: true,
      tags: ['Receipts'],
      receivedAt: '2026-12-10T10:00:00Z',
      attachments: [
        { id: 'a1', emailId: 'e-print-1', filename: 'invoice.pdf', contentType: 'application/pdf', size: 1024 },
      ],
    }

    const html = buildPrintableEmailHTML(email, 'shop@localhost')
    expect(html).toContain('Your &lt;Invoice&gt; #42')
    expect(html).toContain('Receipts')
    expect(html).toContain('invoice.pdf')
    expect(html).toContain('<p>Hello <b>world</b></p>')
    expect(html).not.toContain('<script>')
  })
})
