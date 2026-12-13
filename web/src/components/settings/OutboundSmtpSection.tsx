import { useCallback, useEffect, useState } from 'react'
import { ArrowRight, Plus, Send, Trash2 } from 'lucide-react'
import { toast } from 'sonner'
import {
  createForwardingRule,
  deleteForwardingRule,
  deletePersonalSmtp,
  getPersonalSmtp,
  listForwardingRules,
  savePersonalSmtp,
  testPersonalSmtp,
  updateForwardingRule,
} from '@/api/client'
import { cn } from '@/lib/utils'
import { getAliasDisplayLabel } from '@/lib/inbox'
import type { MailboxTab } from '@/hooks/useMailboxTabs'
import type { ForwardingRule } from '@/types'

interface Props {
  tabs: MailboxTab[]
  onRelayChanged?: () => void
}

export function OutboundSmtpSection({ tabs, onRelayChanged }: Props) {
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [activeSource, setActiveSource] = useState<'personal' | 'server' | 'none'>('none')
  const [serverAvailable, setServerAvailable] = useState(false)

  const [host, setHost] = useState('')
  const [port, setPort] = useState(587)
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [hasPassword, setHasPassword] = useState(false)
  const [encryption, setEncryption] = useState<'starttls' | 'tls' | 'none'>('starttls')
  const [fromAddress, setFromAddress] = useState('')
  const [fromName, setFromName] = useState('')
  const [enabled, setEnabled] = useState(false)
  const [testTo, setTestTo] = useState('')

  // Auto-forwarding rules
  const [rules, setRules] = useState<ForwardingRule[]>([])
  const [ruleName, setRuleName] = useState('')
  const [ruleMailboxId, setRuleMailboxId] = useState('')
  const [matchFrom, setMatchFrom] = useState('')
  const [matchSubject, setMatchSubject] = useState('')
  const [targetAddress, setTargetAddress] = useState('')
  const [addingRule, setAddingRule] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [smtpRes, fwdRes] = await Promise.all([
        getPersonalSmtp(),
        listForwardingRules(),
      ])
      setActiveSource(smtpRes.activeSource)
      setServerAvailable(smtpRes.serverRelayAvailable)
      const r = smtpRes.relay
      setHost(r.host ?? '')
      setPort(r.port || 587)
      setUsername(r.username ?? '')
      setHasPassword(Boolean(r.hasPassword))
      setEncryption(r.encryption || 'starttls')
      setFromAddress(r.fromAddress ?? '')
      setFromName(r.fromName ?? '')
      setEnabled(Boolean(r.enabled))
      setRules(fwdRes.rules ?? [])
    } catch {
      /* ignore if env admin or logged out */
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const handleSaveRelay = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    try {
      const res = await savePersonalSmtp({
        host: host.trim(),
        port: Number(port) || 587,
        username: username.trim(),
        password: password || undefined,
        encryption,
        fromAddress: fromAddress.trim() || undefined,
        fromName: fromName.trim() || undefined,
        enabled,
      })
      setActiveSource(res.activeSource)
      setHasPassword(Boolean(res.relay.hasPassword))
      setPassword('')
      onRelayChanged?.()
      toast.success('Outbound SMTP settings saved')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to save SMTP settings')
    } finally {
      setSaving(false)
    }
  }

  const handleClearPersonalRelay = async () => {
    try {
      await deletePersonalSmtp()
      setHost('')
      setUsername('')
      setPassword('')
      setHasPassword(false)
      setEnabled(false)
      await load()
      onRelayChanged?.()
      toast.success('Personal SMTP relay removed')
    } catch {
      toast.error('Failed to remove personal SMTP relay')
    }
  }

  const handleTestRelay = async () => {
    if (!testTo.trim()) {
      toast.error('Enter a destination email to test')
      return
    }
    setTesting(true)
    try {
      const res = await testPersonalSmtp(testTo.trim())
      toast.success(`Test sent via ${res.source} relay`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'SMTP test failed')
    } finally {
      setTesting(false)
    }
  }

  const handleAddRule = async (e: React.FormEvent) => {
    e.preventDefault()
    setAddingRule(true)
    try {
      const created = await createForwardingRule({
        mailboxId: ruleMailboxId || undefined,
        name: ruleName.trim() || targetAddress.trim(),
        matchFrom: matchFrom.trim() || undefined,
        matchSubject: matchSubject.trim() || undefined,
        targetAddress: targetAddress.trim(),
      })
      setRules(prev => [created, ...prev])
      setRuleName('')
      setMatchFrom('')
      setMatchSubject('')
      setTargetAddress('')
      toast.success('Forwarding rule created')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to create rule')
    } finally {
      setAddingRule(false)
    }
  }

  const handleToggleRule = async (rule: ForwardingRule) => {
    try {
      const updated = await updateForwardingRule(rule.id, { enabled: !rule.enabled })
      setRules(prev => prev.map(r => (r.id === rule.id ? updated : r)))
    } catch {
      toast.error('Failed to update rule')
    }
  }

  const handleDeleteRule = async (id: string) => {
    try {
      await deleteForwardingRule(id)
      setRules(prev => prev.filter(r => r.id !== id))
      toast.success('Forwarding rule deleted')
    } catch {
      toast.error('Failed to delete rule')
    }
  }

  if (loading) {
    return <p className="text-xs text-muted">Loading outbound mail settings…</p>
  }

  const mailboxes = tabs.map(t => t.mailbox).filter((m): m is NonNullable<typeof m> => m !== null)

  return (
    <div className="space-y-5">
      {/* Status Banner */}
      <div className="rounded-lg border border-border bg-surface-0 px-3 py-2 flex items-center justify-between gap-2 text-xs">
        <span className="text-secondary">Effective outbound relay:</span>
        <span className={cn(
          'px-2 py-0.5 rounded font-semibold text-[11px]',
          activeSource === 'personal' ? 'bg-emerald-500/15 text-emerald-400'
            : activeSource === 'server' ? 'bg-blue-500/15 text-blue-400'
            : 'bg-surface-2 text-muted',
        )}>
          {activeSource === 'personal'
            ? 'Personal SMTP Relay'
            : activeSource === 'server'
              ? 'Server Admin Relay'
              : 'Disabled / Not configured'}
        </span>
      </div>

      {/* Personal SMTP Form */}
      <form onSubmit={e => void handleSaveRelay(e)} className="space-y-2.5">
        <div className="flex items-center justify-between gap-2">
          <p className="text-xs font-semibold text-primary">
            Personal Outbound SMTP (Gmail, Brevo, Resend, Fastmail)
          </p>
          <label className="flex items-center gap-1.5 text-xs text-secondary cursor-pointer">
            <input
              type="checkbox"
              checked={enabled}
              onChange={e => setEnabled(e.target.checked)}
              className="accent-emerald-500"
            />
            <span>Enable</span>
          </label>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
          <input
            value={host}
            onChange={e => setHost(e.target.value)}
            placeholder="smtp.gmail.com"
            aria-label="SMTP Host"
            className="sm:col-span-2 bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
          />
          <input
            type="number"
            min={1}
            max={65535}
            value={port}
            onChange={e => setPort(Number(e.target.value))}
            placeholder="587"
            aria-label="SMTP Port"
            className="bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
          />
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
          <input
            value={username}
            onChange={e => setUsername(e.target.value)}
            placeholder="Username / Email"
            aria-label="SMTP Username"
            className="bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
          />
          <input
            type="password"
            value={password}
            onChange={e => setPassword(e.target.value)}
            placeholder={hasPassword ? '•••••••• (saved)' : 'App Password / API Key'}
            aria-label="SMTP Password"
            className="bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
          />
          <select
            value={encryption}
            onChange={e => {
              const enc = e.target.value as 'starttls' | 'tls' | 'none'
              setEncryption(enc)
              if (enc === 'tls' && port === 587) setPort(465)
              if (enc === 'starttls' && port === 465) setPort(587)
            }}
            aria-label="SMTP Encryption"
            className="bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
          >
            <option value="starttls">STARTTLS (587)</option>
            <option value="tls">Implicit TLS (465)</option>
            <option value="none">Plain (25 / LAN)</option>
          </select>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
          <input
            type="email"
            value={fromAddress}
            onChange={e => setFromAddress(e.target.value)}
            placeholder="Verified From override (optional)"
            aria-label="From override email"
            className="bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
          />
          <input
            value={fromName}
            onChange={e => setFromName(e.target.value)}
            placeholder="Sender name (optional)"
            aria-label="Sender display name"
            className="bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
          />
        </div>
        <p className="text-[11px] text-muted leading-snug">
          Leave "Verified From override" blank to send directly from your alias. Providers like Gmail/Resend that restrict unverified domains automatically set your alias as <code className="font-mono">Reply-To</code> when overridden.
          {serverAvailable && !enabled ? ' Server admin relay is active as fallback.' : ''}
        </p>

        <div className="flex flex-wrap items-center gap-2 pt-1">
          <button
            type="submit"
            disabled={saving}
            className="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-semibold transition-colors"
          >
            {saving ? 'Saving…' : 'Save SMTP'}
          </button>
          {(hasPassword || host) && (
            <button
              type="button"
              onClick={() => void handleClearPersonalRelay()}
              className="px-2.5 py-1.5 rounded-lg border border-border text-xs text-muted hover:text-red-400 transition-colors"
            >
              Clear
            </button>
          )}
          <div className="flex items-center gap-1.5 ml-auto">
            <input
              type="email"
              value={testTo}
              onChange={e => setTestTo(e.target.value)}
              placeholder="test@example.com"
              aria-label="Test email recipient"
              className="w-40 bg-surface-0 border border-border rounded-lg px-2 py-1 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
            <button
              type="button"
              disabled={testing || activeSource === 'none'}
              onClick={() => void handleTestRelay()}
              className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 disabled:opacity-40 transition-colors"
            >
              <Send className="size-3" /> {testing ? 'Sending…' : 'Test'}
            </button>
          </div>
        </div>
      </form>

      {/* Auto-Forwarding Rules */}
      <div className="pt-4 border-t border-border space-y-3">
        <div>
          <p className="text-xs font-semibold text-primary">Auto-Forwarding Rules</p>
          <p className="text-[11px] text-secondary mt-0.5">
            Automatically forward incoming messages (such as receipts or specific aliases) to your primary inbox.
          </p>
        </div>

        {rules.length > 0 && (
          <div className="space-y-2">
            {rules.map(rule => {
              const alias = mailboxes.find(m => m.id === rule.mailboxId)
              return (
                <div key={rule.id} className="rounded-lg border border-border bg-surface-0 px-3 py-2 flex items-center gap-2.5">
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5 flex-wrap">
                      <span className="text-xs font-semibold text-primary">{rule.name}</span>
                      <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-surface-2 text-muted">
                        {alias ? getAliasDisplayLabel(alias) : 'All aliases'}
                      </span>
                      {rule.matchSubject && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-surface-2 text-secondary">
                          contains "{rule.matchSubject}"
                        </span>
                      )}
                      {rule.matchFrom && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-surface-2 text-secondary">
                          from "{rule.matchFrom}"
                        </span>
                      )}
                    </div>
                    <p className="text-[11px] font-mono text-emerald-400 flex items-center gap-1 mt-0.5 truncate">
                      <ArrowRight className="size-3 shrink-0" /> {rule.targetAddress}
                    </p>
                  </div>
                  <button
                    type="button"
                    onClick={() => void handleToggleRule(rule)}
                    className={cn(
                      'px-2 py-1 rounded text-[10px] font-semibold border transition-colors',
                      rule.enabled
                        ? 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30'
                        : 'bg-surface-2 text-muted border-border',
                    )}
                  >
                    {rule.enabled ? 'On' : 'Off'}
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleDeleteRule(rule.id)}
                    aria-label={`Delete forwarding rule ${rule.name}`}
                    className="p-1.5 rounded border border-border text-muted hover:text-red-400 hover:bg-red-950/20 transition-colors"
                  >
                    <Trash2 className="size-3" />
                  </button>
                </div>
              )
            })}
          </div>
        )}

        <form onSubmit={e => void handleAddRule(e)} className="rounded-xl border border-border bg-surface-0 p-3 space-y-2">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            <input
              value={ruleName}
              onChange={e => setRuleName(e.target.value)}
              placeholder="Rule name (e.g. Forward receipts)"
              className="bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
            <select
              value={ruleMailboxId}
              onChange={e => setRuleMailboxId(e.target.value)}
              aria-label="Forwarding alias scope"
              className="bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
            >
              <option value="">All my aliases</option>
              {mailboxes.map(mb => (
                <option key={mb.id} value={mb.id}>
                  {getAliasDisplayLabel(mb)} ({mb.address})
                </option>
              ))}
            </select>
          </div>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            <input
              value={matchSubject}
              onChange={e => setMatchSubject(e.target.value)}
              placeholder="Subject or text contains (optional, e.g. receipt)"
              className="bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
            <input
              value={matchFrom}
              onChange={e => setMatchFrom(e.target.value)}
              placeholder="From contains (optional, e.g. @stripe.com)"
              className="bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
          </div>
          <div className="flex items-center gap-2">
            <input
              type="email"
              required
              value={targetAddress}
              onChange={e => setTargetAddress(e.target.value)}
              placeholder="Forward to primary email (you@gmail.com)"
              className="flex-1 min-w-0 bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
            <button
              type="submit"
              disabled={addingRule}
              className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-semibold transition-colors shrink-0"
            >
              <Plus className="size-3.5" />
              {addingRule ? 'Adding…' : 'Add Rule'}
            </button>
          </div>
        </form>
      </div>
    </div>
  )
}
