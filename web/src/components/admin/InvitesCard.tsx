import { useCallback, useEffect, useId, useState } from 'react'
import { Check, Copy, Link2, Loader2, Plus, Trash2 } from 'lucide-react'
import { adminApi, type AdminInvite } from '@/api/admin'

interface Props {
  availableDomains: string[]
}

export function InvitesCard({ availableDomains }: Props) {
  const [invites, setInvites] = useState<AdminInvite[]>([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [creating, setCreating] = useState(false)

  const [email, setEmail] = useState('')
  const [role, setRole] = useState<'user' | 'admin'>('user')
  const [maxUses, setMaxUses] = useState(1)
  const [maxMailboxes, setMaxMailboxes] = useState(10)
  const [expiresHours, setExpiresHours] = useState(72)
  const [selectedDomains, setSelectedDomains] = useState<string[]>([])
  const [latestUrl, setLatestUrl] = useState('')
  const [copiedId, setCopiedId] = useState<string | null>(null)

  const tableCaptionId = useId()
  const emailId = useId()
  const roleId = useId()
  const usesId = useId()
  const quotaId = useId()
  const expiryId = useId()

  const loadInvites = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const res = await adminApi.invites()
      setInvites(res.invites ?? [])
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load invites')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void loadInvites()
  }, [loadInvites])

  async function handleCreate(e: React.FormEvent) {
    e.preventDefault()
    setCreating(true)
    setError('')
    setLatestUrl('')
    try {
      const res = await adminApi.createInvite({
        email: email.trim() || undefined,
        role,
        maxMailboxes,
        allowedDomains: selectedDomains,
        maxUses,
        expiresInHours: expiresHours,
      })
      setLatestUrl(res.inviteUrl)
      setEmail('')
      await loadInvites()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to generate invite link')
    } finally {
      setCreating(false)
    }
  }

  async function handleRevoke(id: string) {
    setError('')
    try {
      await adminApi.deleteInvite(id)
      await loadInvites()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to revoke invite')
    }
  }

  function copyLink(id: string, val: string) {
    void navigator.clipboard.writeText(val).then(() => {
      setCopiedId(id)
      setTimeout(() => setCopiedId(curr => (curr === id ? null : curr)), 1600)
    })
  }

  return (
    <div className="rounded-xl border border-border bg-surface-1 overflow-hidden">
      <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 border-b border-border bg-surface-2/50">
        <div className="flex items-center gap-2">
          <Link2 className="size-3.5 text-emerald-400" />
          <div>
            <h3 id={tableCaptionId} className="text-sm font-semibold text-primary">Invitation Links</h3>
            <p className="text-[11px] text-muted">
              Issue registration links when Signup Mode is set to Invite Only or Open in Settings.
            </p>
          </div>
        </div>
      </div>

      <div className="p-4 space-y-4">
        {error && (
          <div role="alert" className="rounded-lg px-3 py-2 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
            {error}
          </div>
        )}

        <form onSubmit={e => void handleCreate(e)} className="grid grid-cols-1 sm:grid-cols-2 lg:grid-cols-6 gap-2.5 items-end">
          <div className="sm:col-span-2">
            <label htmlFor={emailId} className="block text-[11px] font-medium text-secondary mb-1">
              Restrict email / @domain (optional)
            </label>
            <input
              id={emailId}
              type="text"
              spellCheck={false}
              autoCapitalize="none"
              value={email}
              onChange={e => setEmail(e.target.value)}
              placeholder="alice@company.com or @company.com"
              className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
          </div>
          <div>
            <label htmlFor={roleId} className="block text-[11px] font-medium text-secondary mb-1">Role</label>
            <select
              id={roleId}
              value={role}
              onChange={e => setRole(e.target.value === 'admin' ? 'admin' : 'user')}
              className="w-full bg-surface-0 border border-border rounded-lg px-2 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
            >
              <option value="user">User</option>
              <option value="admin">Admin</option>
            </select>
          </div>
          <div>
            <label htmlFor={usesId} className="block text-[11px] font-medium text-secondary mb-1">Max uses (0=∞)</label>
            <input
              id={usesId}
              type="number"
              min={0}
              max={1000}
              value={maxUses}
              onChange={e => setMaxUses(Number(e.target.value))}
              className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
            />
          </div>
          <div>
            <label htmlFor={quotaId} className="block text-[11px] font-medium text-secondary mb-1">Quota (0=∞)</label>
            <input
              id={quotaId}
              type="number"
              min={0}
              max={1000}
              value={maxMailboxes}
              onChange={e => setMaxMailboxes(Number(e.target.value))}
              className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
            />
          </div>
          <div className="flex items-end gap-2">
            <div className="flex-1">
              <label htmlFor={expiryId} className="block text-[11px] font-medium text-secondary mb-1">Hours</label>
              <input
                id={expiryId}
                type="number"
                min={1}
                max={720}
                value={expiresHours}
                onChange={e => setExpiresHours(Number(e.target.value))}
                className="w-full bg-surface-0 border border-border rounded-lg px-2 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
              />
            </div>
            <button
              type="submit"
              disabled={creating}
              className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold disabled:opacity-40 transition-colors shrink-0"
            >
              {creating ? <Loader2 className="size-3.5 animate-spin" /> : <Plus className="size-3.5" />}
              Generate
            </button>
          </div>
        </form>

        {availableDomains.length > 1 && (
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-[11px] text-muted mr-1">Restrict domains (none = all enabled):</span>
            {availableDomains.map(d => {
              const active = selectedDomains.includes(d)
              return (
                <button
                  key={d}
                  type="button"
                  onClick={() => setSelectedDomains(prev => (prev.includes(d) ? prev.filter(x => x !== d) : [...prev, d]))}
                  className={`px-2 py-0.5 rounded border text-[11px] font-mono transition-colors ${
                    active
                      ? 'bg-emerald-500/15 border-emerald-500/40 text-emerald-400'
                      : 'bg-surface-0 border-border text-muted hover:text-primary'
                  }`}
                >
                  {d}
                </button>
              )
            })}
          </div>
        )}

        {latestUrl && (
          <div role="status" className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 p-3 flex flex-wrap items-center justify-between gap-2">
            <div className="min-w-0 flex-1">
              <div className="text-[11px] font-semibold text-emerald-400">Invite link generated (copy now — shown once)</div>
              <code className="block font-mono text-xs text-primary truncate mt-0.5 select-all">{latestUrl}</code>
            </div>
            <button
              type="button"
              onClick={() => copyLink('latest', latestUrl)}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold shrink-0 transition-colors"
            >
              {copiedId === 'latest' ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
              {copiedId === 'latest' ? 'Copied' : 'Copy Link'}
            </button>
          </div>
        )}

        <div tabIndex={0} role="region" aria-labelledby={tableCaptionId} className="overflow-x-auto rounded-lg border border-border">
          <table className="w-full text-left border-collapse">
            <thead>
              <tr className="border-b border-border bg-surface-2/40 text-[11px] font-semibold text-muted">
                <th className="px-3 py-2">Token Prefix</th>
                <th className="px-3 py-2">Email Lock</th>
                <th className="px-3 py-2">Role / Quota</th>
                <th className="px-3 py-2">Uses</th>
                <th className="px-3 py-2">Expires</th>
                <th className="px-3 py-2 text-right">Revoke</th>
              </tr>
            </thead>
            <tbody className="text-xs">
              {loading && invites.length === 0 ? (
                <tr>
                  <td colSpan={6} className="px-3 py-5 text-center text-muted">Loading invites…</td>
                </tr>
              ) : invites.length === 0 ? (
                <tr>
                  <td colSpan={6} className="px-3 py-5 text-center text-muted">No active or recent invite links.</td>
                </tr>
              ) : (
                invites.map(inv => (
                  <tr key={inv.id} className="border-b border-border last:border-0">
                    <td className="px-3 py-2 font-mono text-primary">{inv.tokenPrefix}…</td>
                    <td className="px-3 py-2 font-mono text-secondary">{inv.email || 'Any'}</td>
                    <td className="px-3 py-2 text-secondary">
                      {inv.role} · {inv.maxMailboxes === 0 ? '∞' : inv.maxMailboxes} mb
                    </td>
                    <td className="px-3 py-2 font-mono text-secondary">
                      {inv.usesCount} / {inv.maxUses === 0 ? '∞' : inv.maxUses}
                    </td>
                    <td className="px-3 py-2 text-muted">
                      {new Date(inv.expiresAt).toLocaleString()}
                    </td>
                    <td className="px-3 py-2 text-right">
                      <button
                        type="button"
                        onClick={() => void handleRevoke(inv.id)}
                        aria-label={`Revoke invite ${inv.tokenPrefix}`}
                        className="p-1 rounded text-muted hover:text-red-400 hover:bg-red-950/20 transition-colors"
                      >
                        <Trash2 className="size-3.5" />
                      </button>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}
