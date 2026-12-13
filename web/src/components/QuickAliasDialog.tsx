import { useEffect, useId, useMemo, useRef, useState } from 'react'
import { Check, Copy, RefreshCw, Sparkles, X, Zap } from 'lucide-react'
import { toast } from 'sonner'
import { useAuth } from '@/contexts/AuthContext'
import { generateQuickLocalPart, parseQuickHost } from '@/lib/quickAlias'
import { cn } from '@/lib/utils'
import type { Mailbox } from '@/types'

interface Props {
  open: boolean
  initialSite?: string
  defaultTTLHours: number
  onCreateAlias: (opts: {
    localPart: string
    domain: string
    label: string
    ttlHours?: number
    permanent?: boolean
  }) => Promise<Mailbox>
  onClose: () => void
}

/**
 * Native <dialog> quick alias generator triggered via `?quick=github.com` or UI shortcut.
 * Generates `<site>.<rand>@<domain>` in one click and copies it to clipboard.
 */
export function QuickAliasDialog({
  open,
  initialSite = '',
  defaultTTLHours,
  onCreateAlias,
  onClose,
}: Props) {
  const { auth, config } = useAuth()
  const isAuthenticated = Boolean(auth?.authenticated)
  const canPermanent = Boolean(isAuthenticated && (auth?.user?.role === 'admin' || config?.allowPermanent))
  const domains = useMemo(
    () => (config?.domains?.length ? config.domains : ['localhost']),
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [config?.domains?.join(',')],
  )
  const defaultDomain = domains[0]

  const [siteInput, setSiteInput] = useState(initialSite)
  const [localPart, setLocalPart] = useState(() => generateQuickLocalPart(initialSite))
  const [domain, setDomain] = useState(domains[0])
  const [label, setLabel] = useState(() => parseQuickHost(initialSite).label)
  const [permanent, setPermanent] = useState(canPermanent)
  const [creating, setCreating] = useState(false)
  const [createdMailbox, setCreatedMailbox] = useState<Mailbox | null>(null)
  const [copied, setCopied] = useState(false)

  const dialogRef = useRef<HTMLDialogElement>(null)
  const siteInputRef = useRef<HTMLInputElement>(null)
  const titleId = useId()

  useEffect(() => {
    if (!open) return
    const nextSite = initialSite.trim()
    setSiteInput(nextSite)
    setLocalPart(generateQuickLocalPart(nextSite))
    setLabel(parseQuickHost(nextSite).label)
    setDomain(defaultDomain)
    setPermanent(canPermanent)
    setCreatedMailbox(null)
    setCopied(false)
  }, [open, initialSite, defaultDomain, canPermanent])

  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg) return
    if (open && !dlg.open) {
      dlg.showModal()
      siteInputRef.current?.focus()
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

  const handleSiteChange = (val: string) => {
    setSiteInput(val)
    const parsed = parseQuickHost(val)
    setLocalPart(generateQuickLocalPart(val))
    setLabel(parsed.label)
  }

  const handleRegenerate = () => {
    setLocalPart(generateQuickLocalPart(siteInput || 'alias'))
  }

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!localPart.trim()) return
    setCreating(true)
    try {
      const mb = await onCreateAlias({
        localPart: localPart.trim().toLowerCase(),
        domain,
        label: label.trim(),
        ttlHours: permanent ? undefined : defaultTTLHours,
        permanent,
      })
      setCreatedMailbox(mb)
      try {
        await navigator.clipboard.writeText(mb.address)
        setCopied(true)
        toast.success(`Created & copied ${mb.address}`)
      } catch {
        toast.success(`Created ${mb.address}`)
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to create alias')
    } finally {
      setCreating(false)
    }
  }

  const handleCopyCreated = () => {
    if (!createdMailbox) return
    void navigator.clipboard.writeText(createdMailbox.address).then(() => {
      setCopied(true)
      setTimeout(() => setCopied(false), 1500)
      toast.success('Address copied')
    })
  }

  const canCloseOpener = typeof window !== 'undefined' && Boolean(window.opener)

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
      {open && (
        <div className="bg-surface-1 border border-border rounded-2xl p-5 shadow-2xl space-y-4">
          <div className="flex items-start justify-between gap-3">
            <div className="flex items-center gap-2.5">
              <div className="size-8 rounded-lg bg-emerald-500/15 flex items-center justify-center">
                <Zap className="size-4 text-emerald-400" />
              </div>
              <div>
                <h1 id={titleId} className="text-sm font-semibold text-primary">
                  Quick Alias Generator
                </h1>
                <p className="text-[11px] text-secondary mt-0.5">
                  Instantly create a unique site alias and copy it to your clipboard.
                </p>
              </div>
            </div>
            <button
              type="button"
              onClick={onClose}
              aria-label="Close quick alias dialog"
              className="icon-btn size-7 shrink-0"
            >
              <X className="size-3.5" />
            </button>
          </div>

          {createdMailbox ? (
            <div className="space-y-3">
              <div className="rounded-xl border border-emerald-500/30 bg-emerald-500/10 p-3.5 space-y-1.5">
                <div className="flex items-center gap-1.5 text-xs font-semibold text-emerald-400">
                  <Check className="size-3.5" />
                  <span>{copied ? 'Alias created & copied to clipboard' : 'Alias ready'}</span>
                </div>
                <p className="font-mono text-sm text-primary break-all select-all">
                  {createdMailbox.address}
                </p>
                {createdMailbox.label && (
                  <p className="text-[11px] text-secondary">Label: {createdMailbox.label}</p>
                )}
              </div>

              <div className="flex items-center justify-end gap-2">
                <button
                  type="button"
                  onClick={handleCopyCreated}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2"
                >
                  {copied ? <Check className="size-3.5 text-emerald-400" /> : <Copy className="size-3.5" />}
                  Copy address
                </button>
                {canCloseOpener && (
                  <button
                    type="button"
                    onClick={() => window.close()}
                    className="px-3 py-1.5 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2"
                  >
                    Close popup
                  </button>
                )}
                <button
                  type="button"
                  onClick={onClose}
                  className="px-3.5 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold"
                >
                  Open Inbox
                </button>
              </div>
            </div>
          ) : (
            <form onSubmit={e => void handleCreate(e)} className="space-y-3">
              <div>
                <label className="block text-[11px] text-secondary font-medium mb-1">
                  Website or service
                </label>
                <input
                  ref={siteInputRef}
                  value={siteInput}
                  onChange={e => handleSiteChange(e.target.value)}
                  placeholder="e.g. github.com or Amazon"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>

              <div>
                <label className="block text-[11px] text-secondary font-medium mb-1">
                  Generated alias address
                </label>
                <div className="flex items-center gap-1.5">
                  <div className="flex-1 flex items-center bg-surface-0 border border-border rounded-lg overflow-hidden focus-within:border-emerald-500/50">
                    <input
                      value={localPart}
                      onChange={e => setLocalPart(e.target.value.toLowerCase())}
                      required
                      aria-label="Alias local part"
                      className="flex-1 min-w-0 bg-transparent px-3 py-2 font-mono text-xs text-primary outline-none"
                    />
                    <span className="text-muted text-xs pr-1">@</span>
                    <select
                      value={domain}
                      onChange={e => setDomain(e.target.value)}
                      aria-label="Alias domain"
                      className="bg-surface-2 border-l border-border px-2 py-2 text-xs text-secondary outline-none"
                    >
                      {domains.map(d => (
                        <option key={d} value={d}>{d}</option>
                      ))}
                    </select>
                  </div>
                  <button
                    type="button"
                    onClick={handleRegenerate}
                    title="Regenerate random suffix"
                    aria-label="Regenerate suffix"
                    className="icon-btn size-9 border border-border rounded-lg shrink-0"
                  >
                    <RefreshCw className="size-3.5" />
                  </button>
                </div>
              </div>

              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                <div>
                  <label className="block text-[11px] text-secondary font-medium mb-1">
                    Alias label
                  </label>
                  <input
                    value={label}
                    onChange={e => setLabel(e.target.value)}
                    maxLength={60}
                    placeholder="github.com"
                    className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                  />
                </div>
                {canPermanent && (
                  <div className="flex items-end pb-1">
                    <label className="inline-flex items-center gap-2 text-xs text-secondary cursor-pointer">
                      <input
                        type="checkbox"
                        checked={permanent}
                        onChange={e => setPermanent(e.target.checked)}
                        className="accent-emerald-500"
                      />
                      <span>Permanent alias</span>
                    </label>
                  </div>
                )}
              </div>

              <div className="flex items-center justify-end gap-2 pt-2 border-t border-border">
                <button
                  type="button"
                  onClick={onClose}
                  className="px-3 py-1.5 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary"
                >
                  Cancel
                </button>
                <button
                  type="submit"
                  disabled={creating || !localPart.trim()}
                  className={cn(
                    'inline-flex items-center gap-1.5 px-3.5 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50',
                    'text-white text-xs font-semibold transition-colors',
                  )}
                >
                  <Sparkles className="size-3.5" />
                  {creating ? 'Creating…' : 'Create & Copy'}
                </button>
              </div>
            </form>
          )}
        </div>
      )}
    </dialog>
  )
}

