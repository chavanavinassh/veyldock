import { useState, useEffect, useCallback, useRef, useId } from 'react'
import {
  Globe, Plus, Trash2, CheckCircle2, AlertTriangle,
  Star, RefreshCw, Copy, Check, X, Sparkles, KeyRound, ShieldCheck,
} from 'lucide-react'
import { adminApi, type AdminDomain, type AdminUser, type DNSCheckResult } from '@/api/admin'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { cn } from '@/lib/utils'

interface Props {
  onDomainsChanged?: () => void
}

export function DomainsTab({ onDomainsChanged }: Props) {
  const [domains, setDomains] = useState<AdminDomain[]>([])
  const [users, setUsers] = useState<AdminUser[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [addOpen, setAddOpen] = useState(false)
  const [deleteTarget, setDeleteTarget] = useState<AdminDomain | null>(null)
  const [verifying, setVerifying] = useState<string | null>(null)
  const [dkimBusy, setDkimBusy] = useState<string | null>(null)
  const [dnsResult, setDnsResult] = useState<DNSCheckResult | null>(null)
  const [copiedSnippet, setCopiedSnippet] = useState(false)
  const [copiedKeyId, setCopiedKeyId] = useState<string | null>(null)

  const loadDomains = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const [res, usersRes] = await Promise.all([
        adminApi.domains(),
        adminApi.users('', 'all', 1, 500).catch(() => ({ users: [] as AdminUser[] })),
      ])
      setDomains(res.domains ?? [])
      setUsers((usersRes.users ?? []).filter(u => u.isActive))
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load domains')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadDomains()
  }, [loadDomains])

  async function handleUpdate(
    d: AdminDomain,
    patch: { isEnabled?: boolean; catchAll?: boolean; catchAllUserId?: string; isDefault?: boolean },
  ) {
    setError('')
    try {
      await adminApi.updateDomain(d.domain, {
        isEnabled: patch.isEnabled ?? d.isEnabled,
        catchAll: patch.catchAll ?? d.catchAll,
        catchAllUserId: patch.catchAllUserId !== undefined ? patch.catchAllUserId : d.catchAllUserId,
        isDefault: patch.isDefault ?? d.isDefault,
        notes: d.notes,
      })
      await loadDomains()
      onDomainsChanged?.()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to update domain')
    }
  }

  async function handleVerify(dom: string) {
    setVerifying(dom)
    setError('')
    try {
      const res = await adminApi.verifyDomain(dom)
      setDnsResult(res)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'DNS check failed')
    } finally {
      setVerifying(null)
    }
  }

  async function handleGenerateDkim(dom: string) {
    setDkimBusy(dom)
    setError('')
    try {
      await adminApi.generateDomainDkim(dom, 'veyldock', true)
      await loadDomains()
      if (dnsResult?.domain === dom) {
        const refreshed = await adminApi.verifyDomain(dom)
        setDnsResult(refreshed)
      }
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to generate DKIM keypair')
    } finally {
      setDkimBusy(null)
    }
  }

  async function handleToggleDkim(d: AdminDomain) {
    setDkimBusy(d.domain)
    setError('')
    try {
      await adminApi.toggleDomainDkim(d.domain, !d.dkimEnabled)
      await loadDomains()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to update DKIM state')
    } finally {
      setDkimBusy(null)
    }
  }

  function copyWithId(id: string, value: string) {
    void navigator.clipboard.writeText(value).then(() => {
      setCopiedKeyId(id)
      setTimeout(() => setCopiedKeyId(curr => (curr === id ? null : curr)), 1600)
    })
  }

  async function handleConfirmDelete() {
    if (!deleteTarget) return
    setError('')
    try {
      await adminApi.deleteDomain(deleteTarget.domain)
      setDeleteTarget(null)
      await loadDomains()
      onDomainsChanged?.()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to delete domain')
    }
  }

  const primaryDomain = domains.find(d => d.isDefault)?.domain ?? domains[0]?.domain ?? 'mail.example.com'

  const dnsSnippet = [
    `; Point your domain's MX and A records to your Docker server IP:`,
    `${primaryDomain}.   300 IN MX  10 ${primaryDomain}.`,
    `${primaryDomain}.   300 IN A   <YOUR_SERVER_PUBLIC_IP>`,
    `; Outbound deliverability (SPF & DMARC):`,
    `${primaryDomain}.   300 IN TXT "v=spf1 mx a -all"`,
    `_dmarc.${primaryDomain}. 300 IN TXT "v=DMARC1; p=quarantine; adkim=r; aspf=r; pct=100"`,
    ``,
    `# Forward standard SMTP port 25 -> 2525 on your Docker host:`,
    `sudo iptables -t nat -A PREROUTING -p tcp --dport 25 -j REDIRECT --to-port 2525`,
  ].join('\n')

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h2 className="text-sm font-semibold text-primary">Configured Mail Domains</h2>
          <p className="text-xs text-muted mt-0.5">
            Add custom domains at runtime or via <code className="font-mono">VEYLDOCK_DOMAINS</code> in Docker. Supports <code className="font-mono">+tag</code> sub-addressing and per-user catch-all routing.
          </p>
        </div>
        <button
          type="button"
          onClick={() => setAddOpen(true)}
          className="flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold transition-colors"
        >
          <Plus className="size-3.5" /> Add Domain
        </button>
      </div>

      {error && (
        <div role="alert" className="rounded-lg px-3 py-2.5 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
          {error}
        </div>
      )}

      <div className="space-y-2.5">
        {loading && domains.length === 0 ? (
          <div className="rounded-xl border border-border bg-surface-1 p-8 text-center text-xs text-muted">
            Loading domains…
          </div>
        ) : (
          domains.map(d => (
            <div
              key={d.domain}
              className="rounded-xl border border-border bg-surface-1 p-4 space-y-3"
            >
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div className="min-w-0">
                  <div className="flex items-center gap-2 flex-wrap">
                    <Globe className="size-4 text-emerald-400 shrink-0" />
                    <span className="font-mono text-sm font-semibold text-primary">{d.domain}</span>
                    {d.isDefault && (
                      <span className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-emerald-500/15 text-emerald-400 border border-emerald-500/30 text-[10px] font-semibold">
                        <Star className="size-2.5" /> Default
                      </span>
                    )}
                    <span className="px-1.5 py-0.5 rounded bg-surface-2 border border-border text-[10px] font-mono text-muted">
                      {d.source}
                    </span>
                    <span className={cn(
                      'inline-flex items-center gap-1 px-1.5 py-0.5 rounded border text-[10px] font-semibold',
                      d.dkimHasKey && d.dkimEnabled
                        ? 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30'
                        : d.dkimHasKey
                          ? 'bg-amber-500/10 text-amber-400 border-amber-500/30'
                          : 'bg-surface-2 text-muted border-border',
                    )}>
                      <ShieldCheck className="size-2.5" />
                      {d.dkimHasKey ? (d.dkimEnabled ? 'DKIM Active' : 'DKIM Paused') : 'No DKIM Key'}
                    </span>
                    <span className="text-[11px] text-muted">
                      {d.mailboxCount} mailbox{d.mailboxCount !== 1 ? 'es' : ''}
                    </span>
                  </div>
                  {d.notes && <p className="text-[11px] text-muted mt-1">{d.notes}</p>}
                </div>

                <div className="flex items-center flex-wrap gap-2">
                  <label className="inline-flex items-center gap-1.5 text-xs text-secondary cursor-pointer px-2 py-1 rounded border border-border bg-surface-0">
                    <input
                      type="checkbox"
                      checked={d.isEnabled}
                      onChange={() => void handleUpdate(d, { isEnabled: !d.isEnabled })}
                      className="accent-emerald-500"
                    />
                    <span>Enabled</span>
                  </label>

                    <label
                      className="inline-flex items-center gap-1.5 text-xs text-secondary cursor-pointer px-2 py-1 rounded border border-border bg-surface-0"
                      title="Auto-create mailboxes on incoming email to any local part"
                    >
                      <input
                        type="checkbox"
                        checked={d.catchAll}
                        onChange={() => void handleUpdate(d, { catchAll: !d.catchAll })}
                        className="accent-emerald-500"
                      />
                      <Sparkles className="size-3 text-amber-400" />
                      <span>Catch-all</span>
                    </label>

                  {d.catchAll && (
                    <label className="inline-flex items-center gap-1.5 text-xs text-secondary px-2 py-1 rounded border border-border bg-surface-0">
                      <span className="text-[11px] text-muted">Route to:</span>
                      <select
                        aria-label={`Catch-all owner for ${d.domain}`}
                        value={d.catchAllUserId ?? ''}
                        onChange={e => void handleUpdate(d, { catchAllUserId: e.target.value })}
                        className="bg-transparent text-xs font-mono text-primary outline-none"
                      >
                        <option value="" className="bg-surface-1">Anonymous (unowned)</option>
                        {users.map(u => (
                          <option key={u.id} value={u.id} className="bg-surface-1">
                            @{u.username}
                          </option>
                        ))}
                      </select>
                    </label>
                  )}

                  {d.dkimHasKey && (
                    <label
                      className="inline-flex items-center gap-1.5 text-xs text-secondary cursor-pointer px-2 py-1 rounded border border-border bg-surface-0"
                      title="Sign outbound emails from this domain with RSA-SHA256 DKIM"
                    >
                      <input
                        type="checkbox"
                        checked={Boolean(d.dkimEnabled)}
                        disabled={dkimBusy === d.domain}
                        onChange={() => void handleToggleDkim(d)}
                        className="accent-emerald-500"
                      />
                      <span>DKIM Sign</span>
                    </label>
                  )}

                  {!d.isDefault && (
                    <button
                      type="button"
                      onClick={() => void handleUpdate(d, { isDefault: true, isEnabled: true })}
                      className="px-2.5 py-1 rounded border border-border text-xs text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
                    >
                      Make default
                    </button>
                  )}

                  <button
                    type="button"
                    onClick={() => void handleGenerateDkim(d.domain)}
                    disabled={dkimBusy === d.domain}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded border border-border text-xs text-secondary hover:text-primary hover:bg-surface-2 transition-colors disabled:opacity-40"
                  >
                    <KeyRound className="size-3 text-emerald-400" />
                    {d.dkimHasKey ? 'Rotate DKIM' : 'Generate DKIM'}
                  </button>

                  <button
                    type="button"
                    onClick={() => void handleVerify(d.domain)}
                    disabled={verifying === d.domain}
                    className="inline-flex items-center gap-1 px-2.5 py-1 rounded border border-border text-xs text-secondary hover:text-primary hover:bg-surface-2 transition-colors disabled:opacity-40"
                  >
                    <RefreshCw className={cn('size-3', verifying === d.domain && 'animate-spin')} />
                    Verify DNS
                  </button>

                  {d.source !== 'env' && (
                    <button
                      type="button"
                      onClick={() => setDeleteTarget(d)}
                      title="Delete domain"
                      className="p-1.5 rounded text-muted hover:text-red-400 hover:bg-red-950/20 transition-colors"
                    >
                      <Trash2 className="size-3.5" />
                    </button>
                  )}
                </div>
              </div>

              {d.dkimHasKey && d.dkimTxtRecord && (
                <div className="rounded-lg border border-border-subtle bg-surface-0 px-3 py-2.5 space-y-1.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-[11px] font-medium text-secondary">
                      DKIM TXT Record Host:{' '}
                      <code className="font-mono text-primary select-all">
                        {(d.dkimSelector || 'veyldock')}._domainkey.{d.domain}
                      </code>
                    </span>
                    <div className="flex items-center gap-1.5">
                      <button
                        type="button"
                        onClick={() => copyWithId(`host-${d.domain}`, `${d.dkimSelector || 'veyldock'}._domainkey.${d.domain}`)}
                        className="inline-flex items-center gap-1 px-2 py-0.5 rounded border border-border text-[10px] text-secondary hover:text-primary"
                      >
                        {copiedKeyId === `host-${d.domain}` ? <Check className="size-2.5 text-emerald-400" /> : <Copy className="size-2.5" />}
                        Host
                      </button>
                      <button
                        type="button"
                        onClick={() => copyWithId(`val-${d.domain}`, d.dkimTxtRecord ?? '')}
                        className="inline-flex items-center gap-1 px-2 py-0.5 rounded border border-border text-[10px] text-secondary hover:text-primary"
                      >
                        {copiedKeyId === `val-${d.domain}` ? <Check className="size-2.5 text-emerald-400" /> : <Copy className="size-2.5" />}
                        TXT Value
                      </button>
                    </div>
                  </div>
                  <p className="font-mono text-[10px] text-muted break-all leading-relaxed select-all">
                    {d.dkimTxtRecord}
                  </p>
                </div>
              )}
            </div>
          ))
        )}
      </div>

      {/* Live DNS verification output */}
      {dnsResult && (
        <div role="status" aria-live="polite" className="rounded-xl border border-border bg-surface-1 p-4 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              {dnsResult.ready ? (
                <CheckCircle2 className="size-4 text-emerald-400" />
              ) : (
                <AlertTriangle className="size-4 text-amber-400" />
              )}
              <h3 className="text-xs font-semibold text-primary">
                DNS Check: <span className="font-mono">{dnsResult.domain}</span>
              </h3>
              <span className={dnsResult.ready ? 'badge-green' : 'badge bg-amber-500/15 text-amber-400 border border-amber-500/30'}>
                {dnsResult.ready ? 'Inbound MX Ready' : 'MX Action Needed'}
              </span>
              {typeof dnsResult.outboundReady === 'boolean' && (
                <span className={dnsResult.outboundReady ? 'badge-green' : 'badge bg-surface-2 text-muted border border-border'}>
                  {dnsResult.outboundReady ? 'SPF / DKIM / DMARC Ready' : 'Deliverability Incomplete'}
                </span>
              )}
            </div>
            <button
              type="button"
              onClick={() => setDnsResult(null)}
              className="icon-btn size-6"
              aria-label="Dismiss DNS check"
            >
              <X className="size-3.5" />
            </button>
          </div>

          {dnsResult.mxRecords.length > 0 && (
            <div className="text-xs space-y-1">
              <p className="text-muted font-medium">MX Records:</p>
              {dnsResult.mxRecords.map((mx, i) => (
                <div key={i} className="font-mono text-[11px] text-secondary">
                  pref={mx.pref} → {mx.host} ({mx.addresses.length ? mx.addresses.join(', ') : 'unresolved'})
                </div>
              ))}
            </div>
          )}

          {/* SPF / DKIM / DMARC Diagnostics Grid */}
          {(dnsResult.spf || dnsResult.dkim || dnsResult.dmarc) && (
            <div className="grid grid-cols-1 md:grid-cols-3 gap-2.5 pt-1">
              {dnsResult.spf && (
                <div className="rounded-lg border border-border bg-surface-0 p-3 space-y-1.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-semibold text-primary flex items-center gap-1">
                      {dnsResult.spf.valid ? (
                        <CheckCircle2 className="size-3.5 text-emerald-400" />
                      ) : (
                        <AlertTriangle className="size-3.5 text-amber-400" />
                      )}
                      SPF
                    </span>
                    <button
                      type="button"
                      onClick={() => copyWithId('spf-rec', dnsResult.spf?.recommended ?? '')}
                      className="text-[10px] text-muted hover:text-primary inline-flex items-center gap-1"
                    >
                      {copiedKeyId === 'spf-rec' ? <Check className="size-2.5 text-emerald-400" /> : <Copy className="size-2.5" />}
                      Copy Recommended
                    </button>
                  </div>
                  <p className="font-mono text-[10px] text-secondary break-all">
                    {dnsResult.spf.record || 'No TXT v=spf1 record found'}
                  </p>
                  {dnsResult.spf.warnings?.map((w, i) => (
                    <p key={i} className="text-[10px] text-amber-400">{w}</p>
                  ))}
                </div>
              )}

              {dnsResult.dkim && (
                <div className="rounded-lg border border-border bg-surface-0 p-3 space-y-1.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-semibold text-primary flex items-center gap-1">
                      {dnsResult.dkim.found && (!dnsResult.dkim.configured || dnsResult.dkim.matchesKey) ? (
                        <CheckCircle2 className="size-3.5 text-emerald-400" />
                      ) : (
                        <AlertTriangle className="size-3.5 text-amber-400" />
                      )}
                      DKIM ({dnsResult.dkim.selector})
                    </span>
                    {dnsResult.dkim.recommended && (
                      <button
                        type="button"
                        onClick={() => copyWithId('dkim-rec', dnsResult.dkim?.recommended ?? '')}
                        className="text-[10px] text-muted hover:text-primary inline-flex items-center gap-1"
                      >
                        {copiedKeyId === 'dkim-rec' ? <Check className="size-2.5 text-emerald-400" /> : <Copy className="size-2.5" />}
                        Copy TXT
                      </button>
                    )}
                  </div>
                  <p className="font-mono text-[10px] text-muted break-all">{dnsResult.dkim.recordName}</p>
                  <p className="font-mono text-[10px] text-secondary break-all">
                    {dnsResult.dkim.found
                      ? (dnsResult.dkim.matchesKey ? 'DNS matches active VeylDock RSA key' : 'DNS key published')
                      : 'TXT record not found in DNS'}
                  </p>
                  {dnsResult.dkim.warnings?.map((w, i) => (
                    <p key={i} className="text-[10px] text-amber-400">{w}</p>
                  ))}
                </div>
              )}

              {dnsResult.dmarc && (
                <div className="rounded-lg border border-border bg-surface-0 p-3 space-y-1.5">
                  <div className="flex items-center justify-between gap-2">
                    <span className="text-[11px] font-semibold text-primary flex items-center gap-1">
                      {dnsResult.dmarc.valid ? (
                        <CheckCircle2 className="size-3.5 text-emerald-400" />
                      ) : (
                        <AlertTriangle className="size-3.5 text-amber-400" />
                      )}
                      DMARC
                    </span>
                    <button
                      type="button"
                      onClick={() => copyWithId('dmarc-rec', dnsResult.dmarc?.recommended ?? '')}
                      className="text-[10px] text-muted hover:text-primary inline-flex items-center gap-1"
                    >
                      {copiedKeyId === 'dmarc-rec' ? <Check className="size-2.5 text-emerald-400" /> : <Copy className="size-2.5" />}
                      Copy Recommended
                    </button>
                  </div>
                  <p className="font-mono text-[10px] text-muted break-all">{dnsResult.dmarc.recordName}</p>
                  <p className="font-mono text-[10px] text-secondary break-all">
                    {dnsResult.dmarc.record || 'No TXT v=DMARC1 record found'}
                  </p>
                  {dnsResult.dmarc.warnings?.map((w, i) => (
                    <p key={i} className="text-[10px] text-amber-400">{w}</p>
                  ))}
                </div>
              )}
            </div>
          )}

          {dnsResult.warnings.map((w, i) => (
            <p key={i} className="text-xs text-amber-400">{w}</p>
          ))}
        </div>
      )}

      {/* Docker & DNS setup instructions */}
      <div className="rounded-xl border border-border bg-surface-1 overflow-hidden">
        <div className="flex items-center justify-between px-4 py-2.5 border-b border-border bg-surface-2/50">
          <span className="text-xs font-semibold text-primary">DNS &amp; Docker SMTP Quick Setup ({primaryDomain})</span>
          <button
            type="button"
            onClick={() => {
              void navigator.clipboard.writeText(dnsSnippet)
              setCopiedSnippet(true)
              setTimeout(() => setCopiedSnippet(false), 1500)
            }}
            className="inline-flex items-center gap-1 text-xs text-muted hover:text-primary"
          >
            {copiedSnippet ? <Check className="size-3 text-emerald-400" /> : <Copy className="size-3" />}
            Copy
          </button>
        </div>
        <pre className="p-4 text-[11px] font-mono text-secondary overflow-x-auto leading-relaxed">
          {dnsSnippet}
        </pre>
      </div>

      <AddDomainDialog
        open={addOpen}
        onClose={() => setAddOpen(false)}
        onAdded={() => {
          setAddOpen(false)
          void loadDomains()
          onDomainsChanged?.()
        }}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={`Remove domain "${deleteTarget?.domain ?? ''}"?`}
        description="VeylDock will stop accepting new emails and mailbox creations for this domain."
        confirmLabel="Remove domain"
        cancelLabel="Cancel"
        danger
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void handleConfirmDelete()}
      />
    </div>
  )
}

