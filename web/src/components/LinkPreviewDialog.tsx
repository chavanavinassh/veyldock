import { useEffect, useId, useRef, useState } from 'react'
import { AlertTriangle, Check, Copy, ExternalLink, ShieldCheck, X } from 'lucide-react'
import { toast } from 'sonner'
import type { ExtractedLink } from '@/lib/links'

interface Props {
  link: ExtractedLink | null
  onClose: () => void
}

/**
 * Native <dialog> link safety preview showing actual destination domain, stripped
 * tracking parameters, and domain-mismatch phishing warnings before opening.
 */
export function LinkPreviewDialog({ link, onClose }: Props) {
  const dialogRef = useRef<HTMLDialogElement>(null)
  const cancelRef = useRef<HTMLButtonElement>(null)
  const titleId = useId()
  const [copied, setCopied] = useState(false)

  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg) return
    if (link && !dlg.open) {
      dlg.showModal()
      cancelRef.current?.focus()
    } else if (!link && dlg.open) {
      dlg.close()
    }
  }, [link])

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

  const handleCopy = () => {
    if (!link) return
    void navigator.clipboard.writeText(link.cleanHref).then(() => {
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
      toast.success('Clean URL copied')
    })
  }

  const handleOpen = () => {
    if (!link) return
    window.open(link.cleanHref, '_blank', 'noopener,noreferrer')
    onClose()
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
      {link && (
        <div className="bg-surface-1 border border-border rounded-2xl p-5 shadow-2xl space-y-4">
          <div className="flex items-start gap-3">
            <div className={link.mismatch
              ? 'size-9 rounded-xl bg-red-500/15 text-red-400 flex items-center justify-center shrink-0'
              : 'size-9 rounded-xl bg-emerald-500/15 text-emerald-400 flex items-center justify-center shrink-0'}
            >
              {link.mismatch ? <AlertTriangle className="size-4" /> : <ShieldCheck className="size-4" />}
            </div>
            <div className="flex-1 min-w-0">
              <h1 id={titleId} className="text-sm font-semibold text-primary leading-snug">
                {link.mismatch ? 'Deceptive Link Warning' : 'Link Destination Preview'}
              </h1>
              <p className="text-xs text-secondary mt-0.5">
                {link.mismatch
                  ? 'Visible link text claims a different domain than the actual destination.'
                  : 'Inspect the clean destination before opening it in a new tab.'}
              </p>
            </div>
            <button
              type="button"
              onClick={onClose}
              aria-label="Close link preview"
              className="icon-btn size-7 shrink-0"
            >
              <X className="size-3.5" />
            </button>
          </div>

          {link.mismatch && (
            <div className="rounded-xl border border-red-500/30 bg-red-500/10 p-3 text-xs space-y-1">
              <div className="flex justify-between gap-2">
                <span className="text-red-300/80">Displayed domain:</span>
                <span className="font-mono font-semibold text-red-200">{link.visibleHost}</span>
              </div>
              <div className="flex justify-between gap-2">
                <span className="text-red-300/80">Actual destination:</span>
                <span className="font-mono font-semibold text-red-400">{link.actualHost}</span>
              </div>
            </div>
          )}

          <div className="space-y-2">
            <div>
              <p className="text-[11px] font-medium text-muted mb-1">Destination Domain</p>
              <div className="font-mono text-xs font-semibold text-emerald-400 bg-surface-0 border border-border rounded-lg px-3 py-1.5">
                {link.actualHost}
              </div>
            </div>

            <div>
              <div className="flex items-center justify-between mb-1">
                <p className="text-[11px] font-medium text-muted">Clean URL</p>
                <button
                  type="button"
                  onClick={handleCopy}
                  className="inline-flex items-center gap-1 text-[10px] text-secondary hover:text-primary"
                >
                  {copied ? <Check className="size-3 text-emerald-400" /> : <Copy className="size-3" />}
                  Copy URL
                </button>
              </div>
              <div className="font-mono text-[11px] text-secondary bg-surface-0 border border-border rounded-lg px-3 py-2 break-all max-h-28 overflow-y-auto">
                {link.cleanHref}
              </div>
            </div>

            {link.stripped.length > 0 && (
              <p className="text-[11px] text-emerald-400">
                Stripped {link.stripped.length} tracking parameter{link.stripped.length !== 1 ? 's' : ''}:{' '}
                <span className="font-mono">{link.stripped.join(', ')}</span>
              </p>
            )}
          </div>

          <div className="flex items-center justify-end gap-2 pt-1">
            <button
              ref={cancelRef}
              type="button"
              onClick={onClose}
              className="px-3.5 py-2 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
            >
              Cancel
            </button>
            <button
              type="button"
              onClick={handleOpen}
              className={link.mismatch
                ? 'inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-red-600 hover:bg-red-500 text-white text-xs font-semibold transition-colors'
                : 'inline-flex items-center gap-1.5 px-3.5 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold transition-colors'}
            >
              <ExternalLink className="size-3.5" />
              {link.mismatch ? 'Open Anyway' : 'Open Link'}
            </button>
          </div>
        </div>
      )}
    </dialog>
  )
}
