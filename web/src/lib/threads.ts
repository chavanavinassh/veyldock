import { extractDisplayName } from '@/lib/utils'
import type { Email } from '@/types'

export interface EmailThread {
  id: string
  messages: Email[]
  latest: Email
  unreadCount: number
  hasStarred: boolean
  hasAttachments: boolean
  tags: string[]
  participants: string[]
}

/** Extracts a lowercased Message-ID token without angle brackets. */
export function normalizeMessageId(raw?: string): string {
  if (!raw) return ''
  const s = raw.trim().toLowerCase()
  const bracketed = s.match(/<([^>]+)>/)
  return (bracketed ? bracketed[1] : s).replace(/^<|>$/g, '').trim()
}

function getHeaderCI(headers: Record<string, string> | undefined, name: string): string {
  if (!headers) return ''
  const target = name.toLowerCase()
  for (const [k, v] of Object.entries(headers)) {
    if (k.toLowerCase() === target) return v
  }
  return ''
}

/** Collects all normalized thread identifiers (Message-ID, In-Reply-To, References) for an email. */
export function extractThreadKeys(email: Email): string[] {
  const keys: string[] = []
  const seen = new Set<string>()
  const push = (val: string) => {
    const k = normalizeMessageId(val)
    if (k && !seen.has(k)) {
      seen.add(k)
      keys.push(k)
    }
  }

  if (email.threadId) push(email.threadId)
  if (email.messageId) push(email.messageId)
  push(getHeaderCI(email.headers, 'message-id'))
  push(getHeaderCI(email.headers, 'in-reply-to'))

  const refs = getHeaderCI(email.headers, 'references')
  if (refs) {
    for (const part of refs.split(/\s+/)) {
      push(part)
    }
  }
  return keys
}

/**
 * Groups emails into conversation threads using server threadId and
 * RFC-5322 Message-ID / In-Reply-To / References headers, sorted newest first.
 */
export function groupEmailThreads(emails: Email[]): EmailThread[] {
  if (emails.length === 0) return []
  const n = emails.length
  const parent = Array.from({ length: n }, (_, i) => i)

  const find = (x: number): number => {
    while (parent[x] !== x) {
      parent[x] = parent[parent[x]]
      x = parent[x]
    }
    return x
  }
  const union = (a: number, b: number) => {
    const ra = find(a)
    const rb = find(b)
    if (ra !== rb) parent[rb] = ra
  }

  const keyOwner = new Map<string, number>()
  for (let i = 0; i < n; i++) {
    const keys = extractThreadKeys(emails[i])
    for (const k of keys) {
      const existing = keyOwner.get(k)
      if (existing !== undefined) {
        union(existing, i)
      } else {
        keyOwner.set(k, i)
      }
    }
  }

  const groups = new Map<number, Email[]>()
  for (let i = 0; i < n; i++) {
    const root = find(i)
    const list = groups.get(root)
    if (list) list.push(emails[i])
    else groups.set(root, [emails[i]])
  }

  const threads: EmailThread[] = []
  for (const msgs of groups.values()) {
    // Chronological order oldest -> newest inside thread
    const sorted = [...msgs].sort(
      (a, b) => new Date(a.receivedAt).getTime() - new Date(b.receivedAt).getTime(),
    )
    const latest = sorted[sorted.length - 1]
    const participants: string[] = []
    const seenParticipants = new Set<string>()
    const tags: string[] = []
    const seenTags = new Set<string>()
    let unreadCount = 0
    let hasStarred = false
    let hasAttachments = false

    for (const m of sorted) {
      if (!m.isRead) unreadCount++
      if (m.isStarred) hasStarred = true
      if ((m.attachments?.length ?? 0) > 0) hasAttachments = true

      const senderName = extractDisplayName(m.from) || m.from || 'Unknown'
      const lowSender = senderName.toLowerCase()
      if (!seenParticipants.has(lowSender)) {
        seenParticipants.add(lowSender)
        participants.push(senderName)
      }
      for (const t of m.tags ?? []) {
        const lowTag = t.toLowerCase()
        if (t && !seenTags.has(lowTag)) {
          seenTags.add(lowTag)
          tags.push(t)
        }
      }
    }

    threads.push({
      id: latest.threadId || normalizeMessageId(latest.messageId) || latest.id,
      messages: sorted,
      latest,
      unreadCount,
      hasStarred,
      hasAttachments,
      tags,
      participants,
    })
  }

  return threads.sort(
    (a, b) => new Date(b.latest.receivedAt).getTime() - new Date(a.latest.receivedAt).getTime(),
  )
}
