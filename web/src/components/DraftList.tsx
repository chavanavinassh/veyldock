import { FileEdit, Paperclip, Trash2 } from 'lucide-react'
import { formatRelativeTime } from '@/lib/utils'
import type { Draft } from '@/types'

interface Props {
  drafts: Draft[]
  loading?: boolean
  onSelectDraft: (draft: Draft) => void
  onDeleteDraft: (id: string) => void
}

export function DraftList({ drafts, loading = false, onSelectDraft, onDeleteDraft }: Props) {
  if (loading && drafts.length === 0) {
    return (
      <div className="flex-1 overflow-hidden">
        {[...Array(4)].map((_, i) => (
          <div key={i} className="flex gap-2.5 px-3.5 py-3 border-b border-border animate-pulse">
            <div className="size-9 rounded-full bg-surface-3 shrink-0" />
            <div className="flex-1 space-y-1.5 py-px">
              <div className="h-2.5 bg-surface-3 rounded-full w-32" />
              <div className="h-2 bg-surface-2 rounded-full w-48" />
            </div>
          </div>
        ))}
      </div>
    )
  }

  if (drafts.length === 0) {
    return (
      <div className="flex flex-col items-center justify-center flex-1 py-12 px-6 text-center select-none bg-mesh">
        <div className="size-16 rounded-2xl bg-surface-2/90 border border-border flex items-center justify-center shadow-lg mb-5">
          <FileEdit className="size-7 text-muted" />
        </div>
        <p className="text-sm font-semibold text-primary mb-1.5">No saved drafts</p>
        <p className="text-xs text-muted max-w-[230px] leading-relaxed text-balance">
          Unfinished messages and replies auto-save here so you can finish them anytime.
        </p>
      </div>
    )
  }

  return (
    <div className="flex-1 overflow-y-auto scroll-pane">
      {drafts.map(draft => {
        const recipients = [...(draft.to ?? []), ...(draft.cc ?? []), ...(draft.bcc ?? [])]
        const toLabel = recipients.length > 0 ? `To: ${recipients.join(', ')}` : '(no recipient)'
        const snippet = draft.bodyText?.trim().slice(0, 90) || '(empty message)'
        const attCount = draft.attachments?.length ?? 0

        return (
          <div
            key={draft.id}
            className="w-full px-3.5 py-3 flex items-start gap-3 border-b border-border-subtle border-l-[3px] border-l-transparent hover:bg-surface-2/60 transition-colors group"
          >
            <div className="size-9 rounded-full bg-amber-500/15 border border-amber-500/30 text-amber-400 flex items-center justify-center shrink-0 mt-0.5">
              <FileEdit className="size-4" />
            </div>

            <button
              type="button"
              onClick={() => onSelectDraft(draft)}
              className="min-w-0 flex-1 text-left py-px"
            >
              <div className="flex items-center justify-between gap-2 mb-0.5">
                <div className="flex items-center gap-1.5 min-w-0">
                  <span className="text-[10px] font-semibold uppercase tracking-wide px-1.5 py-px rounded bg-amber-500/15 text-amber-400 border border-amber-500/25 shrink-0">
                    Draft
                  </span>
                  <span className="text-[12.5px] font-medium text-primary truncate">
                    {toLabel}
                  </span>
                </div>
                <span className="text-[10px] text-muted tabular-nums shrink-0">
                  {formatRelativeTime(draft.updatedAt)}
                </span>
              </div>

              <div className="flex items-center gap-1.5">
                <p className="text-[11px] font-medium text-secondary truncate flex-1">
                  {draft.subject || '(no subject)'}
                </p>
                {attCount > 0 && (
                  <span className="inline-flex items-center gap-0.5 text-[10px] text-muted shrink-0">
                    <Paperclip className="size-2.5" />
                    {attCount}
                  </span>
                )}
              </div>

              <p className="text-[10.5px] text-muted truncate mt-0.5">{snippet}</p>
            </button>

            <button
              type="button"
              onClick={() => onDeleteDraft(draft.id)}
              title="Discard draft"
              aria-label={`Discard draft ${draft.subject || toLabel}`}
              className="p-1.5 rounded-lg text-muted opacity-75 sm:opacity-0 sm:group-hover:opacity-100 focus:opacity-100 hover:text-red-400 hover:bg-red-950/30 transition-colors shrink-0"
            >
              <Trash2 className="size-3.5" />
            </button>
          </div>
        )
      })}
      <div className="px-3 py-2 text-[10px] text-muted text-center border-t border-border-subtle">
        {drafts.length} draft{drafts.length !== 1 ? 's' : ''}
      </div>
    </div>
  )
}
