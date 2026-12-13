import { useCallback, useEffect, useState } from 'react'
import { Check, Copy, KeyRound, Laptop, Loader2, Plus, ShieldCheck, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import {
  createAppPassword, deleteAppPassword, listAppPasswords,
} from '@/api/client'
import { useAuth } from '@/contexts/AuthContext'
import type { AppPassword } from '@/types'

/**
 * Displays IMAP / POP3 bridge connection details for Thunderbird, Apple Mail, and
 * K-9/FairEmail along with revocable per-user App Passwords.
 */
export function MailClientsSection() {
  const { auth, config } = useAuth()
  const [passwords, setPasswords] = useState<AppPassword[]>([])
  const [loading, setLoading] = useState(true)
  const [name, setName] = useState('')
  const [creating, setCreating] = useState(false)
  const [createdSecret, setCreatedSecret] = useState<{ name: string; token: string } | null>(null)
  const [copiedSecret, setCopiedSecret] = useState(false)

  const host = typeof window !== 'undefined' && window.location.hostname
    ? window.location.hostname
    : (config?.smtpDomain || 'mail.example.com')

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const res = await listAppPasswords()
      setPasswords(res.appPasswords ?? [])
    } catch {
      /* ignore */
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const handleCreate = async (e: React.FormEvent) => {
    e.preventDefault()
    const clean = name.trim() || 'Mail Client'
    setCreating(true)
    try {
      const res = await createAppPassword(clean)
      setPasswords(prev => [res.appPassword, ...prev])
      setCreatedSecret({ name: res.appPassword.name, token: res.token })
      setName('')
      toast.success(`App password "${res.appPassword.name}" generated`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to generate app password')
    } finally {
      setCreating(false)
    }
  }

  const handleRevoke = async (id: string) => {
    try {
      await deleteAppPassword(id)
      setPasswords(prev => prev.filter(p => p.id !== id))
      toast.success('App password revoked')
    } catch {
      toast.error('Failed to revoke app password')
    }
  }

  const handleCopySecret = () => {
    if (!createdSecret) return
    void navigator.clipboard.writeText(createdSecret.token).then(() => {
      setCopiedSecret(true)
      setTimeout(() => setCopiedSecret(false), 1800)
      toast.success('App password copied')
    })
  }

  const imapEnabled = Boolean(config?.imapEnabled)
  const pop3Enabled = Boolean(config?.pop3Enabled)
  const submissionEnabled = Boolean(config?.submissionEnabled)
  const submissionsEnabled = Boolean(config?.submissionsEnabled)
  const securityLabel = config?.mailBridgeTls || submissionEnabled || submissionsEnabled
    ? 'STARTTLS / TLS (recommended)'
    : 'None / Plain (set MAILBRIDGE_TLS=true for STARTTLS)'

  return (
    <div className="space-y-4">
      {/* Server status & connection details */}
      <div className="rounded-xl border border-border bg-surface-0 p-3.5 space-y-2.5">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-xs font-semibold text-primary flex items-center gap-1.5">
            <Laptop className="size-3.5 text-emerald-400" />
            Apple Mail · Thunderbird · K-9 / FairEmail
          </span>
          <div className="flex flex-wrap items-center gap-1">
            <span className={imapEnabled ? 'badge-green' : 'badge bg-surface-2 text-muted border border-border'}>
              IMAP {imapEnabled ? `:${config?.imapPort ?? 1143}` : 'Off'}
            </span>
            <span className={pop3Enabled ? 'badge-green' : 'badge bg-surface-2 text-muted border border-border'}>
              POP3 {pop3Enabled ? `:${config?.pop3Port ?? 1110}` : 'Off'}
            </span>
            <span className={submissionEnabled ? 'badge-green' : 'badge bg-surface-2 text-muted border border-border'}>
              SMTP {submissionEnabled ? `:${config?.submissionPort ?? 587}` : 'Off'}
            </span>
            {submissionsEnabled && (
              <span className="badge-green">
                SMTPS :{config?.submissionsPort ?? 465}
              </span>
            )}
          </div>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2 text-[11px]">
          <div>
            <span className="text-muted block">Server Host</span>
            <code className="font-mono text-primary select-all">{host}</code>
          </div>
          <div>
            <span className="text-muted block">Username</span>
            <code className="font-mono text-primary select-all">
              {auth?.user?.username || 'your-username'} (or any alias address)
            </code>
          </div>
          <div>
            <span className="text-muted block">Incoming (IMAP / POP3)</span>
            <code className="font-mono text-secondary">
              IMAP {config?.imapPort ?? 1143} · POP3 {config?.pop3Port ?? 1110}
            </code>
          </div>
          <div>
            <span className="text-muted block">Outgoing (SMTP Submission)</span>
            <code className="font-mono text-secondary">
              STARTTLS {config?.submissionPort ?? 587}
              {submissionsEnabled ? ` · TLS ${config?.submissionsPort ?? 465}` : ''}
            </code>
          </div>
          <div className="sm:col-span-2">
            <span className="text-muted block">Security &amp; Auth</span>
            <span className="text-secondary">{securityLabel} · Normal password (App Password)</span>
          </div>
        </div>

        {!imapEnabled && !pop3Enabled && !submissionEnabled && !submissionsEnabled && (
          <p className="text-[11px] text-amber-400 leading-relaxed pt-1 border-t border-border-subtle">
            Mail client bridges are currently disabled on the server. Set <code className="font-mono">IMAP_ENABLED=true</code> and <code className="font-mono">SUBMISSION_ENABLED=true</code> in your environment or <code className="font-mono">.env</code> to receive &amp; send from external mail apps.
          </p>
        )}
      </div>

      {/* Revealed token banner (shown once on creation) */}
      {createdSecret && (
        <div className="rounded-xl border border-emerald-500/40 bg-emerald-500/10 p-3.5 space-y-2">
          <div className="flex items-center justify-between gap-2">
            <span className="text-xs font-semibold text-emerald-400 flex items-center gap-1.5">
              <ShieldCheck className="size-3.5" />
              Copy App Password for "{createdSecret.name}" (shown once)
            </span>
            <button
              type="button"
              onClick={() => setCreatedSecret(null)}
              className="text-[10px] text-muted hover:text-primary"
            >
              Dismiss
            </button>
          </div>
          <div className="flex items-center gap-2">
            <code className="flex-1 bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 font-mono text-xs text-primary select-all break-all">
              {createdSecret.token}
            </code>
            <button
              type="button"
              onClick={handleCopySecret}
              className="inline-flex items-center gap-1 px-2.5 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold shrink-0"
            >
              {copiedSecret ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
              {copiedSecret ? 'Copied' : 'Copy'}
            </button>
          </div>
        </div>
      )}

      {/* App password list */}
      <div className="space-y-2">
        <div className="flex items-center justify-between">
          <p className="text-xs font-semibold text-primary flex items-center gap-1.5">
            <KeyRound className="size-3.5 text-emerald-400" />
            App Passwords
          </p>
          <span className="text-[10px] text-muted">Scoped per mail client, revocable anytime</span>
        </div>

        {loading ? (
          <div className="flex items-center gap-2 text-xs text-muted py-2">
            <Loader2 className="size-3.5 animate-spin" /> Loading app passwords…
          </div>
        ) : passwords.length === 0 ? (
          <p className="text-xs text-muted">No app passwords generated yet.</p>
        ) : (
          <div className="space-y-1.5">
            {passwords.map(ap => (
              <div
                key={ap.id}
                className="flex items-center justify-between gap-2 rounded-lg border border-border bg-surface-0 px-3 py-2"
              >
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <span className="text-xs font-medium text-primary truncate">{ap.name}</span>
                    <code className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-surface-2 text-muted">
                      {ap.tokenPrefix}…
                    </code>
                  </div>
                  <p className="text-[10px] text-muted">
                    Created {new Date(ap.createdAt).toLocaleDateString()}
                    {ap.lastUsedAt
                      ? ` · Last used ${new Date(ap.lastUsedAt).toLocaleDateString()}`
                      : ' · Never used'}
                  </p>
                </div>
                <button
                  type="button"
                  onClick={() => void handleRevoke(ap.id)}
                  aria-label={`Revoke app password ${ap.name}`}
                  className="p-1.5 rounded border border-border text-muted hover:text-red-400 hover:bg-red-950/20 transition-colors"
                >
                  <Trash2 className="size-3.5" />
                </button>
              </div>
            ))}
          </div>
        )}

        <form onSubmit={e => void handleCreate(e)} className="flex items-center gap-2 pt-1">
          <input
            value={name}
            onChange={e => setName(e.target.value)}
            maxLength={60}
            placeholder="Client label (e.g. Thunderbird Desktop)"
            aria-label="New app password name"
            className="flex-1 bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
          />
          <button
            type="submit"
            disabled={creating}
            className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-semibold transition-colors"
          >
            <Plus className="size-3.5" />
            {creating ? 'Creating…' : 'Generate'}
          </button>
        </form>
      </div>
    </div>
  )
}
