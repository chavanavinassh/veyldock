import { extractBareAddress } from '@/lib/compose'
import type { MailboxTab } from '@/hooks/useMailboxTabs'
import type { BulkEmailAction, Email, EmailFlagsPatch, Mailbox } from '@/types'

/** Returns the friendly alias label if set, falling back to localPart. */
export function getAliasDisplayLabel(mailbox?: Mailbox | null): string {
  if (!mailbox) return ''
  return mailbox.label?.trim() || mailbox.localPart
}

/** Applies a partial EmailFlagsPatch (including tag/trash updates) cleanly without mutating inputs. */
export function applyFlagsPatch(
  emails: Email[],
  ids: Iterable<string>,
  patch: EmailFlagsPatch,
): Email[] {
  const idSet = ids instanceof Set ? ids : new Set(ids)
  if (idSet.size === 0) return emails
  return emails.map(e => {
    if (!idSet.has(e.id)) return e
    let nextTags = patch.tags !== undefined ? [...patch.tags] : [...(e.tags ?? [])]
    if (patch.addTag) {
      const add = patch.addTag.trim()
      if (add && !nextTags.some(t => t.toLowerCase() === add.toLowerCase())) {
        nextTags.push(add)
      }
    }
    if (patch.removeTag) {
      const rem = patch.removeTag.trim().toLowerCase()
      nextTags = nextTags.filter(t => t.toLowerCase() !== rem)
    }
    return {
      ...e,
      ...(patch.isRead !== undefined ? { isRead: patch.isRead } : {}),
      ...(patch.isStarred !== undefined ? { isStarred: patch.isStarred } : {}),
      ...(patch.isArchived !== undefined ? { isArchived: patch.isArchived } : {}),
      ...(patch.isTrashed !== undefined ? { isTrashed: patch.isTrashed } : {}),
      ...((patch.tags !== undefined || patch.addTag || patch.removeTag) ? { tags: nextTags } : {}),
    }
  })
}

/** Translates a bulk action name into its equivalent EmailFlagsPatch (or null for permanent delete). */
export function flagsPatchForBulkAction(action: BulkEmailAction, tag?: string): EmailFlagsPatch | null {
  switch (action) {
    case 'read':      return { isRead: true }
    case 'unread':    return { isRead: false }
    case 'star':      return { isStarred: true }
    case 'unstar':    return { isStarred: false }
    case 'archive':   return { isArchived: true }
    case 'unarchive': return { isArchived: false }
    case 'trash':     return { isTrashed: true }
    case 'untrash':   return { isTrashed: false }
    case 'tag':       return tag ? { addTag: tag } : null
    case 'untag':     return tag ? { removeTag: tag } : null
    case 'delete':    return null
  }
}

/** Matches an email against a free-text query across headers, body, alias label, tags, and attachment names. */
export function matchesEmailSearch(
  email: Email,
  query: string,
  mailboxLabels?: Record<string, string>,
): boolean {
  const q = query.trim().toLowerCase()
  if (!q) return true
  const aliasLabel = mailboxLabels?.[email.mailboxId] || email.mailboxLabel || ''
  return Boolean(
    email.subject?.toLowerCase().includes(q) ||
    email.from?.toLowerCase().includes(q) ||
    email.to?.toLowerCase().includes(q) ||
    aliasLabel.toLowerCase().includes(q) ||
    email.bodyText?.toLowerCase().includes(q) ||
    email.tags?.some(t => t.toLowerCase().includes(q)) ||
    email.attachments?.some(a => a.filename.toLowerCase().includes(q)),
  )
}

/**
 * Merges emails from open tabs and optional server-wide user emails into a
 * deduplicated list sorted newest-first, enriching each item with mailboxLabel
 * when a matching tab or email field provides it.
 */
export function mergeAllInboxEmails(
  tabs: MailboxTab[],
  serverEmails: Email[] = [],
): Email[] {
  const labelByMailboxId = new Map<string, string>()
  for (const tab of tabs) {
    if (tab.mailbox) {
      const lbl = getAliasDisplayLabel(tab.mailbox)
      if (lbl) labelByMailboxId.set(tab.mailbox.id, lbl)
    }
  }

  const merged = new Map<string, Email>()

  const upsert = (email: Email) => {
    const existing = merged.get(email.id)
    const derivedLabel =
      email.mailboxLabel?.trim() ||
      labelByMailboxId.get(email.mailboxId) ||
      existing?.mailboxLabel ||
      undefined
    const next: Email = {
      ...existing,
      ...email,
      ...(derivedLabel ? { mailboxLabel: derivedLabel } : {}),
    }
    merged.set(email.id, next)
  }

  for (const email of serverEmails) {
    upsert(email)
  }
  for (const tab of tabs) {
    for (const email of tab.emails) {
      upsert(email)
    }
  }

  return Array.from(merged.values()).sort(
    (a, b) => new Date(b.receivedAt).getTime() - new Date(a.receivedAt).getTime(),
  )
}

/** Resolves the owning mailbox address for a given email across all tabs. */
export function resolveEmailMailboxAddress(
  email: Email | null | undefined,
  tabs: MailboxTab[],
  fallbackAddress = '',
): string {
  if (!email) return fallbackAddress
  const byId = tabs.find(t => t.mailbox?.id === email.mailboxId)?.mailbox?.address
  if (byId) return byId
  if (email.isSent && email.from) return extractBareAddress(email.from)
  if (email.to) return email.to
  return fallbackAddress
}

/** Resolves the owning tab id for an email, or fallbackTabId if not currently open as a tab. */
export function findTabIdForEmail(
  email: Email,
  tabs: MailboxTab[],
  fallbackTabId = '',
): string {
  const addr = email.to?.toLowerCase()
  const match = tabs.find(
    t => t.mailbox?.id === email.mailboxId || (addr && t.mailbox?.address?.toLowerCase() === addr),
  )
  return match?.id ?? fallbackTabId
}
