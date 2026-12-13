import { useCallback, useEffect, useId, useState } from 'react'
import { RefreshCw, RotateCw, Send, Server, Trash2 } from 'lucide-react'
import { adminApi, type OutboundQueueJob, type OutboundQueueStats } from '@/api/admin'

export function SmtpRelayCard() {
  const [loading, setLoading] = useState(true)
  const [saving, setSaving] = useState(false)
  const [testing, setTesting] = useState(false)
  const [msg, setMsg] = useState<{ text: string; ok: boolean } | null>(null)

  const [deliveryMode, setDeliveryMode] = useState<'relay' | 'direct_mx'>('relay')
  const [host, setHost] = useState('')
  const [port, setPort] = useState(587)
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [hasPassword, setHasPassword] = useState(false)
  const [encryption, setEncryption] = useState<'starttls' | 'tls' | 'none'>('starttls')
  const [fromAddress, setFromAddress] = useState('')
  const [fromName, setFromName] = useState('')
  const [enabled, setEnabled] = useState(false)
  const [allowUsers, setAllowUsers] = useState(true)
  const [testTo, setTestTo] = useState('')

  // Persistent Outbound Delivery Queue state
  const [queueJobs, setQueueJobs] = useState<OutboundQueueJob[]>([])
  const [queueStats, setQueueStats] = useState<OutboundQueueStats>({ pending: 0, processing: 0, sent: 0, failed: 0 })
  const [queueStatus, setQueueStatus] = useState<string>('all')
  const [queueLoading, setQueueLoading] = useState(false)

  const formHeadingId = useId()
  const queueHeadingId = useId()
  const hostInputId = useId()
  const portInputId = useId()
  const userInputId = useId()
  const passInputId = useId()
  const encSelectId = useId()
  const fromAddrId = useId()
  const fromNameId = useId()
  const testToId = useId()

  const loadQueue = useCallback(async (filterStatus = queueStatus) => {
    setQueueLoading(true)
    try {
      const res = await adminApi.outboundQueue(filterStatus, 1, 20)
      setQueueJobs(res.jobs ?? [])
      setQueueStats(res.stats ?? { pending: 0, processing: 0, sent: 0, failed: 0 })
    } catch {
      /* ignore */
    } finally {
      setQueueLoading(false)
    }
  }, [queueStatus])

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const { relay } = await adminApi.smtpRelay()
      setDeliveryMode(relay.deliveryMode === 'direct_mx' ? 'direct_mx' : 'relay')
      setHost(relay.host ?? '')
      setPort(relay.port || 587)
      setUsername(relay.username ?? '')
      setHasPassword(Boolean(relay.hasPassword))
      setEncryption(relay.encryption || 'starttls')
      setFromAddress(relay.fromAddress ?? '')
      setFromName(relay.fromName ?? '')
      setEnabled(Boolean(relay.enabled))
      setAllowUsers(Boolean(relay.allowUsers))
    } catch {
      /* ignore */
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
    void loadQueue('all')
  }, [load, loadQueue])

  const handleSave = async (e: React.FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setMsg(null)
    try {
      const { relay } = await adminApi.upsertSmtpRelay({
        host: host.trim(),
        port: Number(port) || 587,
        username: username.trim(),
        password: password || undefined,
        encryption,
        deliveryMode,
        fromAddress: fromAddress.trim() || undefined,
        fromName: fromName.trim() || undefined,
        enabled,
        allowUsers,
      })
      setHasPassword(Boolean(relay.hasPassword))
      setDeliveryMode(relay.deliveryMode === 'direct_mx' ? 'direct_mx' : 'relay')
      setPassword('')
      setMsg({
        text: relay.deliveryMode === 'direct_mx'
          ? 'Global Direct MX outbound configuration saved.'
          : 'Global SMTP relay saved.',
        ok: true,
      })
    } catch (err) {
      setMsg({ text: err instanceof Error ? err.message : 'Failed to save outbound settings', ok: false })
    } finally {
      setSaving(false)
    }
  }

  const handleTest = async () => {
    if (!testTo.trim()) {
      setMsg({ text: 'Enter a destination email address first.', ok: false })
      return
    }
    setTesting(true)
    setMsg(null)
    try {
      const res = await adminApi.testSmtpRelay(testTo.trim())
      setMsg({
        text: `Test email sent via ${res.mode === 'direct_mx' ? 'Direct MX' : 'SMTP Relay'} to ${testTo.trim()}.`,
        ok: true,
      })
    } catch (err) {
      setMsg({ text: err instanceof Error ? err.message : 'Outbound test failed', ok: false })
    } finally {
      setTesting(false)
    }
  }

  const handleRetryJob = async (id: string) => {
    try {
      await adminApi.retryOutboundJob(id)
      await loadQueue(queueStatus)
    } catch {
      /* ignore */
    }
  }

  const handleDeleteJob = async (id: string) => {
    try {
      await adminApi.deleteOutboundJob(id)
      await loadQueue(queueStatus)
    } catch {
      /* ignore */
    }
  }

  return (
    <div className="space-y-4">
      <div className="rounded-xl border border-border bg-surface-1 overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 border-b border-border bg-surface-2/50">
          <div className="flex items-center gap-2">
            <Send className="size-3.5 text-emerald-400" />
            <h3 id={formHeadingId} className="text-sm font-semibold text-primary">
              Global Outbound Delivery (SMTP Relay / Direct MX)
            </h3>
          </div>
          <span className={enabled ? 'text-[11px] font-semibold text-emerald-400' : 'text-[11px] text-muted'}>
            {enabled ? (deliveryMode === 'direct_mx' ? 'Direct MX Active' : 'SMTP Relay Active') : 'Disabled'}
          </span>
        </div>

        {loading ? (
          <div className="p-4 text-xs text-muted">Loading outbound delivery configuration…</div>
        ) : (
          <form onSubmit={e => void handleSave(e)} aria-labelledby={formHeadingId} className="p-4 space-y-3.5">
            <fieldset className="space-y-2">
              <legend className="text-xs font-semibold text-secondary">Outbound Delivery Mode</legend>
              <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                <label className="flex items-start gap-2.5 rounded-lg border border-border bg-surface-0 p-2.5 cursor-pointer hover:border-emerald-500/40">
                  <input
                    type="radio"
                    name="deliveryMode"
                    value="relay"
                    checked={deliveryMode === 'relay'}
                    onChange={() => setDeliveryMode('relay')}
                    className="mt-0.5 accent-emerald-500"
                  />
                  <span className="min-w-0">
                    <span className="block text-xs font-medium text-primary">External SMTP Relay</span>
                    <span className="block text-[11px] text-muted">
                      Gmail, Resend, Brevo, Fastmail, or Postfix smarthost.
                    </span>
                  </span>
                </label>

                <label className="flex items-start gap-2.5 rounded-lg border border-border bg-surface-0 p-2.5 cursor-pointer hover:border-emerald-500/40">
                  <input
                    type="radio"
                    name="deliveryMode"
                    value="direct_mx"
                    checked={deliveryMode === 'direct_mx'}
                    onChange={() => setDeliveryMode('direct_mx')}
                    className="mt-0.5 accent-emerald-500"
                  />
                  <span className="min-w-0">
                    <span className="block text-xs font-medium text-primary">Direct MX Delivery (:25)</span>
                    <span className="block text-[11px] text-muted">
                      Deliver directly to recipient MX servers + DKIM (requires open port 25 &amp; rDNS).
                    </span>
                  </span>
                </label>
              </div>
            </fieldset>

            {deliveryMode === 'direct_mx' ? (
              <div className="rounded-lg border border-emerald-500/20 bg-emerald-500/5 px-3 py-2.5 text-xs text-secondary leading-relaxed">
                <p className="font-medium text-primary flex items-center gap-1.5 mb-0.5">
                  <Server className="size-3.5 text-emerald-400" />
                  No external relay credentials required
                </p>
                Ensure your VPS allows outbound TCP port 25, has matching PTR reverse DNS for{' '}
                <code className="font-mono">SMTP_HELO_HOST</code>, and enable DKIM + SPF + DMARC under{' '}
                <strong>Admin → Domains</strong>.
              </div>
            ) : (
              <>
                <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                  <div className="sm:col-span-2">
                    <label htmlFor={hostInputId} className="text-[11px] font-medium text-secondary block mb-1">
                      SMTP Host
                    </label>
                    <input
                      id={hostInputId}
                      name="smtpHost"
                      value={host}
                      onChange={e => setHost(e.target.value)}
                      spellCheck={false}
                      autoCapitalize="none"
                      autoCorrect="off"
                      placeholder="smtp.resend.com"
                      className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                    />
                  </div>
                  <div>
                    <label htmlFor={portInputId} className="text-[11px] font-medium text-secondary block mb-1">
                      Port
                    </label>
                    <input
                      id={portInputId}
                      name="smtpPort"
                      type="number"
                      min={1}
                      max={65535}
                      value={port}
                      onChange={e => setPort(Number(e.target.value))}
                      placeholder="587"
                      className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                    />
                  </div>
                </div>

                <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
                  <div>
                    <label htmlFor={userInputId} className="text-[11px] font-medium text-secondary block mb-1">
                      Username
                    </label>
                    <input
                      id={userInputId}
                      name="smtpUsername"
                      value={username}
                      onChange={e => setUsername(e.target.value)}
                      spellCheck={false}
                      autoCapitalize="none"
                      autoCorrect="off"
                      placeholder="SMTP Username"
                      className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                    />
                  </div>
                  <div>
                    <label htmlFor={passInputId} className="text-[11px] font-medium text-secondary block mb-1">
                      Password / API Key
                    </label>
                    <input
                      id={passInputId}
                      name="smtpPassword"
                      type="password"
                      value={password}
                      onChange={e => setPassword(e.target.value)}
                      placeholder={hasPassword ? '•••••••• (saved)' : 'Password / API Key'}
                      className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                    />
                  </div>
                  <div>
                    <label htmlFor={encSelectId} className="text-[11px] font-medium text-secondary block mb-1">
                      Security
                    </label>
                    <select
                      id={encSelectId}
                      name="smtpEncryption"
                      value={encryption}
                      onChange={e => {
                        const v = e.target.value as 'starttls' | 'tls' | 'none'
                        setEncryption(v)
                        if (v === 'tls' && port === 587) setPort(465)
                        if (v === 'starttls' && port === 465) setPort(587)
                      }}
                      className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
                    >
                      <option value="starttls">STARTTLS (587)</option>
                      <option value="tls">Implicit TLS (465)</option>
                      <option value="none">Plain (25 / internal)</option>
                    </select>
                  </div>
                </div>
              </>
            )}

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <div>
                <label htmlFor={fromAddrId} className="text-[11px] font-medium text-secondary block mb-1">
                  Verified From Override <span className="text-muted">(optional)</span>
                </label>
                <input
                  id={fromAddrId}
                  name="fromAddress"
                  type="email"
                  value={fromAddress}
                  onChange={e => setFromAddress(e.target.value)}
                  spellCheck={false}
                  autoCapitalize="none"
                  placeholder="noreply@yourdomain.com"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>
              <div>
                <label htmlFor={fromNameId} className="text-[11px] font-medium text-secondary block mb-1">
                  Default From Name <span className="text-muted">(optional)</span>
                </label>
                <input
                  id={fromNameId}
                  name="fromName"
                  value={fromName}
                  onChange={e => setFromName(e.target.value)}
                  placeholder="VeylDock Mail"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>
            </div>

            <div className="flex flex-wrap gap-4 pt-1">
              <label className="flex items-center gap-2 text-xs text-primary cursor-pointer">
                <input
                  type="checkbox"
                  checked={enabled}
                  onChange={e => setEnabled(e.target.checked)}
                  className="accent-emerald-500"
                />
                <span>Enable global outbound delivery</span>
              </label>
              <label className="flex items-center gap-2 text-xs text-secondary cursor-pointer">
                <input
                  type="checkbox"
                  checked={allowUsers}
                  onChange={e => setAllowUsers(e.target.checked)}
                  className="accent-emerald-500"
                />
                <span>Allow signed-in users to send, submit &amp; forward via server config</span>
              </label>
            </div>

            {msg && (
              <div
                role="status"
                aria-live="polite"
                className={msg.ok
                  ? 'rounded-lg px-3 py-2 border bg-emerald-500/10 border-emerald-500/20 text-xs text-emerald-400'
                  : 'rounded-lg px-3 py-2 border bg-red-500/10 border-red-500/20 text-xs text-red-400'}
              >
                {msg.text}
              </div>
            )}

            <div className="flex flex-wrap items-center gap-2 pt-1">
              <button
                type="submit"
                disabled={saving}
                className="px-3 py-1.5 bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold rounded-lg disabled:opacity-40 transition-colors"
              >
                {saving ? 'Saving…' : 'Save Outbound Settings'}
              </button>

              <div className="flex items-center gap-1.5 ml-auto">
                <label htmlFor={testToId} className="sr-only">Test recipient email</label>
                <input
                  id={testToId}
                  type="email"
                  value={testTo}
                  onChange={e => setTestTo(e.target.value)}
                  spellCheck={false}
                  autoCapitalize="none"
                  placeholder="you@example.com"
                  className="w-44 bg-surface-0 border border-border rounded-lg px-2.5 py-1 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
                <button
                  type="button"
                  disabled={testing}
                  onClick={() => void handleTest()}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg border border-border text-xs text-secondary hover:text-primary hover:bg-surface-2 disabled:opacity-40 transition-colors"
                >
                  <Send className="size-3" /> {testing ? 'Sending…' : 'Test'}
                </button>
              </div>
            </div>
          </form>
        )}
      </div>

      {/* Persistent Outbound Retry & Bounce Queue */}
      <div className="rounded-xl border border-border bg-surface-1 overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 border-b border-border bg-surface-2/50">
          <div className="flex flex-wrap items-center gap-2">
            <h3 id={queueHeadingId} className="text-sm font-semibold text-primary">
              Outbound Retry &amp; Bounce Queue
            </h3>
            <span className="px-1.5 py-0.5 rounded bg-surface-2 border border-border text-[10px] font-mono text-secondary">
              {queueStats.pending} pending · {queueStats.sent} sent · {queueStats.failed} failed
            </span>
          </div>

          <div className="flex items-center gap-1.5">
            <select
              aria-label="Filter queue status"
              value={queueStatus}
              onChange={e => {
                const st = e.target.value
                setQueueStatus(st)
                void loadQueue(st)
              }}
              className="bg-surface-0 border border-border rounded-lg px-2 py-1 text-xs text-primary outline-none focus:border-emerald-500/50"
            >
              <option value="all">All jobs</option>
              <option value="pending">Pending</option>
              <option value="failed">Failed</option>
              <option value="sent">Sent</option>
            </select>
            <button
              type="button"
              onClick={() => void loadQueue(queueStatus)}
              disabled={queueLoading}
              aria-label="Refresh outbound queue"
              className="p-1.5 rounded-lg border border-border text-secondary hover:text-primary hover:bg-surface-2 transition-colors disabled:opacity-40"
            >
              <RefreshCw className={`size-3.5 ${queueLoading ? 'animate-spin' : ''}`} />
            </button>
          </div>
        </div>

        <div tabIndex={0} role="region" aria-labelledby={queueHeadingId} className="overflow-x-auto">
          {queueJobs.length === 0 ? (
            <div className="p-4 text-xs text-muted text-center">
              No outbound jobs match the current filter.
            </div>
          ) : (
            <table className="w-full text-left border-collapse text-xs">
              <thead>
                <tr className="border-b border-border bg-surface-0 text-[11px] text-muted">
                  <th scope="col" className="px-3 py-2 font-medium">Type</th>
                  <th scope="col" className="px-3 py-2 font-medium">Subject / Target</th>
                  <th scope="col" className="px-3 py-2 font-medium">Status</th>
                  <th scope="col" className="px-3 py-2 font-medium">Attempts</th>
                  <th scope="col" className="px-3 py-2 font-medium text-right">Actions</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {queueJobs.map(job => (
                  <tr key={job.id} className="hover:bg-surface-2/40">
                    <th scope="row" className="px-3 py-2 font-mono text-[11px] font-medium text-secondary whitespace-nowrap">
                      {job.kind}
                      {job.deliveryMode === 'direct_mx' ? ' (MX)' : ''}
                    </th>
                    <td className="px-3 py-2 max-w-xs">
                      <p className="text-primary truncate">{job.subject || '(no subject)'}</p>
                      <p className="text-[10px] font-mono text-muted truncate">
                        {job.recipients?.join(', ') || job.fromAddress}
                      </p>
                      {job.lastError && (
                        <p className="text-[10px] text-red-400 truncate" title={job.lastError}>
                          {job.lastError}
                        </p>
                      )}
                    </td>
                    <td className="px-3 py-2 whitespace-nowrap">
                      <span className={
                        job.status === 'sent'
                          ? 'badge-green'
                          : job.status === 'failed'
                            ? 'badge bg-red-500/15 text-red-400 border border-red-500/30'
                            : 'badge bg-amber-500/15 text-amber-400 border border-amber-500/30'
                      }>
                        {job.status}
                      </span>
                    </td>
                    <td className="px-3 py-2 font-mono text-[11px] text-muted whitespace-nowrap">
                      {job.attempts}/{job.maxAttempts}
                    </td>
                    <td className="px-3 py-2 text-right whitespace-nowrap">
                      <div className="inline-flex items-center gap-1">
                        {job.status !== 'sent' && (
                          <button
                            type="button"
                            onClick={() => void handleRetryJob(job.id)}
                            title="Retry immediately"
                            aria-label={`Retry job ${job.id}`}
                            className="p-1 rounded border border-border text-secondary hover:text-emerald-400 hover:bg-surface-2"
                          >
                            <RotateCw className="size-3" />
                          </button>
                        )}
                        <button
                          type="button"
                          onClick={() => void handleDeleteJob(job.id)}
                          title="Delete job"
                          aria-label={`Delete job ${job.id}`}
                          className="p-1 rounded border border-border text-muted hover:text-red-400 hover:bg-red-950/20"
                        >
                          <Trash2 className="size-3" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
      </div>
    </div>
  )
}
