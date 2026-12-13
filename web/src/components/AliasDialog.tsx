import { useEffect, useId, useRef, useState } from 'react'
import { Loader2, PauseCircle, PlayCircle, Tag, Trash2, UserPlus, Users, X } from 'lucide-react'
import { toast } from 'sonner'
import { addMailboxMember, listMailboxMembers, removeMailboxMember } from '@/api/client'
import { cn } from '@/lib/utils'
import type { Mailbox, MailboxMember } from '@/types'

interface Props {
  open: boolean
  mailbox: Mailbox | null
  saving?: boolean
  onSave: (patch: { label: string; notes: string; signature: string; isPaused: boolean }) => Promise<void>
  onClose: () => void
}

/**
 * Native <dialog> modal for editing an alias's friendly label, notes, signature, and pause state.
 */
export function AliasDialog({ open, mailbox, saving = false, onSave, onClose }: Props) {
  const dialogRef = useRef<HTMLDialogElement>(null)
  const labelInputRef = useRef<HTMLInputElement>(null)
  const titleId = useId()
  const labelId = useId()
  const notesId = useId()
  const signatureId = useId()
  const sigHelpId = useId()

  const [label, setLabel] = useState('')
  const [notes, setNotes] = useState('')
  const [signature, setSignature] = useState('')
  const [isPaused, setIsPaused] = useState(false)

  // Shared team mailbox collaborators state
  const [members, setMembers] = useState<MailboxMember[]>([])
  const [membersLoading, setMembersLoading] = useState(false)
  const [shareUsername, setShareUsername] = useState('')
  const [shareRole, setShareRole] = useState<'editor' | 'viewer'>('editor')
  const [sharingBusy, setSharingBusy] = useState(false)
  const memberInputId = useId()
  const memberRoleId = useId()

  const isOwner = !mailbox?.accessRole || mailbox.accessRole === 'owner'
  const isViewer = mailbox?.accessRole === 'viewer'
  const canShare = Boolean(mailbox?.userId)

  useEffect(() => {
    if (open && mailbox) {
      setLabel(mailbox.label ?? '')
      setNotes(mailbox.notes ?? '')
      setSignature(mailbox.signature ?? '')
      setIsPaused(Boolean(mailbox.isPaused))
      setShareUsername('')
      if (mailbox.userId) {
        setMembersLoading(true)
        void listMailboxMembers(mailbox.address)
          .then(res => setMembers(res.members ?? []))
          .catch(() => setMembers([]))
          .finally(() => setMembersLoading(false))
      } else {
        setMembers([])
      }
    }
  }, [open, mailbox])

  async function handleAddMember() {
    if (!mailbox || !shareUsername.trim()) return
    setSharingBusy(true)
    try {
      const res = await addMailboxMember(mailbox.address, shareUsername.trim(), shareRole)
      setMembers(prev => {
        const filtered = prev.filter(m => m.userId !== res.member.userId)
        return [...filtered, res.member]
      })
      setShareUsername('')
      toast.success(`Shared with @${res.member.username}`)
    } catch (e) {
      toast.error(e instanceof Error ? e.message : 'Failed to add collaborator')
    } finally {
      setSharingBusy(false)
    }
  }

  async function handleRemoveMember(userId: string, uname: string) {
    if (!mailbox) return
    try {
      await removeMailboxMember(mailbox.address, userId)
      setMembers(prev => prev.filter(m => m.userId !== userId))
      toast.success(`Removed @${uname}`)
    } catch (e) {
      toast.error(e instanceof Error ? e.message : 'Failed to remove collaborator')
    }
  }

  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg) return
    if (open && !dlg.open) {
      dlg.showModal()
      labelInputRef.current?.focus()
    } else if (!open && dlg.open) {
      dlg.close()
    }
  }, [open])

  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg || 'closedBy' in HTMLDialogElement.prototype) return
    const outside = (e: PointerEvent) => {
      const r = dlg.getBoundingClientRect()
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom
    }
    let pressedOutside = false
    const onDown = (e: PointerEvent) => { pressedOutside = outside(e) }
    const onUp = (e: PointerEvent) => { if (pressedOutside && outside(e)) onClose() }
    dlg.addEventListener('pointerdown', onDown)
    dlg.addEventListener('pointerup', onUp)
    return () => {
      dlg.removeEventListener('pointerdown', onDown)
      dlg.removeEventListener('pointerup', onUp)
    }
  }, [onClose])

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    await onSave({
      label: label.trim(),
      notes: notes.trim(),
      signature: signature.trim(),
      isPaused,
    })
  }

  return (
    <dialog
      ref={dialogRef}
      aria-labelledby={titleId}
      onCancel={e => {
        e.preventDefault()
        onClose()
      }}
      {...({ closedby: 'any' } as Record<string, unknown>)}
      className="mt-dialog"
    >
      <form
        onSubmit={e => void handleSubmit(e)}
        className="bg-surface-1 border border-border rounded-2xl p-5 shadow-2xl space-y-4"
      >
        <div className="flex items-start gap-3">
          <div className="size-9 rounded-xl bg-emerald-500/15 text-emerald-400 flex items-center justify-center shrink-0">
            <Tag className="size-4" />
          </div>
          <div className="flex-1 min-w-0">
            <h1 id={titleId} className="text-sm font-semibold text-primary leading-snug">
              Alias Settings
            </h1>
            {mailbox && (
              <p className="text-[11px] font-mono text-muted truncate mt-0.5">
                {mailbox.address}
              </p>
            )}
          </div>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close dialog"
            className="icon-btn size-7 shrink-0"
          >
            <X className="size-3.5" />
          </button>
        </div>

        <div className="space-y-3">
          <div>
            <label htmlFor={labelId} className="block text-[11px] font-medium text-secondary mb-1">
              Label
            </label>
            <input
              ref={labelInputRef}
              id={labelId}
              type="text"
              value={label}
              onChange={e => setLabel(e.target.value)}
              maxLength={60}
              placeholder="e.g. Shopping, Banking, Newsletters"
              className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
          </div>

          <div>
            <label htmlFor={notesId} className="block text-[11px] font-medium text-secondary mb-1">
              Notes
            </label>
            <textarea
              id={notesId}
              rows={2}
              value={notes}
              onChange={e => setNotes(e.target.value)}
              maxLength={500}
              placeholder="Optional note (e.g. used for receipts or trial signups)"
              className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50 resize-none"
            />
          </div>

          <div>
            <label htmlFor={signatureId} className="block text-[11px] font-medium text-secondary mb-1">
              Email Signature
            </label>
            <p id={sigHelpId} className="text-[10px] text-muted mb-1">
              Inserted automatically when composing or replying from this alias.
            </p>
            <textarea
              id={signatureId}
              rows={3}
              value={signature}
              onChange={e => setSignature(e.target.value)}
              maxLength={2000}
              aria-describedby={sigHelpId}
              placeholder={'Best regards,\nYour Alias Name'}
              className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50 resize-y"
            />
          </div>

          <div className="flex items-center justify-between gap-3 rounded-xl border border-border bg-surface-0 px-3 py-2.5">
            <div className="min-w-0">
              <div className="text-xs font-medium text-primary flex items-center gap-1.5">
                {isPaused ? (
                  <PauseCircle className="size-3.5 text-amber-400 shrink-0" />
                ) : (
                  <PlayCircle className="size-3.5 text-emerald-400 shrink-0" />
                )}
                <span>{isPaused ? 'Receiving paused' : 'Receiving active'}</span>
              </div>
              <p className="text-[11px] text-muted mt-0.5 leading-snug">
                {isPaused
                  ? 'New incoming SMTP emails are rejected (550). Existing emails stay readable.'
                  : 'Incoming emails for this alias are accepted normally.'}
              </p>
            </div>
            <button
              type="button"
              role="switch"
              aria-checked={isPaused}
              disabled={isViewer}
              onClick={() => setIsPaused(v => !v)}
              className={cn(
                'px-2.5 py-1 rounded-lg text-[11px] font-semibold border transition-colors shrink-0 disabled:opacity-40',
                isPaused
                  ? 'bg-amber-500/15 text-amber-400 border-amber-500/30 hover:bg-amber-500/25'
                  : 'bg-surface-2 text-secondary border-border hover:text-primary',
              )}
            >
              {isPaused ? 'Resume' : 'Pause'}
            </button>
          </div>

          {canShare && (
            <div className="rounded-xl border border-border bg-surface-0 p-3 space-y-2.5">
              <div className="flex items-center justify-between gap-2">
                <span className="text-xs font-medium text-primary flex items-center gap-1.5">
                  <Users className="size-3.5 text-emerald-400" />
                  Team Sharing &amp; Collaborators
                </span>
                {isViewer && (
                  <span className="text-[10px] font-semibold px-1.5 py-0.5 rounded bg-surface-2 text-muted border border-border">
                    Read-only Viewer
                  </span>
                )}
              </div>

              {isOwner && (
                <div className="flex flex-wrap items-end gap-1.5">
                  <div className="flex-1 min-w-[120px]">
                    <label htmlFor={memberInputId} className="sr-only">Collaborator username</label>
                    <input
                      id={memberInputId}
                      type="text"
                      spellCheck={false}
                      autoCapitalize="none"
                      value={shareUsername}
                      onChange={e => setShareUsername(e.target.value)}
                      onKeyDown={e => {
                        if (e.key === 'Enter') {
                          e.preventDefault()
                          void handleAddMember()
                        }
                      }}
                      placeholder="Add @username…"
                      className="w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                    />
                  </div>
                  <div>
                    <label htmlFor={memberRoleId} className="sr-only">Permission role</label>
                    <select
                      id={memberRoleId}
                      value={shareRole}
                      onChange={e => setShareRole(e.target.value === 'viewer' ? 'viewer' : 'editor')}
                      className="bg-surface-1 border border-border rounded-lg px-2 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
                    >
                      <option value="editor">Editor</option>
                      <option value="viewer">Viewer</option>
                    </select>
                  </div>
                  <button
                    type="button"
                    disabled={sharingBusy || !shareUsername.trim()}
                    onClick={() => void handleAddMember()}
                    className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-40 text-white text-xs font-semibold transition-colors"
                  >
                    {sharingBusy ? <Loader2 className="size-3 animate-spin" /> : <UserPlus className="size-3" />}
                    Share
                  </button>
                </div>
              )}

              {membersLoading ? (
                <p className="text-[11px] text-muted">Loading team members…</p>
              ) : members.length === 0 ? (
                <p className="text-[11px] text-muted">
                  Not shared with anyone yet. Add another user as Editor (send &amp; organize) or Viewer (read-only).
                </p>
              ) : (
                <ul className="divide-y divide-border rounded-lg border border-border bg-surface-1">
                  {members.map(m => (
                    <li key={m.userId} className="flex items-center justify-between gap-2 px-2.5 py-1.5 text-xs">
                      <div className="min-w-0 truncate">
                        <span className="font-medium text-primary">@{m.username}</span>
                        {m.displayName && m.displayName !== m.username && (
                          <span className="text-muted ml-1">({m.displayName})</span>
                        )}
                      </div>
                      <div className="flex items-center gap-1.5 shrink-0">
                        <span className="px-1.5 py-0.5 rounded bg-surface-2 border border-border text-[10px] font-mono uppercase text-secondary">
                          {m.role}
                        </span>
                        {isOwner && (
                          <button
                            type="button"
                            onClick={() => void handleRemoveMember(m.userId, m.username)}
                            aria-label={`Remove ${m.username}`}
                            className="p-1 rounded text-muted hover:text-red-400 transition-colors"
                          >
                            <Trash2 className="size-3" />
                          </button>
                        )}
                      </div>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          )}
        </div>

        <div className="flex items-center justify-end gap-2 pt-1">
          <button
            type="button"
            onClick={onClose}
            disabled={saving}
            className="px-3.5 py-2 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
          >
            Cancel
          </button>
          <button
            type="submit"
            disabled={saving || isViewer}
            className="px-3.5 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-semibold transition-colors"
          >
            {saving ? 'Saving…' : 'Save changes'}
          </button>
        </div>
      </form>
    </dialog>
  )
}
