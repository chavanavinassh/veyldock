import type { Attachment } from '@/types'

export type AttachmentPreviewKind = 'image' | 'pdf' | 'ics' | 'json' | 'text' | 'unsupported'

const IMAGE_EXTS = new Set(['png', 'jpg', 'jpeg', 'gif', 'webp', 'bmp', 'ico', 'avif'])
const TEXT_EXTS = new Set([
  'txt', 'log', 'md', 'markdown', 'csv', 'tsv', 'yaml', 'yml',
  'xml', 'ini', 'conf', 'cfg', 'env', 'svg', 'toml', 'sql', 'sh',
])

function fileExtension(name: string): string {
  const dot = name.lastIndexOf('.')
  if (dot < 0 || dot === name.length - 1) return ''
  return name.slice(dot + 1).toLowerCase()
}

/** Classifies an email attachment into an inline preview renderer category. */
export function classifyAttachment(
  att: Pick<Attachment, 'filename' | 'contentType'>,
): AttachmentPreviewKind {
  const ct = (att.contentType || '').split(';')[0].trim().toLowerCase()
  const ext = fileExtension(att.filename || '')

  if (ct === 'image/svg+xml' || ext === 'svg') {
    // Render SVGs strictly as plain XML text to prevent active content execution.
    return 'text'
  }
  if (ct.startsWith('image/') || IMAGE_EXTS.has(ext)) {
    return 'image'
  }
  if (ct === 'application/pdf' || ext === 'pdf') {
    return 'pdf'
  }
  if (ct === 'text/calendar' || ct === 'application/ics' || ext === 'ics') {
    return 'ics'
  }
  if (ct === 'application/json' || ct.endsWith('+json') || ext === 'json') {
    return 'json'
  }
  if (
    ct.startsWith('text/') ||
    ct === 'application/xml' ||
    ct === 'application/x-yaml' ||
    TEXT_EXTS.has(ext)
  ) {
    return 'text'
  }
  return 'unsupported'
}

/** Formats raw text or JSON for safe inline preview, capping oversized files cleanly. */
export function formatPreviewText(
  kind: 'json' | 'text',
  raw: string,
  maxChars = 256_000,
): { text: string; truncated: boolean; validJson?: boolean } {
  const truncated = raw.length > maxChars
  const sample = truncated ? raw.slice(0, maxChars) : raw

  if (kind === 'json') {
    try {
      const parsed = JSON.parse(raw)
      const formatted = JSON.stringify(parsed, null, 2)
      const jsonTruncated = formatted.length > maxChars
      return {
        text: jsonTruncated ? formatted.slice(0, maxChars) : formatted,
        truncated: jsonTruncated,
        validJson: true,
      }
    } catch {
      return { text: sample, truncated, validJson: false }
    }
  }
  return { text: sample, truncated }
}

export interface IcsAttendee {
  email: string
  name?: string
  partStat?: string
}

export interface IcsEvent {
  uid: string
  summary: string
  startRaw: string
  endRaw: string
  startFormatted: string
  endFormatted: string
  allDay: boolean
  location?: string
  description?: string
  organizer?: string
  status?: string
  url?: string
  attendees: IcsAttendee[]
}

function unescapeIcsText(val: string): string {
  return val
    .replace(/\\n/gi, '\n')
    .replace(/\\,/g, ',')
    .replace(/\\;/g, ';')
    .replace(/\\\\/g, '\\')
    .trim()
}

/** Parses an RFC 5545 timestamp (e.g. 20261215T093000Z or 20261215) for display. */
export function formatIcsDateTime(raw: string, params: Record<string, string> = {}): {
  formatted: string
  allDay: boolean
} {
  const clean = raw.trim()
  const isDateOnly = params.VALUE === 'DATE' || /^\d{8}$/.test(clean)
  if (isDateOnly) {
    const m = clean.match(/^(\d{4})(\d{2})(\d{2})$/)
    if (m) {
      const d = new Date(Number(m[1]), Number(m[2]) - 1, Number(m[3]))
      return {
        formatted: d.toLocaleDateString(undefined, { dateStyle: 'medium' }),
        allDay: true,
      }
    }
    return { formatted: clean, allDay: true }
  }

  const m = clean.match(/^(\d{4})(\d{2})(\d{2})T(\d{2})(\d{2})(\d{2})(Z?)$/i)
  if (!m) return { formatted: clean, allDay: false }

  const [, y, mo, day, hh, mm, ss, z] = m
  const date = z.toUpperCase() === 'Z'
    ? new Date(Date.UTC(Number(y), Number(mo) - 1, Number(day), Number(hh), Number(mm), Number(ss)))
    : new Date(Number(y), Number(mo) - 1, Number(day), Number(hh), Number(mm), Number(ss))

  const tzLabel = params.TZID ? ` (${params.TZID})` : z ? '' : ' (local)'
  return {
    formatted: date.toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) + tzLabel,
    allDay: false,
  }
}