function AddDomainDialog({
  open,
  onClose,
  onAdded,
}: {
  open: boolean
  onClose: () => void
  onAdded: () => void
}) {
  const dlgRef = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  const domId = useId()
  const notesId = useId()

  const [domain, setDomain] = useState('')
  const [catchAll, setCatchAll] = useState(false)
  const [isDefault, setIsDefault] = useState(false)
  const [notes, setNotes] = useState('')
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    const dlg = dlgRef.current
    if (!dlg) return
    if (open) {
      setDomain('')
      setCatchAll(false)
      setIsDefault(false)
      setNotes('')
      setError('')
      if (!dlg.open) dlg.showModal()
    } else if (dlg.open) {
      dlg.close()
    }
  }, [open])

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    setSaving(true)
    try {
      await adminApi.createDomain({
        domain: domain.trim().toLowerCase(),
        catchAll,
        isDefault,
        notes: notes.trim(),
      })
      onAdded()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to add domain')
    } finally {
      setSaving(false)
    }
  }

  return (
    <dialog
      ref={dlgRef}
      aria-labelledby={titleId}
      onCancel={e => { e.preventDefault(); onClose() }}
      className="mt-dialog"
    >
      <form onSubmit={handleSubmit} className="bg-surface-1 border border-border rounded-2xl p-6 shadow-2xl space-y-4">
        <div className="flex items-center justify-between">
          <h1 id={titleId} className="text-base font-semibold text-primary">Add custom domain</h1>
          <button type="button" onClick={onClose} aria-label="Close modal" className="icon-btn size-7">
            <X className="size-4" />
          </button>
        </div>

        <div>
          <label htmlFor={domId} className="text-xs font-medium text-secondary block mb-1">
            Domain Name *
          </label>
          <input
            id={domId}
            name="domain"
            type="text"
            required
            spellCheck={false}
            autoCapitalize="none"
            autoFocus
            value={domain}
            onChange={e => setDomain(e.target.value)}
            placeholder="mail.yourdomain.com"
            className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-xs font-mono text-primary focus:outline-none focus:border-emerald-500/50"
          />
        </div>

        <div>
          <label htmlFor={notesId} className="text-xs font-medium text-secondary block mb-1">
            Notes <span className="text-muted">(optional)</span>
          </label>
          <input
            id={notesId}
            name="notes"
            type="text"
            value={notes}
            onChange={e => setNotes(e.target.value)}
            placeholder="Primary production MX domain"
            className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-xs text-primary focus:outline-none focus:border-emerald-500/50"
          />
        </div>

        <div className="space-y-2">
          <label className="flex items-center gap-2 text-xs text-secondary cursor-pointer">
            <input
              type="checkbox"
              checked={catchAll}
              onChange={e => setCatchAll(e.target.checked)}
              className="accent-emerald-500"
            />
            <span>Enable Catch-All (auto-creates inbox when email arrives)</span>
          </label>
          <label className="flex items-center gap-2 text-xs text-secondary cursor-pointer">
            <input
              type="checkbox"
              checked={isDefault}
              onChange={e => setIsDefault(e.target.checked)}
              className="accent-emerald-500"
            />
            <span>Set as default domain for new mailboxes</span>
          </label>
        </div>

        {error && (
          <div role="alert" className="rounded-lg px-3 py-2 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
            {error}
          </div>
        )}

        <div className="flex items-center justify-end gap-2 pt-1">
          <button
            type="button"
            onClick={onClose}
            className="px-3.5 py-2 rounded-lg border border-border text-xs text-secondary hover:text-primary"
          >
            Cancel
          </button>
          <button
            type="submit"
            disabled={saving}
            className="px-4 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold disabled:opacity-40"
          >
            {saving ? 'Adding…' : 'Add domain'}
          </button>
        </div>
      </form>
    </dialog>
  )
}
