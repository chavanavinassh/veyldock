import { useEffect, useId, useMemo, useRef, useState } from 'react'
import {
  Calendar, Check, Clock, Copy, Download, FileCode, FileText,
  Loader2, MapPin, Maximize2, Minimize2, User, Users, X,
} from 'lucide-react'
import { toast } from 'sonner'
import { fetchAttachmentBlob, downloadAttachment } from '@/api/client'
import {
  classifyAttachment, formatPreviewText, parseIcsEvents,
  type AttachmentPreviewKind,
} from '@/lib/attachments'
import { cn, formatBytes } from '@/lib/utils'
import type { Attachment } from '@/types'

interface Props {
  attachment: Attachment
  mailboxAddress: string
  emailId: string
  onClose: () => void
}

/**
 * Renders inline previews for PDF, images, .txt/.json, and .ics calendar invites
 * right inside the email detail pane, with an optional native <dialog> zoom modal.
 */
export function AttachmentPreviewPanel({
  attachment,
  mailboxAddress,
  emailId,
  onClose,
}: Props) {
  const kind: AttachmentPreviewKind = useMemo(
    () => classifyAttachment(attachment),
    [attachment],
  )
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [blobUrl, setBlobUrl] = useState<string | null>(null)
  const [textContent, setTextContent] = useState('')
  const [showRawIcs, setShowRawIcs] = useState(false)
  const [copied, setCopied] = useState(false)
  const [modalOpen, setModalOpen] = useState(false)

  const dialogRef = useRef<HTMLDialogElement>(null)
  const closeModalBtnRef = useRef<HTMLButtonElement>(null)
  const modalTitleId = useId()

  useEffect(() => {
    let cancelled = false
    let createdUrl: string | null = null
    setLoading(true)
    setError('')
    setShowRawIcs(false)
    setBlobUrl(null)
    setTextContent('')

    fetchAttachmentBlob(mailboxAddress, emailId, attachment.id, true)
      .then(async blob => {
        if (cancelled) return
        if (kind === 'image' || kind === 'pdf') {
          const typedBlob =
            kind === 'pdf' && blob.type !== 'application/pdf'
              ? new Blob([blob], { type: 'application/pdf' })
              : blob
          createdUrl = URL.createObjectURL(typedBlob)
          setBlobUrl(createdUrl)
        } else {
          const raw = await blob.text()
          if (cancelled) return
          setTextContent(raw)
        }
      })
      .catch(err => {
        if (!cancelled) {
          setError(err instanceof Error ? err.message : 'Unable to preview attachment')
        }
      })
      .finally(() => {
        if (!cancelled) setLoading(false)
      })

    return () => {
      cancelled = true
      if (createdUrl) URL.revokeObjectURL(createdUrl)
    }
  }, [mailboxAddress, emailId, attachment.id, kind])

  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg) return
    if (modalOpen && !dlg.open) {
      dlg.showModal()
      closeModalBtnRef.current?.focus()
    } else if (!modalOpen && dlg.open) {
      dlg.close()
    }
  }, [modalOpen])

  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg || 'closedBy' in HTMLDialogElement.prototype) return
    const outside = (e: PointerEvent) => {
      const r = dlg.getBoundingClientRect()
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom
    }
    let pressedOutside = false
    const onDown = (e: PointerEvent) => { pressedOutside = outside(e) }
    const onUp = (e: PointerEvent) => { if (pressedOutside && outside(e)) setModalOpen(false) }
    dlg.addEventListener('pointerdown', onDown)
    dlg.addEventListener('pointerup', onUp)
    return () => {
      dlg.removeEventListener('pointerdown', onDown)
      dlg.removeEventListener('pointerup', onUp)
    }
  }, [])

  const formattedText = useMemo(() => {
    if (kind !== 'json' && kind !== 'text') return null
    return formatPreviewText(kind, textContent)
  }, [kind, textContent])

  const icsEvents = useMemo(() => {
    if (kind !== 'ics' || !textContent) return []
    return parseIcsEvents(textContent)
  }, [kind, textContent])

  const handleDownload = async () => {
    try {
      await downloadAttachment(mailboxAddress, emailId, attachment.id, attachment.filename)
    } catch {
      toast.error('Failed to download attachment')
    }
  }

  const handleCopyText = () => {
    const toCopy = formattedText?.text ?? textContent
    if (!toCopy) return
    void navigator.clipboard.writeText(toCopy).then(() => {
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
      toast.success('Copied attachment text')
    })
  }

  const renderContent = (inModal: boolean) => {
    if (loading) {
      return (
        <div className="flex items-center justify-center gap-2 py-10 text-xs text-muted">
          <Loader2 className="size-4 animate-spin text-emerald-400" />
          <span>Loading preview…</span>
        </div>
      )
    }
    if (error) {
      return (
        <div className="flex flex-col items-center justify-center gap-2 py-8 text-xs text-red-400">
          <p>{error}</p>
          <button
            type="button"
            onClick={() => void handleDownload()}
            className="inline-flex items-center gap-1 px-2.5 py-1 rounded border border-border text-secondary hover:text-primary hover:bg-surface-2"
          >
            <Download className="size-3" /> Download instead
          </button>
        </div>
      )
    }

    if (kind === 'image' && blobUrl) {
      return (
        <div className={cn(
          'flex items-center justify-center bg-surface-0/80 rounded-lg border border-border-subtle p-3 overflow-auto',
          inModal ? 'max-h-[76vh]' : 'max-h-72',
        )}>
          <img
            src={blobUrl}
            alt={attachment.filename}
            className={cn(
              'max-w-full object-contain rounded',
              inModal ? 'max-h-[72vh]' : 'max-h-64',
            )}
          />
        </div>
      )
    }

    if (kind === 'pdf' && blobUrl) {
      return (
        <div className={cn(
          'rounded-lg border border-border-subtle overflow-hidden bg-white',
          inModal ? 'h-[76vh]' : 'h-72',
        )}>
          <object
            data={blobUrl}
            type="application/pdf"
            className="w-full h-full"
            aria-label={`PDF preview: ${attachment.filename}`}
          >
            <iframe
              src={blobUrl}
              title={`PDF preview: ${attachment.filename}`}
              className="w-full h-full border-0"
            />
          </object>
        </div>
      )
    }

    if (kind === 'ics') {
      if (showRawIcs || icsEvents.length === 0) {
        return (
          <pre className={cn(
            'rounded-lg border border-border-subtle bg-surface-0 p-3 font-mono text-[11px] text-secondary overflow-auto whitespace-pre-wrap break-words',
            inModal ? 'max-h-[74vh]' : 'max-h-64',
          )}>
            {textContent}
          </pre>
        )
      }
      return (
        <div className={cn('space-y-2.5 overflow-y-auto', inModal ? 'max-h-[74vh]' : 'max-h-64')}>
          {icsEvents.map((ev, idx) => (
            <div key={ev.uid || idx} className="rounded-lg border border-border bg-surface-0 p-3 space-y-2">
              <div className="flex items-start justify-between gap-2">
                <div className="flex items-center gap-2 min-w-0">
                  <Calendar className="size-4 text-emerald-400 shrink-0" />
                  <h4 className="text-xs font-semibold text-primary break-words">{ev.summary}</h4>
                </div>
                <div className="flex items-center gap-1 shrink-0">
                  {ev.allDay && (
                    <span className="px-1.5 py-0.5 rounded bg-blue-500/15 text-blue-300 text-[10px] font-medium">
                      All day
                    </span>
                  )}
                  {ev.status && (
                    <span className="px-1.5 py-0.5 rounded bg-surface-2 text-muted text-[10px] font-medium uppercase">
                      {ev.status}
                    </span>
                  )}
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-1.5 text-[11px] text-secondary">
                {(ev.startFormatted || ev.endFormatted) && (
                  <div className="flex items-start gap-1.5">
                    <Clock className="size-3.5 text-muted shrink-0 mt-0.5" />
                    <span>
                      {ev.startFormatted}
                      {ev.endFormatted ? ` → ${ev.endFormatted}` : ''}
                    </span>
                  </div>
                )}
                {ev.location && (
                  <div className="flex items-start gap-1.5">
                    <MapPin className="size-3.5 text-muted shrink-0 mt-0.5" />
                    <span className="break-words">{ev.location}</span>
                  </div>
                )}
                {ev.organizer && (
                  <div className="flex items-start gap-1.5 sm:col-span-2">
                    <User className="size-3.5 text-muted shrink-0 mt-0.5" />
                    <span className="break-all">Organizer: {ev.organizer}</span>
                  </div>
                )}
              </div>

              {ev.attendees.length > 0 && (
                <div className="pt-1 border-t border-border-subtle">
                  <p className="text-[10px] text-muted flex items-center gap-1 mb-1">
                    <Users className="size-3" /> Attendees ({ev.attendees.length})
                  </p>
                  <div className="flex flex-wrap gap-1">
                    {ev.attendees.slice(0, 12).map((att, i) => (
                      <span
                        key={`${att.email}-${i}`}
                        className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-surface-1 border border-border-subtle text-[10px] text-secondary"
                      >
                        <span>{att.name || att.email}</span>
                        {att.partStat && (
                          <span className="text-[9px] font-mono text-muted lowercase">{att.partStat}</span>
                        )}
                      </span>
                    ))}
                    {ev.attendees.length > 12 && (
                      <span className="text-[10px] text-muted">+{ev.attendees.length - 12} more</span>
                    )}
                  </div>
                </div>
              )}

              {ev.description && (
                <p className="text-[11px] text-secondary whitespace-pre-wrap break-words pt-1 border-t border-border-subtle">
                  {ev.description}
                </p>
              )}
            </div>
          ))}
        </div>
      )
    }

    if (formattedText) {
      return (
        <div className="space-y-1.5">
          {formattedText.truncated && (
            <p className="text-[10px] text-amber-400">
              Preview truncated at 256 KB. Download the file to view full contents.
            </p>
          )}
          <pre className={cn(
            'rounded-lg border border-border-subtle bg-surface-0 p-3 font-mono text-[11px] text-secondary overflow-auto whitespace-pre-wrap break-words leading-relaxed',
            inModal ? 'max-h-[72vh]' : 'max-h-64',
          )}>
            {formattedText.text}
          </pre>
        </div>
      )
    }

    return null
  }

  return (
    <>
      <div className="shrink-0 border-b border-border bg-surface-1/60 px-5 py-3 no-print">
        <div className="flex items-center justify-between gap-2 mb-2">
          <div className="flex items-center gap-2 min-w-0">
            {kind === 'ics' ? (
              <Calendar className="size-3.5 text-emerald-400 shrink-0" />
            ) : kind === 'json' ? (
              <FileCode className="size-3.5 text-amber-400 shrink-0" />
            ) : (
              <FileText className="size-3.5 text-emerald-400 shrink-0" />
            )}
            <span className="text-xs font-semibold text-primary truncate">{attachment.filename}</span>
            <span className="text-[10px] font-mono text-muted shrink-0">
              {formatBytes(attachment.size)}
            </span>
          </div>

          <div className="flex items-center gap-1 shrink-0">
            {kind === 'ics' && icsEvents.length > 0 && (
              <button
                type="button"
                onClick={() => setShowRawIcs(v => !v)}
                className="px-2 py-0.5 rounded border border-border text-[10px] font-medium text-secondary hover:text-primary hover:bg-surface-2"
              >
                {showRawIcs ? 'Parsed view' : 'Raw .ics'}
              </button>
            )}
            {(kind === 'text' || kind === 'json' || kind === 'ics') && !loading && !error && (
              <button
                type="button"
                onClick={handleCopyText}
                className="inline-flex items-center gap-1 px-2 py-0.5 rounded border border-border text-[10px] font-medium text-secondary hover:text-primary hover:bg-surface-2"
              >
                {copied ? <Check className="size-2.5 text-emerald-400" /> : <Copy className="size-2.5" />}
                {copied ? 'Copied' : 'Copy'}
              </button>
            )}
            <button
              type="button"
              onClick={() => void handleDownload()}
              className="inline-flex items-center gap-1 px-2 py-0.5 rounded border border-border text-[10px] font-medium text-secondary hover:text-primary hover:bg-surface-2"
            >
              <Download className="size-2.5" /> Save
            </button>
            <button
              type="button"
              onClick={() => setModalOpen(true)}
              aria-label="Expand preview"
              title="Expand preview"
              className="icon-btn size-6"
            >
              <Maximize2 className="size-3" />
            </button>
            <button
              type="button"
              onClick={onClose}
              aria-label="Close attachment preview"
              title="Close preview"
              className="icon-btn size-6"
            >
              <X className="size-3" />
            </button>
          </div>
        </div>

        {renderContent(false)}
      </div>

      <dialog
        ref={dialogRef}
        aria-labelledby={modalTitleId}
        onCancel={e => {
          e.preventDefault()
          setModalOpen(false)
        }}
        {...({ closedby: 'any' } as Record<string, unknown>)}
        className="mt-dialog mt-dialog-preview"
      >
        {modalOpen && (
          <div className="bg-surface-1 border border-border rounded-2xl p-5 shadow-2xl space-y-3">
            <div className="flex items-center justify-between gap-2">
              <div className="min-w-0">
                <h1 id={modalTitleId} className="text-sm font-semibold text-primary truncate">
                  {attachment.filename}
                </h1>
                <p className="text-[11px] text-muted font-mono">
                  {attachment.contentType} · {formatBytes(attachment.size)}
                </p>
              </div>
              <div className="flex items-center gap-1.5 shrink-0">
                <button
                  type="button"
                  onClick={() => void handleDownload()}
                  className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2"
                >
                  <Download className="size-3.5" /> Download
                </button>
                <button
                  ref={closeModalBtnRef}
                  type="button"
                  onClick={() => setModalOpen(false)}
                  aria-label="Exit expanded preview"
                  className="icon-btn size-7"
                >
                  <Minimize2 className="size-3.5" />
                </button>
              </div>
            </div>
            {renderContent(true)}
          </div>
        )}
      </dialog>
    </>
  )
}
