import { motion, AnimatePresence } from 'framer-motion'
import { Archive, ArchiveRestore, Inbox, Paperclip, Star } from 'lucide-react'
import { cn, formatRelativeTime, senderInitial, extractDisplayName } from '@/lib/utils'
import type { Email } from '@/types'

interface Props {
  emails: Email[]
  selectedId: string | null
  onSelect: (email: Email) => void
  selectedIds?: Set<string>
  onToggleSelect?: (id: string) => void
  onToggleStar?: (email: Email) => void
  onToggleArchive?: (email: Email) => void
  showMailboxBadge?: boolean
  mailboxLabels?: Record<string, string>
  threadCounts?: Record<string, number>
  threadUnreadCounts?: Record<string, number>
  threadTags?: Record<string, string[]>
  threadParticipants?: Record<string, string>
  emptyTitle?: string
  emptyDescription?: string
}

export function EmailList({
  emails,
  selectedId,
  onSelect,
  selectedIds,
  onToggleSelect,
  onToggleStar,
  onToggleArchive,
  showMailboxBadge = false,
  mailboxLabels,
  threadCounts,
  threadUnreadCounts,
  threadTags,
  threadParticipants,
  emptyTitle = 'Inbox is empty',
  emptyDescription = 'Emails sent to your address appear here instantly, no refresh needed.',
}: Props) {
  if (emails.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center flex-1 py-12 px-6 text-center select-none bg-mesh">
        <div className="relative mb-5">
          <div className="size-16 rounded-2xl bg-surface-2/90 border border-border flex items-center justify-center shadow-lg">
            <Inbox className="size-7 text-muted" />
          </div>
          <span className="absolute -top-1 -right-1 size-3.5 rounded-full bg-emerald-500 border-2 border-surface-1 animate-pulse" />
        </div>
        <p className="text-sm font-semibold text-primary mb-1.5">{emptyTitle}</p>
        <p className="text-xs text-muted max-w-[230px] leading-relaxed text-balance">
          {emptyDescription}
        </p>
      </div>
    )
  }

  const anySelected = (selectedIds?.size ?? 0) > 0

  return (
    <div className="flex-1 overflow-y-auto scroll-pane">
      <AnimatePresence initial={false}>
        {emails.map((email, i) => (
          <EmailRow
            key={email.id}
            email={email}
            index={i}
            selected={email.id === selectedId}
            checked={selectedIds?.has(email.id) ?? false}
            showCheckbox={anySelected}
            onSelect={onSelect}
            onToggleSelect={onToggleSelect}
            onToggleStar={onToggleStar}
            onToggleArchive={onToggleArchive}
            aliasBadge={showMailboxBadge ? (mailboxLabels?.[email.mailboxId] || email.mailboxLabel || email.to) : undefined}
            threadCount={threadCounts?.[email.id]}
            threadUnreadCount={threadUnreadCounts?.[email.id]}
            rowTags={threadTags?.[email.id] ?? email.tags}
            participantLabel={threadParticipants?.[email.id]}
          />
        ))}
      </AnimatePresence>
      {emails.length > 0 && (
        <div className="px-3 py-2 text-[10px] text-muted text-center border-t border-border-subtle">
          {emails.length} {threadCounts ? 'conversation' : 'email'}{emails.length !== 1 ? 's' : ''}
        </div>
      )}
    </div>
  )
}

