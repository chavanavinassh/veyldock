import { useEffect, useId, useRef } from 'react'
import { AlertTriangle, X } from 'lucide-react'
import { cn } from '@/lib/utils'

interface Props {
  open: boolean
  title: string
  description: string
  confirmLabel?: string
  cancelLabel?: string
  danger?: boolean
  loading?: boolean
  onConfirm: () => void
  onCancel: () => void
}

/**
 * Native <dialog> modal confirmation prompt.
 * Focuses the safe action (Cancel) on destructive confirmations per HTML dialog best practices.
 */
export function ConfirmDialog({
  open,
  title,
  description,
  confirmLabel = 'Confirm',
  cancelLabel = 'Cancel',
  danger = true,
  loading = false,
  onConfirm,
  onCancel,
}: Props) {
  const dialogRef = useRef<HTMLDialogElement>(null)
  const cancelBtnRef = useRef<HTMLButtonElement>(null)
  const titleId = useId()

  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg) return
    if (open && !dlg.open) {
      dlg.showModal()
      cancelBtnRef.current?.focus()
    } else if (!open && dlg.open) {
      dlg.close()
    }
  }, [open])

  // Fallback light-dismiss for browsers lacking <dialog closedby="any">
  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg || 'closedBy' in HTMLDialogElement.prototype) return
    const outside = (e: PointerEvent) => {
      const r = dlg.getBoundingClientRect()
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom
    }
    let pressedOutside = false
    const onDown = (e: PointerEvent) => { pressedOutside = outside(e) }
    const onUp = (e: PointerEvent) => { if (pressedOutside && outside(e)) onCancel() }
    dlg.addEventListener('pointerdown', onDown)
    dlg.addEventListener('pointerup', onUp)
    return () => {
      dlg.removeEventListener('pointerdown', onDown)
      dlg.removeEventListener('pointerup', onUp)
    }
  }, [onCancel])

  return (
    <dialog
      ref={dialogRef}
      aria-labelledby={titleId}
      onCancel={e => {
        e.preventDefault()
        onCancel()
      }}
      {...({ closedby: 'any' } as Record<string, unknown>)}
      className="mt-dialog"
    >
      <div className="bg-surface-1 border border-border rounded-2xl p-5 shadow-2xl">
        <div className="flex items-start gap-3">
          <div className={cn(
            'size-9 rounded-xl flex items-center justify-center shrink-0',
            danger ? 'bg-red-500/15 text-red-400' : 'bg-emerald-500/15 text-emerald-400',
          )}>
            <AlertTriangle className="size-4" />
          </div>
          <div className="flex-1 min-w-0">
            <h1 id={titleId} className="text-sm font-semibold text-primary leading-snug">
              {title}
            </h1>
            <p className="text-xs text-secondary mt-1 leading-relaxed">
              {description}
            </p>
          </div>
          <button
            type="button"
            onClick={onCancel}
            aria-label="Close dialog"
            className="icon-btn size-7 shrink-0"
          >
            <X className="size-3.5" />
          </button>
        </div>

        <div className="flex items-center justify-end gap-2 mt-5">
          <button
            ref={cancelBtnRef}
            type="button"
            onClick={onCancel}
            disabled={loading}
            className="px-3.5 py-2 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
          >
            {cancelLabel}
          </button>
          <button
            type="button"
            onClick={onConfirm}
            disabled={loading}
            className={cn(
              'px-3.5 py-2 rounded-lg text-xs font-semibold text-white transition-colors disabled:opacity-50',
              danger
                ? 'bg-red-600 hover:bg-red-500'
                : 'bg-emerald-600 hover:bg-emerald-500',
            )}
          >
            {loading ? 'Working…' : confirmLabel}
          </button>
        </div>
      </div>
    </dialog>
  )
}
