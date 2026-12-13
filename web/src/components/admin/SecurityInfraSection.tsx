import { useCallback, useEffect, useId, useState } from 'react'
import {
  CheckCircle2, Database, Download, HardDrive, Loader2, Play,
  Save, Shield, Trash2, UserPlus,
} from 'lucide-react'
import {
  adminApi, type AdminBackupInfo, type AdminBackupSettings,
  type AdminS3Config, type AdminSpamSettings,
} from '@/api/admin'
import { cn } from '@/lib/utils'

interface Props {
  signupMode: 'disabled' | 'invite' | 'open'
  savingSignup: boolean
  onChangeSignupMode: (mode: 'disabled' | 'invite' | 'open') => Promise<void>
}

export function SecurityInfraSection({ signupMode, savingSignup, onChangeSignupMode }: Props) {
  const [spam, setSpam] = useState<AdminSpamSettings>({
    rateLimitPerMin: 60,
    rblMode: 'off',
    rblServers: [],
    rspamdUrl: '',
    rspamdRejectScore: 15,
  })
  const [rblInput, setRblInput] = useState('')
  const [rspamdPw, setRspamdPw] = useState('')
  const [savingSpam, setSavingSpam] = useState(false)
  const [spamMsg, setSpamMsg] = useState('')

  const [s3, setS3] = useState<AdminS3Config | null>(null)
  const [testingS3, setTestingS3] = useState(false)
  const [s3StatusMsg, setS3StatusMsg] = useState<{ ok: boolean; text: string } | null>(null)

  const [backupSettings, setBackupSettings] = useState<AdminBackupSettings>({
    schedule: 'off',
    keepLast: 7,
    uploadS3: false,
  })
  const [backups, setBackups] = useState<AdminBackupInfo[]>([])
  const [s3Available, setS3Available] = useState(false)
  const [savingBackup, setSavingBackup] = useState(false)
  const [runningBackup, setRunningBackup] = useState(false)
  const [backupMsg, setBackupMsg] = useState('')
  const [error, setError] = useState('')

  const rateId = useId()
  const rblListId = useId()
  const rspamdUrlId = useId()
  const rspamdPwId = useId()
  const rspamdScoreId = useId()
  const keepLastId = useId()
  const backupTableId = useId()

  const loadAll = useCallback(async () => {
    try {
      const [sp, s3Res, bk] = await Promise.all([
        adminApi.spamSettings(),
        adminApi.s3Status(),
        adminApi.backups(),
      ])
      setSpam(sp.settings)
      setRblInput((sp.settings.rblServers ?? []).join(', '))
      setS3(s3Res.s3)
      setBackupSettings(bk.settings)
      setBackups(bk.backups ?? [])
      setS3Available(bk.s3Available)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load infrastructure settings')
    }
  }, [])

  useEffect(() => {
    void loadAll()
  }, [loadAll])

  async function handleSaveSpam(e: React.FormEvent) {
    e.preventDefault()
    setSavingSpam(true)
    setSpamMsg('')
    setError('')
    try {
      const servers = rblInput.split(',').map(s => s.trim().toLowerCase()).filter(Boolean)
      const res = await adminApi.updateSpamSettings({
        rateLimitPerMin: spam.rateLimitPerMin,
        rblMode: spam.rblMode,
        rblServers: servers,
        rspamdUrl: spam.rspamdUrl,
        rspamdPassword: rspamdPw || undefined,
        keepRspamdPassword: !rspamdPw,
        rspamdRejectScore: spam.rspamdRejectScore,
      })
      setSpam(res.settings)
      setRspamdPw('')
      setSpamMsg('Spam protection & SMTP rate limits updated.')
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to update spam settings')
    } finally {
      setSavingSpam(false)
    }
  }

  async function handleTestS3() {
    setTestingS3(true)
    setS3StatusMsg(null)
    try {
      await adminApi.testS3Connection()
      setS3StatusMsg({ ok: true, text: 'S3 bucket reachable and credentials verified.' })
    } catch (e) {
      setS3StatusMsg({ ok: false, text: e instanceof Error ? e.message : 'S3 connection check failed' })
    } finally {
      setTestingS3(false)
    }
  }

  async function handleSaveBackupSettings(e: React.FormEvent) {
    e.preventDefault()
    setSavingBackup(true)
    setBackupMsg('')
    setError('')
    try {
      const res = await adminApi.updateBackupSettings({
        schedule: backupSettings.schedule,
        keepLast: backupSettings.keepLast,
        uploadS3: backupSettings.uploadS3,
      })
      setBackupSettings(res.settings)
      setBackupMsg('Backup schedule saved.')
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to update backup schedule')
    } finally {
      setSavingBackup(false)
    }
  }

  async function handleCreateBackup() {
    setRunningBackup(true)
    setBackupMsg('')
    setError('')
    try {
      const res = await adminApi.createBackupNow()
      setBackupMsg(`Created snapshot ${res.backup.filename}`)
      const refreshed = await adminApi.backups()
      setBackupSettings(refreshed.settings)
      setBackups(refreshed.backups ?? [])
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Backup snapshot failed')
    } finally {
      setRunningBackup(false)
    }
  }

  async function handleDeleteBackup(filename: string) {
    setError('')
    try {
      await adminApi.deleteBackup(filename)
      const refreshed = await adminApi.backups()
      setBackups(refreshed.backups ?? [])
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to delete backup')
    }
  }

  return (
    <div className="space-y-4">
      {error && (
        <div role="alert" className="rounded-lg px-3 py-2 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
          {error}
        </div>
      )}

      {/* ── Self-Registration Policy ───────────────────────────────── */}
      <div className="rounded-xl border border-border bg-surface-1 overflow-hidden">
        <div className="flex items-center gap-2 px-4 py-3 border-b border-border bg-surface-2/50">
          <UserPlus className="size-3.5 text-emerald-400" />
          <h3 className="text-sm font-semibold text-primary">Self-Registration &amp; Invite Policy</h3>
        </div>
        <div className="p-4">
          <fieldset disabled={savingSignup}>
            <legend className="text-xs font-medium text-primary mb-2">Signup Mode</legend>
            <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
              {([
                {
                  val: 'disabled' as const,
                  title: 'Disabled (Admin only)',
                  desc: 'Only administrators can create accounts in the Users tab.',
                },
                {
                  val: 'invite' as const,
                  title: 'Invite Links Only',
                  desc: 'Users register via invite tokens generated in Users -> Invites.',
                },
                {
                  val: 'open' as const,
                  title: 'Open Registration',
                  desc: 'Anyone can self-register an account (invite links also accepted).',
                },
              ]).map(opt => (
                <label
                  key={opt.val}
                  className={cn(
                    'flex items-start gap-2.5 text-left p-3 rounded-lg border cursor-pointer transition-colors',
                    signupMode === opt.val
                      ? 'border-emerald-500/50 bg-emerald-500/10'
                      : 'border-border hover:bg-surface-2',
                  )}
                >
                  <input
                    type="radio"
                    name="signupMode"
                    value={opt.val}
                    checked={signupMode === opt.val}
                    onChange={() => void onChangeSignupMode(opt.val)}
                    className="mt-0.5 accent-emerald-500"
                  />
                  <div>
                    <div className="text-xs font-semibold text-primary">{opt.title}</div>
                    <div className="text-[11px] text-muted mt-0.5">{opt.desc}</div>
                  </div>
                </label>
              ))}
            </div>
          </fieldset>
        </div>
      </div>

      {/* ── Inbound Spam Filtering & Rate Limiting ─────────────────────── */}
      <div className="rounded-xl border border-border bg-surface-1 overflow-hidden">
        <div className="flex items-center gap-2 px-4 py-3 border-b border-border bg-surface-2/50">
          <Shield className="size-3.5 text-emerald-400" />
          <h3 className="text-sm font-semibold text-primary">Inbound Spam Protection &amp; Rate Limiting</h3>
        </div>
        <form onSubmit={e => void handleSaveSpam(e)} className="p-4 space-y-4">
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
            <div>
              <label htmlFor={rateId} className="block text-xs font-medium text-secondary mb-1">
                SMTP Rate Limit (messages / IP / min, 0 = off)
              </label>
              <input
                id={rateId}
                type="number"
                min={0}
                max={10000}
                value={spam.rateLimitPerMin}
                onChange={e => setSpam(s => ({ ...s, rateLimitPerMin: Number(e.target.value) }))}
                className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
              />
            </div>

            <div>
              <fieldset>
                <legend className="text-xs font-medium text-secondary mb-1">DNSBL / RBL Mode</legend>
                <div className="flex items-center gap-3 pt-1">
                  {(['off', 'tag', 'reject'] as const).map(mode => (
                    <label key={mode} className="inline-flex items-center gap-1.5 text-xs text-primary cursor-pointer capitalize">
                      <input
                        type="radio"
                        name="rblMode"
                        value={mode}
                        checked={spam.rblMode === mode}
                        onChange={() => setSpam(s => ({ ...s, rblMode: mode }))}
                        className="accent-emerald-500"
                      />
                      {mode}
                    </label>
                  ))}
                </div>
              </fieldset>
            </div>

            <div className="sm:col-span-2">
              <label htmlFor={rblListId} className="block text-xs font-medium text-secondary mb-1">
                RBL / DNSBL Servers (comma-separated)
              </label>
              <input
                id={rblListId}
                type="text"
                spellCheck={false}
                autoCapitalize="none"
                value={rblInput}
                onChange={e => setRblInput(e.target.value)}
                placeholder="zen.spamhaus.org, bl.spamcop.net"
                className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 font-mono text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            </div>

            <div>
              <label htmlFor={rspamdUrlId} className="block text-xs font-medium text-secondary mb-1">
                Rspamd HTTP URL (optional)
              </label>
              <input
                id={rspamdUrlId}
                type="url"
                spellCheck={false}
                autoCapitalize="none"
                value={spam.rspamdUrl}
                onChange={e => setSpam(s => ({ ...s, rspamdUrl: e.target.value }))}
                placeholder="http://rspamd:11333"
                className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 font-mono text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            </div>

            <div className="grid grid-cols-2 gap-2">
              <div>
                <label htmlFor={rspamdPwId} className="block text-xs font-medium text-secondary mb-1">
                  Rspamd Password
                </label>
                <input
                  id={rspamdPwId}
                  type="password"
                  value={rspamdPw}
                  onChange={e => setRspamdPw(e.target.value)}
                  placeholder={spam.hasRspamdPassword ? '•••• (kept)' : 'Optional'}
                  className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>
              <div>
                <label htmlFor={rspamdScoreId} className="block text-xs font-medium text-secondary mb-1">
                  Reject Score
                </label>
                <input
                  id={rspamdScoreId}
                  type="number"
                  step="0.5"
                  min={1}
                  max={100}
                  value={spam.rspamdRejectScore}
                  onChange={e => setSpam(s => ({ ...s, rspamdRejectScore: Number(e.target.value) }))}
                  className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
                />
              </div>
            </div>
          </div>

          {spamMsg && (
            <div role="status" className="text-xs text-emerald-400 flex items-center gap-1.5">
              <CheckCircle2 className="size-3.5" /> {spamMsg}
            </div>
          )}

          <button
            type="submit"
            disabled={savingSpam}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold disabled:opacity-40 transition-colors"
          >
            {savingSpam ? <Loader2 className="size-3.5 animate-spin" /> : <Save className="size-3.5" />}
            Save Spam Settings
          </button>
        </form>
      </div>

      {/* ── S3 / Object Storage ─────────────────────────────────────── */}
      <div className="rounded-xl border border-border bg-surface-1 overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 border-b border-border bg-surface-2/50">
          <div className="flex items-center gap-2">
            <HardDrive className="size-3.5 text-emerald-400" />
            <h3 className="text-sm font-semibold text-primary">S3 / MinIO / R2 Attachment Storage</h3>
          </div>
          <span className={cn(
            'px-2 py-0.5 rounded text-[10px] font-semibold border',
            s3?.enabled
              ? 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30'
              : 'bg-surface-2 text-muted border-border',
          )}>
            {s3?.enabled ? 'Active' : 'SQL Storage (Default)'}
          </span>
        </div>
        <div className="p-4 space-y-3">
          {s3?.enabled ? (
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2 text-xs font-mono">
              <p><span className="text-muted">Endpoint:</span> <span className="text-primary">{s3.endpoint}</span></p>
              <p><span className="text-muted">Bucket:</span> <span className="text-primary">{s3.bucket} ({s3.region})</span></p>
              <p><span className="text-muted">Prefix:</span> <span className="text-primary">{s3.prefix || 'attachments'}</span></p>
              <p><span className="text-muted">Path Style:</span> <span className="text-primary">{s3.pathStyle ? 'Yes' : 'Virtual-host'}</span></p>
            </div>
          ) : (
            <p className="text-xs text-muted">
              Set <code className="font-mono">S3_ENABLED=true</code>, <code className="font-mono">S3_ENDPOINT</code>, <code className="font-mono">S3_BUCKET</code>, <code className="font-mono">S3_ACCESS_KEY</code>, and <code className="font-mono">S3_SECRET_KEY</code> in <code className="font-mono">.env</code> to offload attachments &amp; backup archives.
            </p>
          )}
          {s3StatusMsg && (
            <div role="status" className={cn('text-xs', s3StatusMsg.ok ? 'text-emerald-400' : 'text-red-400')}>
              {s3StatusMsg.text}
            </div>
          )}
          <button
            type="button"
            disabled={!s3?.enabled || testingS3}
            onClick={() => void handleTestS3()}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-border bg-surface-0 hover:bg-surface-2 text-xs font-medium text-primary disabled:opacity-40 transition-colors"
          >
            {testingS3 && <Loader2 className="size-3.5 animate-spin" />}
            Test S3 Connection
          </button>
        </div>
      </div>

      {/* ── Automated Database Backups ───────────────────────────────── */}
      <div className="rounded-xl border border-border bg-surface-1 overflow-hidden">
        <div className="flex flex-wrap items-center justify-between gap-2 px-4 py-3 border-b border-border bg-surface-2/50">
          <div className="flex items-center gap-2">
            <Database className="size-3.5 text-emerald-400" />
            <h3 id={backupTableId} className="text-sm font-semibold text-primary">Scheduled Database Backups</h3>
          </div>
          <button
            type="button"
            disabled={runningBackup}
            onClick={() => void handleCreateBackup()}
            className="inline-flex items-center gap-1.5 px-3 py-1 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold disabled:opacity-40 transition-colors"
          >
            {runningBackup ? <Loader2 className="size-3.5 animate-spin" /> : <Play className="size-3.5" />}
            Run Backup Now
          </button>
        </div>

        <div className="p-4 space-y-4">
          <form onSubmit={e => void handleSaveBackupSettings(e)} className="flex flex-wrap items-end gap-4">
            <fieldset>
              <legend className="text-xs font-medium text-secondary mb-1">Cadence</legend>
              <div className="flex flex-wrap items-center gap-3">
                {(['off', 'hourly', 'daily', 'weekly'] as const).map(cadence => (
                  <label key={cadence} className="inline-flex items-center gap-1.5 text-xs text-primary cursor-pointer capitalize">
                    <input
                      type="radio"
                      name="backupSchedule"
                      value={cadence}
                      checked={backupSettings.schedule === cadence}
                      onChange={() => setBackupSettings(s => ({ ...s, schedule: cadence }))}
                      className="accent-emerald-500"
                    />
                    {cadence}
                  </label>
                ))}
              </div>
            </fieldset>

            <div>
              <label htmlFor={keepLastId} className="block text-xs font-medium text-secondary mb-1">Keep last</label>
              <input
                id={keepLastId}
                type="number"
                min={1}
                max={365}
                value={backupSettings.keepLast}
                onChange={e => setBackupSettings(s => ({ ...s, keepLast: Number(e.target.value) }))}
                className="w-20 bg-surface-0 border border-border rounded-lg px-2.5 py-1 text-xs text-primary outline-none focus:border-emerald-500/50"
              />
            </div>

            {s3Available && (
              <label className="inline-flex items-center gap-1.5 text-xs text-secondary cursor-pointer py-1">
                <input
                  type="checkbox"
                  checked={backupSettings.uploadS3}
                  onChange={e => setBackupSettings(s => ({ ...s, uploadS3: e.target.checked }))}
                  className="accent-emerald-500"
                />
                <span>Also upload to S3</span>
              </label>
            )}

            <button
              type="submit"
              disabled={savingBackup}
              className="inline-flex items-center gap-1 px-3 py-1 rounded-lg border border-border bg-surface-0 hover:bg-surface-2 text-xs font-medium text-primary disabled:opacity-40 transition-colors"
            >
              {savingBackup ? <Loader2 className="size-3 animate-spin" /> : <Save className="size-3" />}
              Save Schedule
            </button>
          </form>

          {backupMsg && (
            <div role="status" className="text-xs text-emerald-400 flex items-center gap-1.5">
              <CheckCircle2 className="size-3.5" /> {backupMsg}
            </div>
          )}

          <div tabIndex={0} role="region" aria-labelledby={backupTableId} className="overflow-x-auto rounded-lg border border-border">
            <table className="w-full text-left border-collapse text-xs">
              <thead>
                <tr className="border-b border-border bg-surface-2/40 text-[11px] font-semibold text-muted">
                  <th className="px-3 py-2">Archive</th>
                  <th className="px-3 py-2">Size</th>
                  <th className="px-3 py-2">Created</th>
                  <th className="px-3 py-2 text-right">Actions</th>
                </tr>
              </thead>
              <tbody>
                {backups.length === 0 ? (
                  <tr>
                    <td colSpan={4} className="px-3 py-4 text-center text-muted">
                      No backup snapshots created yet.
                    </td>
                  </tr>
                ) : (
                  backups.map(b => (
                    <tr key={b.filename} className="border-b border-border last:border-0">
                      <td className="px-3 py-2 font-mono text-primary">{b.filename}</td>
                      <td className="px-3 py-2 font-mono text-secondary">{(b.sizeBytes / 1024).toFixed(1)} KB</td>
                      <td className="px-3 py-2 text-muted">{new Date(b.createdAt).toLocaleString()}</td>
                      <td className="px-3 py-2 text-right">
                        <div className="inline-flex items-center gap-1">
                          <a
                            href={adminApi.downloadBackupUrl(b.filename)}
                            className="p-1 rounded text-muted hover:text-emerald-400 hover:bg-surface-2 transition-colors"
                            title="Download archive"
                            aria-label={`Download ${b.filename}`}
                          >
                            <Download className="size-3.5" />
                          </a>
                          <button
                            type="button"
                            onClick={() => void handleDeleteBackup(b.filename)}
                            title="Delete archive"
                            aria-label={`Delete ${b.filename}`}
                            className="p-1 rounded text-muted hover:text-red-400 hover:bg-red-950/20 transition-colors"
                          >
                            <Trash2 className="size-3.5" />
                          </button>
                        </div>
                      </td>
                    </tr>
                  ))
                )}
              </tbody>
            </table>
          </div>
        </div>
      </div>
    </div>
  )
}