function EmailRow({
  email,
  index,
  selected,
  checked,
  showCheckbox,
  onSelect,
  onToggleSelect,
  onToggleStar,
  onToggleArchive,
  aliasBadge,
  threadCount,
  threadUnreadCount,
  rowTags,
  participantLabel,
}: {
  email: Email
  index: number
  selected: boolean
  checked: boolean
  showCheckbox: boolean
  onSelect: (email: Email) => void
  onToggleSelect?: (id: string) => void
  onToggleStar?: (email: Email) => void
  onToggleArchive?: (email: Email) => void
  aliasBadge?: string
  threadCount?: number
  threadUnreadCount?: number
  rowTags?: string[]
  participantLabel?: string
}) {
  const isSent = Boolean(email.isSent)
  const displayName = participantLabel || (isSent ? `To: ${extractDisplayName(email.to) || email.to || '(no recipient)'}` : (extractDisplayName(email.from) || email.from))
  const initial = senderInitial(isSent ? (email.to || email.from) : email.from)
  const hasAttachments = (email.attachments?.length ?? 0) > 0
  const isStarred = Boolean(email.isStarred)
  const isArchived = Boolean(email.isArchived)
  const hasUnread = threadUnreadCount !== undefined ? threadUnreadCount > 0 : !email.isRead
  const visibleTags = (rowTags ?? []).slice(0, 3)
  const extraTagCount = Math.max(0, (rowTags?.length ?? 0) - 3)

  return (
    <motion.div
      initial={{ opacity: 0, y: 4 }}
      animate={{ opacity: 1, y: 0 }}
      exit={{ opacity: 0, height: 0, overflow: 'hidden' }}
      transition={{ delay: Math.min(index * 0.035, 0.25), duration: 0.18, ease: 'easeOut' }}
      className={cn(
        'w-full px-3.5 py-3 flex items-start gap-3 transition-all duration-150 group touch-target',
        'border-b border-border-subtle',
        checked
          ? 'bg-emerald-500/10 border-l-[3px] border-l-emerald-500'
          : selected
            ? 'bg-emerald-500/[0.07] border-l-[3px] border-l-emerald-500'
            : 'border-l-[3px] border-l-transparent hover:bg-surface-2/60',
      )}
    >
      {/* Avatar / Selection checkbox slot */}
      <div className="relative size-9 shrink-0 flex items-center justify-center mt-0.5">
        <div
          className={cn(
            'size-9 rounded-full flex items-center justify-center transition-opacity shadow-sm',
            'text-xs font-bold uppercase tracking-wider',
            'bg-gradient-to-br ring-2 ring-surface-1',
            avatarGradient(initial),
            onToggleSelect && (showCheckbox || checked ? 'opacity-0' : 'group-hover:opacity-0'),
          )}
          aria-hidden="true"
        >
          {initial}
        </div>
        {onToggleSelect && (
          <label
            className={cn(
              'absolute inset-0 flex items-center justify-center rounded-full cursor-pointer transition-opacity',
              showCheckbox || checked ? 'opacity-100' : 'opacity-0 group-hover:opacity-100 focus-within:opacity-100',
            )}
          >
            <input
              type="checkbox"
              checked={checked}
              onChange={() => onToggleSelect(email.id)}
              aria-label={`Select email ${email.subject || displayName}`}
              className="size-4 accent-emerald-500 rounded cursor-pointer"
            />
          </label>
        )}
      </div>

      {/* Main row button */}
      <button
        type="button"
        onClick={() => onSelect(email)}
        className="min-w-0 flex-1 py-px text-left"
      >
        <div className="flex items-center justify-between gap-2 mb-0.5">
          <div className="flex items-center gap-1.5 min-w-0">
            <span
              className={cn(
                'text-[12.5px] truncate leading-tight',
                hasUnread ? 'text-primary font-semibold' : 'text-secondary font-medium',
              )}
            >
              {displayName}
            </span>
            {isSent && (
              <span className="text-[9px] font-semibold uppercase tracking-wide px-1.5 py-px rounded bg-emerald-500/12 text-emerald-400 border border-emerald-500/25 shrink-0">
                Sent
              </span>
            )}
            {threadCount && threadCount > 1 && (
              <span
                className="text-[10px] font-mono tabular-nums px-1.5 py-px rounded-full bg-surface-2 border border-border-subtle text-secondary shrink-0"
                title={`${threadCount} messages in thread`}
              >
                {threadCount}
              </span>
            )}
          </div>
          <span className="text-[10px] text-muted tabular-nums shrink-0">
            {formatRelativeTime(email.receivedAt)}
          </span>
        </div>

        <div className="flex items-center gap-1.5">
          {hasUnread && (
            <span className="size-[5px] rounded-full bg-emerald-400 shrink-0 mt-px" aria-label="unread" />
          )}
          <p
            className={cn(
              'text-[11px] truncate leading-snug flex-1',
              hasUnread ? 'text-secondary font-medium' : 'text-muted',
            )}
          >
            {email.subject || '(no subject)'}
          </p>
          {hasAttachments && (
            <Paperclip className="size-2.5 text-muted shrink-0 ml-auto" aria-label="has attachments" />
          )}
        </div>

        {(aliasBadge || visibleTags.length > 0) && (
          <div className="mt-1 flex flex-wrap items-center gap-1">
            {aliasBadge && (
              <span className="inline-block max-w-full truncate rounded px-1.5 py-0.5 text-[9px] font-medium font-mono bg-surface-2 text-muted border border-border-subtle">
                {isSent ? 'from' : 'to'} {aliasBadge}
              </span>
            )}
            {visibleTags.map(tag => (
              <span
                key={tag}
                className="inline-block rounded px-1.5 py-0.5 text-[9px] font-medium bg-emerald-500/10 text-emerald-600 dark:text-emerald-300 border border-emerald-500/20"
              >
                {tag}
              </span>
            ))}
            {extraTagCount > 0 && (
              <span className="text-[9px] text-muted font-mono">+{extraTagCount}</span>
            )}
          </div>
        )}
      </button>

      {/* Row action buttons (Star + Archive) */}
      {(onToggleStar || onToggleArchive) && (
        <div className="flex flex-col items-center gap-1 shrink-0 pt-0.5">
          {onToggleStar && (
            <button
              type="button"
              onClick={() => onToggleStar(email)}
              className={cn(
                'p-1 rounded-lg transition-colors',
                isStarred
                  ? 'text-amber-400'
                  : 'text-muted opacity-70 sm:opacity-0 sm:group-hover:opacity-100 focus:opacity-100 hover:text-amber-400 hover:bg-surface-2',
              )}
              aria-label={isStarred ? 'Unstar' : 'Star'}
              title={isStarred ? 'Unstar' : 'Star'}
            >
              <Star className={cn('size-3.5', isStarred && 'fill-amber-400')} />
            </button>
          )}
          {onToggleArchive && (
            <button
              type="button"
              onClick={() => onToggleArchive(email)}
              className={cn(
                'p-1 rounded-lg transition-colors',
                isArchived
                  ? 'text-emerald-400 opacity-85 hover:opacity-100'
                  : 'text-muted opacity-70 sm:opacity-0 sm:group-hover:opacity-100 focus:opacity-100 hover:text-primary hover:bg-surface-2',
              )}
              aria-label={isArchived ? 'Move to Inbox' : 'Archive'}
              title={isArchived ? 'Restore to Inbox' : 'Archive'}
            >
              {isArchived
                ? <ArchiveRestore className="size-3.5" />
                : <Archive className="size-3.5" />}
            </button>
          )}
        </div>
      )}
    </motion.div>
  )
}

function avatarGradient(letter: string): string {
  const palettes = [
    'from-violet-700 to-indigo-600 text-violet-100',
    'from-blue-700 to-sky-600 text-blue-100',
    'from-emerald-700 to-teal-600 text-emerald-100',
    'from-amber-600 to-orange-600 text-amber-100',
    'from-rose-700 to-pink-600 text-rose-100',
    'from-fuchsia-700 to-purple-600 text-fuchsia-100',
    'from-cyan-700 to-blue-600 text-cyan-100',
  ]
  return palettes[letter.charCodeAt(0) % palettes.length]
}