function parseIcsLine(line: string): { key: string; params: Record<string, string>; value: string } | null {
  const colonIdx = findUnquotedColon(line)
  if (colonIdx <= 0) return null
  const left = line.slice(0, colonIdx)
  const value = line.slice(colonIdx + 1)

  const parts = left.split(';')
  const key = parts[0].trim().toUpperCase()
  const params: Record<string, string> = {}
  for (let i = 1; i < parts.length; i++) {
    const eq = parts[i].indexOf('=')
    if (eq > 0) {
      const pKey = parts[i].slice(0, eq).trim().toUpperCase()
      const pVal = parts[i].slice(eq + 1).trim().replace(/^"|"$/g, '')
      params[pKey] = pVal
    }
  }
  return { key, params, value }
}

function findUnquotedColon(line: string): number {
  let inQuotes = false
  for (let i = 0; i < line.length; i++) {
    const ch = line[i]
    if (ch === '"') inQuotes = !inQuotes
    else if (ch === ':' && !inQuotes) return i
  }
  return -1
}

function stripMailto(v: string): string {
  return v.trim().replace(/^mailto:/i, '')
}

/** Extracts VEVENT entries from an iCalendar (.ics) file string. */
export function parseIcsEvents(raw: string): IcsEvent[] {
  const unfolded = raw.replace(/\r\n[ \t]/g, '').replace(/\n[ \t]/g, '')
  const lines = unfolded.split(/\r?\n/)

  const events: IcsEvent[] = []
  let cur: IcsEvent | null = null

  for (const line of lines) {
    const trimmed = line.trim()
    if (!trimmed) continue
    const upper = trimmed.toUpperCase()
    if (upper === 'BEGIN:VEVENT') {
      cur = {
        uid: '',
        summary: '',
        startRaw: '',
        endRaw: '',
        startFormatted: '',
        endFormatted: '',
        allDay: false,
        attendees: [],
      }
      continue
    }
    if (upper === 'END:VEVENT') {
      if (cur) {
        if (!cur.summary) cur.summary = '(Untitled calendar event)'
        events.push(cur)
      }
      cur = null
      continue
    }
    if (!cur) continue

    const parsed = parseIcsLine(trimmed)
    if (!parsed) continue

    switch (parsed.key) {
      case 'UID':
        cur.uid = parsed.value.trim()
        break
      case 'SUMMARY':
        cur.summary = unescapeIcsText(parsed.value)
        break
      case 'LOCATION':
        cur.location = unescapeIcsText(parsed.value)
        break
      case 'DESCRIPTION':
        cur.description = unescapeIcsText(parsed.value)
        break
      case 'STATUS':
        cur.status = parsed.value.trim()
        break
      case 'URL':
        cur.url = parsed.value.trim()
        break
      case 'DTSTART': {
        cur.startRaw = parsed.value.trim()
        const dt = formatIcsDateTime(parsed.value, parsed.params)
        cur.startFormatted = dt.formatted
        cur.allDay = dt.allDay
        break
      }
      case 'DTEND': {
        cur.endRaw = parsed.value.trim()
        const dt = formatIcsDateTime(parsed.value, parsed.params)
        cur.endFormatted = dt.formatted
        break
      }
      case 'ORGANIZER': {
        const addr = stripMailto(parsed.value)
        cur.organizer = parsed.params.CN ? `${parsed.params.CN} <${addr}>` : addr
        break
      }
      case 'ATTENDEE': {
        cur.attendees.push({
          email: stripMailto(parsed.value),
          name: parsed.params.CN || undefined,
          partStat: parsed.params.PARTSTAT || undefined,
        })
        break
      }
    }
  }

  return events
}

