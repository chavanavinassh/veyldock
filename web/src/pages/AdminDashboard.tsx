import { Fragment, useState, useEffect, useCallback, useMemo, useRef } from 'react'
import {
  adminApi,
  type AdminStats, type AdminMailbox, type AdminEmail,
  type LogEntry, type AdminConfig,
} from '@/api/admin'
import { UsersTab } from '@/components/admin/UsersTab'
import { DomainsTab } from '@/components/admin/DomainsTab'
import { SmtpRelayCard } from '@/components/admin/SmtpRelayCard'
import { SecurityInfraSection } from '@/components/admin/SecurityInfraSection'
import { cn, formatBytes } from '@/lib/utils'
import { useTheme } from '@/contexts/ThemeContext'
import {
  RefreshCw, Trash2, LogOut, ChevronDown, ChevronRight,
  Mail, Clock, Database, Activity, Shield, Search,
  Terminal, Settings, AlertTriangle, Users, Globe,
  Copy, Check, Sun, Moon, Monitor, ServerCrash,
  Eye, EyeOff, KeyRound, Lock, ExternalLink,
} from 'lucide-react'

function fmt(iso: string) {
  return new Date(iso).toLocaleString(undefined, {
    month: 'short', day: 'numeric', year: 'numeric',
    hour: '2-digit', minute: '2-digit',
  })
}
function fmtShort(iso: string) {
  return new Date(iso).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })
}
function isExpired(mb: AdminMailbox) {
  if (mb.isPermanent) return false
  return new Date(mb.expiresAt) < new Date()
}

type Tab = 'overview' | 'mailboxes' | 'users' | 'domains' | 'logs' | 'config'
type StatusFilter = 'all' | 'active' | 'expired' | 'hasEmails' | 'empty'
type LogLevel = 'all' | 'DEBUG' | 'INFO' | 'WARN' | 'ERROR'

function StatCard({ label, value, icon, accent }: {
  label: string; value: number | string; icon: React.ReactNode; accent?: string
}) {
  return (
    <div className="rounded-xl border border-border bg-surface-1 p-4 flex items-center gap-4">
      <div className={cn('size-10 rounded-lg flex items-center justify-center text-white shrink-0', accent ?? 'bg-emerald-600/20')}>
        {icon}
      </div>
      <div>
        <p className="text-[11px] text-muted uppercase tracking-wide font-medium">{label}</p>
        <p className="text-2xl font-bold text-primary leading-none mt-0.5">{value}</p>
      </div>
    </div>
  )
}

function CopyBtn({ value }: { value: string }) {
  const [copied, setCopied] = useState(false)
  function copy() {
    void navigator.clipboard.writeText(value).then(() => {
      setCopied(true); setTimeout(() => setCopied(false), 1500)
    })
  }
  return (
    <button type="button" onClick={copy} className="p-1 rounded text-muted hover:text-primary transition-colors" title="Copy">
      {copied ? <Check className="size-3 text-emerald-400" /> : <Copy className="size-3" />}
    </button>
  )
}

function LevelBadge({ level }: { level: string }) {
  const map: Record<string, string> = {
    DEBUG: 'text-blue-400 bg-blue-500/10',
    INFO:  'text-emerald-400 bg-emerald-500/10',
    WARN:  'text-yellow-400 bg-yellow-500/10',
    ERROR: 'text-red-400 bg-red-500/10',
  }
  const upper = level.toUpperCase()
  return (
    <span className={cn('inline-block px-1.5 py-0.5 rounded text-[10px] font-mono font-semibold', map[upper] ?? 'text-secondary bg-surface-3')}>
      {upper}
    </span>
  )
}

function ThemeToggle() {
  const { theme, setTheme } = useTheme()
  const options: Array<{ value: typeof theme; icon: React.ReactNode; label: string }> = [
    { value: 'dark',   icon: <Moon className="size-3.5" />,    label: 'Dark' },
    { value: 'light',  icon: <Sun className="size-3.5" />,     label: 'Light' },
    { value: 'system', icon: <Monitor className="size-3.5" />, label: 'System' },
  ]
  const current = options.findIndex(o => o.value === theme)
  const next = options[(current + 1) % 3]
  const CurrentIcon = options[current]?.icon ?? <Moon className="size-3.5" />
  return (
    <button
      type="button"
      onClick={() => setTheme(next.value)}
      className="p-1.5 rounded-lg border border-border text-muted hover:text-primary hover:bg-surface-2 transition-colors"
      title={`Theme: ${theme} — click to switch`}
      aria-label={`Theme: ${theme} — click to switch`}
    >
      {CurrentIcon}
    </button>
  )
}

export default function AdminDashboard() {
  const [tab, setTab] = useState<Tab>('overview')
  const [stats, setStats] = useState<AdminStats | null>(null)
  const [mailboxes, setMailboxes] = useState<AdminMailbox[]>([])
  const [total, setTotal] = useState(0)
  const [page, setPage] = useState(1)
  const LIMIT = 50
  const [purging, setPurging] = useState<string | null>(null)
  const [purgingExpired, setPurgingExpired] = useState(false)
  const [vacuuming, setVacuuming] = useState(false)
  const [error, setError] = useState('')
  const [searchQuery, setSearchQuery] = useState('')
  const [statusFilter, setStatusFilter] = useState<StatusFilter>('all')
  const [expandedId, setExpandedId] = useState<string | null>(null)
  const [mailboxEmails, setMailboxEmails] = useState<Record<string, AdminEmail[]>>({})
  const [loadingEmails, setLoadingEmails] = useState<string | null>(null)
  const [selectedEmail, setSelectedEmail] = useState<AdminEmail | null>(null)
  const [logs, setLogs] = useState<LogEntry[]>([])
  const [logLevel, setLogLevel] = useState<LogLevel>('all')
  const [logSearch, setLogSearch] = useState('')
  const [autoRefresh, setAutoRefresh] = useState(true)
  const [adminConfig, setAdminConfig] = useState<AdminConfig | null>(null)
  const [refreshing, setRefreshing] = useState(false)
  const [savingSettings, setSavingSettings] = useState(false)
  const logTimerRef = useRef<ReturnType<typeof setInterval> | null>(null)

  const [cpCurrent, setCpCurrent] = useState('')
  const [cpNew, setCpNew]         = useState('')
  const [cpConfirm, setCpConfirm] = useState('')
  const [cpShowNew, setCpShowNew] = useState(false)
  const [cpLoading, setCpLoading] = useState(false)
  const [cpError, setCpError]     = useState('')
  const [cpSuccess, setCpSuccess] = useState(false)

  const loadStats = useCallback(async () => {
    try { setStats(await adminApi.stats()) }
    catch (e) { setError(e instanceof Error ? e.message : 'Failed to load stats') }
  }, [])

  const loadMailboxes = useCallback(async (p: number) => {
    try {
      const res = await adminApi.mailboxes(p, LIMIT)
      setMailboxes(res.mailboxes ?? [])
      setTotal(res.total)
    } catch { /* handled via stats */ }
  }, [])

  const loadLogs = useCallback(async () => {
    try { const res = await adminApi.logs(300); setLogs(res.logs ?? []) }
    catch { /* ignore */ }
  }, [])

  const loadConfig = useCallback(async () => {
    try { setAdminConfig(await adminApi.config()) }
    catch { /* ignore */ }
  }, [])

  useEffect(() => {
    void loadStats()
    void loadMailboxes(page)
  }, [loadStats, loadMailboxes, page])

  useEffect(() => {
    if (tab === 'logs') {
      void loadLogs()
      if (autoRefresh) {
        logTimerRef.current = setInterval(() => void loadLogs(), 5000)
      }
    }
    return () => { if (logTimerRef.current) clearInterval(logTimerRef.current) }
  }, [tab, autoRefresh, loadLogs])

  useEffect(() => {
    if (tab === 'config') void loadConfig()
  }, [tab, loadConfig])

  async function handleLogout() {
    await adminApi.logout()
    window.location.href = '/admin/login'
  }

  async function handlePurge(id: string) {
    setPurging(id); setError('')
    try {
      await adminApi.purgeMailbox(id)
      setMailboxes(prev => prev.filter(m => m.id !== id))
      await loadStats()
      if (expandedId === id) setExpandedId(null)
    } catch (e) { setError((e as Error).message) }
    finally { setPurging(null) }
  }

  async function handlePurgeExpired() {
    setPurgingExpired(true); setError('')
    try {
      const res = await adminApi.purgeExpired()
      await Promise.all([loadMailboxes(1), loadStats()])
      setPage(1)
      if (res.purged > 0) setExpandedId(null)
    } catch (e) { setError((e as Error).message) }
    finally { setPurgingExpired(false) }
  }

  async function handleVacuum() {
    setVacuuming(true); setError('')
    try {
      await adminApi.vacuum()
      await Promise.all([loadStats(), loadConfig()])
    } catch (e) { setError((e as Error).message) }
    finally { setVacuuming(false) }
  }

  async function handleRefresh() {
    setRefreshing(true)
    await Promise.all([loadStats(), loadMailboxes(page), loadConfig()])
    setRefreshing(false)
  }

  async function handleToggleAccessMode(mode: 'public' | 'private') {
    setSavingSettings(true); setError('')
    try {
      await adminApi.updateSettings({ accessMode: mode })
      await Promise.all([loadConfig(), loadStats()])
    } catch (e) { setError((e as Error).message) }
    finally { setSavingSettings(false) }
  }

  async function handleToggleAllowPermanent(allow: boolean) {
    setSavingSettings(true); setError('')
    try {
      await adminApi.updateSettings({ allowPermanent: allow })
      await loadConfig()
    } catch (e) { setError((e as Error).message) }
    finally { setSavingSettings(false) }
  }

  async function handleChangeSignupMode(mode: 'disabled' | 'invite' | 'open') {
    setSavingSettings(true); setError('')
    try {
      await adminApi.updateSettings({ signupMode: mode })
      await loadConfig()
    } catch (e) { setError((e as Error).message) }
    finally { setSavingSettings(false) }
  }

  async function handleChangePassword(e: React.FormEvent) {
    e.preventDefault()
    setCpError('')
    setCpSuccess(false)
    if (cpNew.length < 8) { setCpError('New password must be at least 8 characters.'); return }
    if (cpNew !== cpConfirm) { setCpError('Passwords do not match.'); return }
    setCpLoading(true)
    try {
      await adminApi.changePassword(cpCurrent, cpNew, cpConfirm)
      setCpSuccess(true)
      setCpCurrent(''); setCpNew(''); setCpConfirm('')
      setTimeout(() => setCpSuccess(false), 4000)
    } catch (err) {
      setCpError(err instanceof Error ? err.message : 'Failed to change password.')
    } finally {
      setCpLoading(false)
    }
  }

  async function toggleExpand(mb: AdminMailbox) {
    if (expandedId === mb.id) { setExpandedId(null); setSelectedEmail(null); return }
    setExpandedId(mb.id)
    setSelectedEmail(null)
    if (!mailboxEmails[mb.id]) {
      setLoadingEmails(mb.id)
      try {
        const res = await adminApi.mailboxEmails(mb.id, 1, 20)
        setMailboxEmails(prev => ({ ...prev, [mb.id]: res.emails ?? [] }))
      } catch { /* ignore */ }
      finally { setLoadingEmails(null) }
    }
  }

  const filteredMailboxes = useMemo(() => {
    let list = mailboxes
    const q = searchQuery.trim().toLowerCase()
    if (q) list = list.filter(m => m.address.toLowerCase().includes(q) || m.localPart.toLowerCase().includes(q) || (m.ownerUsername ?? '').toLowerCase().includes(q))
    if (statusFilter === 'active')    list = list.filter(m => !isExpired(m))
    if (statusFilter === 'expired')   list = list.filter(m =>  isExpired(m))
    if (statusFilter === 'hasEmails') list = list.filter(m => m.emailCount > 0)
    if (statusFilter === 'empty')     list = list.filter(m => m.emailCount === 0)
    return list
  }, [mailboxes, searchQuery, statusFilter])

  const filteredLogs = useMemo(() => {
    let list = [...logs].reverse()
    if (logLevel !== 'all') list = list.filter(l => l.level.toUpperCase() === logLevel)
    const q = logSearch.trim().toLowerCase()
    if (q) list = list.filter(l => l.msg.toLowerCase().includes(q) ||
      JSON.stringify(l.attrs ?? {}).toLowerCase().includes(q))
    return list
  }, [logs, logLevel, logSearch])

  const expiredCount = stats?.expiredMailboxes ?? mailboxes.filter(m => isExpired(m)).length
  const activeCount  = stats?.activeMailboxes  ?? Math.max(0, (stats?.mailboxes ?? 0) - expiredCount)

  const TABS: { id: Tab; label: string; icon: React.ReactNode }[] = [
    { id: 'overview',  label: 'Overview',  icon: <Activity className="size-3.5" /> },
    { id: 'mailboxes', label: 'Mailboxes', icon: <Mail className="size-3.5" /> },
    { id: 'users',     label: 'Users',     icon: <Users className="size-3.5" /> },
    { id: 'domains',   label: 'Domains',   icon: <Globe className="size-3.5" /> },
    { id: 'logs',      label: 'Logs',      icon: <Terminal className="size-3.5" /> },
    { id: 'config',    label: 'Settings',  icon: <Settings className="size-3.5" /> },
  ]

  return (
    <div className="min-h-dvh bg-surface-0 bg-mesh text-primary pb-safe">
      {/* ── Header ──────────────────────────────────────────────── */}
      <header className="border-b border-border bg-surface-1/85 sticky top-0 z-20 backdrop-blur-md">
        <div className="max-w-6xl mx-auto px-3 sm:px-4 min-h-12 py-2.5 flex items-center gap-2 sm:gap-3">
          <div className="flex items-center gap-2 min-w-0">
            <div className="size-7 rounded-xl bg-emerald-500 flex items-center justify-center shadow-sm shrink-0">
              <Shield className="size-4 text-white" />
            </div>
            <span className="font-bold text-base text-primary tracking-tight">VeylDock</span>
            <span className="text-muted text-xs sm:text-sm whitespace-nowrap">/ Admin</span>
          </div>
          {stats && (
            <span className="hidden sm:inline-block ml-1 text-[10px] bg-surface-2 border border-border px-1.5 py-0.5 rounded font-mono text-muted">
              {stats.version}
            </span>
          )}
          <div className="ml-auto flex items-center gap-1.5 sm:gap-2">
            <a
              href="/"
              title="Open Inbox"
              aria-label="Open Inbox"
              className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-xl border border-border text-xs text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
            >
              <ExternalLink className="size-3.5" />
              <span className="hidden sm:inline">Inbox</span>
            </a>
            <ThemeToggle />
            <button
              type="button"
              onClick={() => void handleRefresh()}
              disabled={refreshing}
              title="Refresh data"
              aria-label="Refresh data"
              className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-xl border border-border text-xs text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
            >
              <RefreshCw className={cn('size-3.5', refreshing && 'animate-spin')} />
              <span className="hidden sm:inline">Refresh</span>
            </button>
            <button
              type="button"
              onClick={() => void handleLogout()}
              title="Sign out"
              aria-label="Sign out"
              className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-xl border border-border text-xs text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
            >
              <LogOut className="size-3.5" />
              <span className="hidden sm:inline">Logout</span>
            </button>
          </div>
        </div>
        {/* Tab bar */}
        <nav aria-label="Admin sections" className="max-w-6xl mx-auto px-3 sm:px-4 flex gap-1 overflow-x-auto scroll-pane">
          {TABS.map(t => (
            <button
              key={t.id}
              type="button"
              onClick={() => setTab(t.id)}
              aria-current={tab === t.id ? 'page' : undefined}
              className={cn(
                'flex items-center gap-1.5 px-3 py-2.5 text-xs font-medium border-b-2 transition-colors shrink-0 touch-target',
                tab === t.id
                  ? 'border-emerald-500 text-emerald-500 dark:text-emerald-400'
                  : 'border-transparent text-muted hover:text-secondary hover:border-border',
              )}
            >
              {t.icon} {t.label}
            </button>
          ))}
        </nav>
      </header>

      {/* ── Content ─────────────────────────────────────────────── */}
      <main className="max-w-6xl mx-auto px-3 sm:px-4 py-5 sm:py-6">
        {error && (
          <div role="alert" className="mb-4 flex items-center gap-2 bg-red-500/10 border border-red-500/20 rounded-lg px-4 py-3 text-sm text-red-400">
            <AlertTriangle className="size-4 shrink-0" /> {error}
          </div>
        )}

        {/* ── Overview ──────────────────────────────────────────── */}
        {tab === 'overview' && (
          <div className="space-y-6">
            <div className="grid grid-cols-2 md:grid-cols-3 lg:grid-cols-6 gap-3">
              <StatCard label="Total Mailboxes" value={stats?.mailboxes ?? '—'} icon={<Mail className="size-5 text-emerald-400" />} accent="bg-emerald-600/15" />
              <StatCard label="Active"          value={activeCount}              icon={<Activity className="size-5 text-emerald-400" />} accent="bg-emerald-600/15" />
              <StatCard label="Expired"         value={expiredCount}             icon={<Clock className="size-5 text-amber-400" />} accent="bg-amber-600/15" />
              <StatCard label="Total Emails"    value={stats?.emails ?? '—'}     icon={<Database className="size-5 text-blue-400" />} accent="bg-blue-600/15" />
              <StatCard label="Users"           value={stats?.users ?? '—'}      icon={<Users className="size-5 text-violet-400" />} accent="bg-violet-600/15" />
              <StatCard label="Domains"         value={stats?.domainCount ?? '—'} icon={<Globe className="size-5 text-cyan-400" />} accent="bg-cyan-600/15" />
            </div>

            <div className="rounded-xl border border-border bg-surface-1 p-4">
              <h3 className="text-sm font-semibold text-primary mb-3">Quick Actions</h3>
              <div className="flex flex-wrap gap-2">
                <button
                  type="button"
                  onClick={() => void handlePurgeExpired()}
                  disabled={purgingExpired || expiredCount === 0}
                  className="flex items-center gap-2 px-3 py-2 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 disabled:opacity-40 disabled:cursor-not-allowed transition-colors"
                >
                  <Trash2 className="size-3.5" />
                  {purgingExpired ? 'Purging…' : `Purge Expired (${expiredCount})`}
                </button>
                <button
                  type="button"
                  onClick={() => void handleVacuum()}
                  disabled={vacuuming}
                  className="flex items-center gap-2 px-3 py-2 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 disabled:opacity-40 transition-colors"
                >
                  <Database className="size-3.5" />
                  {vacuuming ? 'Compacting…' : `Compact DB (${formatBytes(stats?.dbSizeBytes ?? 0)})`}
                </button>
                <button
                  type="button"
                  onClick={() => setTab('users')}
                  className="flex items-center gap-2 px-3 py-2 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
                >
                  <Users className="size-3.5" /> Manage Users
                </button>
                <button
                  type="button"
                  onClick={() => setTab('domains')}
                  className="flex items-center gap-2 px-3 py-2 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
                >
                  <Globe className="size-3.5" /> Manage Domains
                </button>
                <button
                  type="button"
                  onClick={() => setTab('logs')}
                  className="flex items-center gap-2 px-3 py-2 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
                >
                  <Terminal className="size-3.5" /> View Logs
                </button>
              </div>
            </div>

            {stats && (
              <div className="rounded-xl border border-border bg-surface-1 p-4 text-xs text-secondary space-y-1.5">
                <p><span className="text-muted">Access Mode:</span> <span className="text-primary font-mono uppercase">{stats.accessMode}</span></p>
                {stats.dbDriver && (
                  <p><span className="text-muted">Database Engine:</span> <span className="text-primary font-mono uppercase">{stats.dbDriver}</span></p>
                )}
                <p><span className="text-muted">Default Domain:</span> <span className="text-primary font-mono">{stats.domain}</span></p>
                <p><span className="text-muted">Active Domains:</span> <span className="text-primary font-mono">{(stats.domains ?? []).join(', ')}</span></p>
                <p><span className="text-muted">Version:</span> <span className="text-primary font-mono">{stats.version}</span></p>
              </div>
            )}
          </div>
        )}

        {/* ── Mailboxes ──────────────────────────────────────────── */}
        {tab === 'mailboxes' && (
          <div className="space-y-4">
            <div className="flex flex-wrap items-center gap-2">
              <div className="relative flex-1 min-w-[180px]">
                <Search className="absolute left-2.5 top-1/2 -translate-y-1/2 size-3.5 text-muted pointer-events-none" />
                <input
                  value={searchQuery}
                  onChange={e => setSearchQuery(e.target.value)}
                  placeholder="Search address or owner…"
                  className="w-full pl-8 pr-3 py-1.5 rounded-lg border border-border bg-surface-1 text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                />
              </div>
              <div className="flex gap-1 overflow-x-auto pb-0.5 max-w-full">
                {(['all', 'active', 'expired', 'hasEmails', 'empty'] as StatusFilter[]).map(f => (
                  <button
                    key={f}
                    onClick={() => setStatusFilter(f)}
                    className={cn(
                      'px-2.5 py-1.5 rounded-lg text-xs font-medium capitalize transition-colors',
                      statusFilter === f
                        ? 'bg-emerald-600/20 text-emerald-400 border border-emerald-500/30'
                        : 'border border-border text-muted hover:text-secondary hover:bg-surface-2',
                    )}
                  >
                    {f === 'hasEmails' ? 'Has Emails' : f}
                  </button>
                ))}
              </div>
              <button
                onClick={() => void handlePurgeExpired()}
                disabled={purgingExpired || expiredCount === 0}
                className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border border-border text-xs text-secondary hover:text-primary hover:bg-surface-2 disabled:opacity-40 transition-colors"
              >
                <Trash2 className="size-3" />
                {purgingExpired ? 'Purging…' : `Purge Expired (${expiredCount})`}
              </button>
            </div>

            <p className="text-xs text-muted">
              {filteredMailboxes.length} of {total} mailboxes
            </p>

            <div className="rounded-xl border border-border overflow-hidden">
              <div className="overflow-x-auto">
                <table className="w-full text-sm">
                  <thead>
                    <tr className="border-b border-border bg-surface-2/50 text-left">
                      <th className="px-3 py-2.5 text-xs font-semibold text-muted w-6" />
                      <th className="px-3 py-2.5 text-xs font-semibold text-muted">Address</th>
                      <th className="px-3 py-2.5 text-xs font-semibold text-muted hidden sm:table-cell">Owner</th>
                      <th className="px-3 py-2.5 text-xs font-semibold text-muted hidden md:table-cell">Created</th>
                      <th className="px-3 py-2.5 text-xs font-semibold text-muted hidden md:table-cell">Expires</th>
                      <th className="px-3 py-2.5 text-xs font-semibold text-muted text-center">Emails</th>
                      <th className="px-3 py-2.5 text-xs font-semibold text-muted text-right">Actions</th>
                    </tr>
                  </thead>
                  <tbody>
                    {filteredMailboxes.map(mb => (
                      <Fragment key={mb.id}>
                        <tr
                          className={cn(
                            'border-b border-border transition-colors',
                            expandedId === mb.id ? 'bg-surface-2' : 'bg-surface-1 hover:bg-surface-2/60',
                          )}
                        >
                          <td className="px-3 py-2.5">
                            <button onClick={() => void toggleExpand(mb)} className="text-muted hover:text-primary transition-colors">
                              {expandedId === mb.id
                                ? <ChevronDown className="size-3.5" />
                                : <ChevronRight className="size-3.5" />}
                            </button>
                          </td>
                          <td className="px-3 py-2.5">
                            <button
                              onClick={() => void toggleExpand(mb)}
                              className="font-mono text-xs text-primary hover:text-emerald-400 transition-colors text-left"
                            >
                              {mb.address}
                            </button>
                            {mb.label && (
                              <span className="ml-2 text-[10px] bg-surface-3 text-secondary border border-border px-1.5 py-0.5 rounded">
                                {mb.label}
                              </span>
                            )}
                            {mb.isPaused && (
                              <span className="ml-2 text-[10px] bg-amber-500/15 text-amber-400 border border-amber-500/25 px-1 py-0.5 rounded">paused</span>
                            )}
                            {mb.isPermanent && (
                              <span className="ml-2 text-[10px] bg-emerald-500/10 text-emerald-400 border border-emerald-500/20 px-1 py-0.5 rounded">permanent</span>
                            )}
                            {isExpired(mb) && (
                              <span className="ml-2 text-[10px] bg-amber-500/10 text-amber-400 border border-amber-500/20 px-1 py-0.5 rounded">expired</span>
                            )}
                          </td>
                          <td className="px-3 py-2.5 text-xs text-muted hidden sm:table-cell font-mono">
                            {mb.ownerUsername ? `@${mb.ownerUsername}` : 'public'}
                          </td>
                          <td className="px-3 py-2.5 text-xs text-muted hidden md:table-cell">{fmtShort(mb.createdAt)}</td>
                          <td className="px-3 py-2.5 text-xs text-muted hidden md:table-cell">
                            {mb.isPermanent ? 'Never' : fmtShort(mb.expiresAt)}
                          </td>
                          <td className="px-3 py-2.5 text-center">
                            <span className={cn('text-xs font-semibold', mb.emailCount > 0 ? 'text-emerald-400' : 'text-muted')}>
                              {mb.emailCount}
                            </span>
                          </td>
                          <td className="px-3 py-2.5 text-right">
                            <button
                              onClick={() => void handlePurge(mb.id)}
                              disabled={purging === mb.id}
                              title="Delete mailbox"
                              className="p-1 rounded text-muted hover:text-red-400 transition-colors disabled:opacity-40"
                            >
                              <Trash2 className="size-3.5" />
                            </button>
                          </td>
                        </tr>
                        {expandedId === mb.id && (
                          <tr className="bg-surface-0">
                            <td colSpan={7} className="p-0">
                              <div className="border-b border-border">
                                {loadingEmails === mb.id ? (
                                  <div className="px-6 py-4 text-xs text-muted">Loading emails…</div>
                                ) : (mailboxEmails[mb.id] ?? []).length === 0 ? (
                                  <div className="px-6 py-4 text-xs text-muted italic">No emails in this mailbox</div>
                                ) : (
                                  <div className="flex flex-col md:flex-row">
                                    <div className="md:w-80 border-b md:border-b-0 md:border-r border-border shrink-0">
                                      {(mailboxEmails[mb.id] ?? []).map(em => (
                                        <button
                                          key={em.id}
                                          onClick={() => setSelectedEmail(selectedEmail?.id === em.id ? null : em)}
                                          className={cn(
                                            'w-full text-left px-4 py-2.5 border-b border-border last:border-0 transition-colors',
                                            selectedEmail?.id === em.id ? 'bg-emerald-500/8' : 'hover:bg-surface-2',
                                          )}
                                        >
                                          <div className="flex items-center justify-between gap-2 mb-0.5">
                                            <span className="text-xs font-medium text-primary truncate">
                                              {em.from || '(unknown)'}
                                            </span>
                                            <span className="text-[10px] text-muted shrink-0">{fmtShort(em.receivedAt)}</span>
                                          </div>
                                          <p className="text-[11px] text-secondary truncate">{em.subject || '(no subject)'}</p>
                                          {!em.isRead && <span className="size-1.5 bg-emerald-500 rounded-full inline-block mt-0.5" />}
                                        </button>
                                      ))}
                                    </div>
                                    {selectedEmail && selectedEmail.mailboxId === mb.id && (
                                      <div className="flex-1 p-4 overflow-auto max-h-80">
                                        <p className="text-xs font-semibold text-primary mb-1">{selectedEmail.subject || '(no subject)'}</p>
                                        <p className="text-[10px] text-muted mb-3">
                                          From: {selectedEmail.from} · {fmt(selectedEmail.receivedAt)}
                                        </p>
                                        {selectedEmail.bodyHtml ? (
                                          <iframe
                                            srcDoc={selectedEmail.bodyHtml}
                                            sandbox=""
                                            title="Email preview"
                                            className="w-full h-56 border border-border rounded-lg bg-white"
                                          />
                                        ) : (
                                          <pre className="text-[11px] text-secondary whitespace-pre-wrap font-mono leading-relaxed">
                                            {selectedEmail.bodyText || '(no text body)'}
                                          </pre>
                                        )}
                                      </div>
                                    )}
                                  </div>
                                )}
                              </div>
                            </td>
                          </tr>
                        )}
                      </Fragment>
                    ))}
                    {filteredMailboxes.length === 0 && (
                      <tr>
                        <td colSpan={7} className="px-4 py-10 text-center text-sm text-muted">
                          No mailboxes match your search/filter.
                        </td>
                      </tr>
                    )}
                  </tbody>
                </table>
              </div>
            </div>

            {total > LIMIT && (
              <div className="flex items-center justify-between text-xs text-muted">
                <span>Page {page} of {Math.ceil(total / LIMIT)}</span>
                <div className="flex gap-1">
                  <button
                    onClick={() => setPage(p => Math.max(1, p - 1))}
                    disabled={page === 1}
                    className="px-2.5 py-1.5 rounded border border-border hover:bg-surface-2 disabled:opacity-40 transition-colors"
                  >
                    Prev
                  </button>
                  <button
                    onClick={() => setPage(p => p + 1)}
                    disabled={page * LIMIT >= total}
                    className="px-2.5 py-1.5 rounded border border-border hover:bg-surface-2 disabled:opacity-40 transition-colors"
                  >
                    Next
                  </button>
                </div>
              </div>
            )}
          </div>
        )}

        {/* ── Users ─────────────────────────────────────────────── */}
        {tab === 'users' && (
          <UsersTab
            availableDomains={stats?.domains ?? []}
            onUsersChanged={() => void loadStats()}
          />
        )}

        {/* ── Domains ───────────────────────────────────────────── */}
        {tab === 'domains' && (
          <DomainsTab onDomainsChanged={() => { void loadStats(); void loadConfig() }} />
        )}

        {/* ── Logs ──────────────────────────────────────────────── */}
        {tab === 'logs' && (
          <div className="space-y-3">
            <div className="flex flex-wrap items-center gap-2">
              <div className="relative flex-1 min-w-[160px]">
                <Search className="absolute left-2.5 top-1/2 -translate-y-1/2 size-3.5 text-muted pointer-events-none" />
                <input
                  value={logSearch}
                  onChange={e => setLogSearch(e.target.value)}
                  placeholder="Search log messages…"
                  className="w-full pl-8 pr-3 py-1.5 rounded-lg border border-border bg-surface-1 text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                />
              </div>
              <div className="flex gap-1">
                {(['all', 'DEBUG', 'INFO', 'WARN', 'ERROR'] as LogLevel[]).map(l => (
                  <button
                    key={l}
                    onClick={() => setLogLevel(l)}
                    className={cn(
                      'px-2.5 py-1.5 rounded-lg text-[11px] font-medium transition-colors',
                      logLevel === l
                        ? 'bg-emerald-600/20 text-emerald-400 border border-emerald-500/30'
                        : 'border border-border text-muted hover:text-secondary hover:bg-surface-2',
                    )}
                  >
                    {l}
                  </button>
                ))}
              </div>
              <button
                onClick={() => setAutoRefresh(a => !a)}
                className={cn(
                  'flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg border text-xs font-medium transition-colors',
                  autoRefresh
                    ? 'border-emerald-500/30 text-emerald-400 bg-emerald-500/8'
                    : 'border-border text-muted hover:text-secondary hover:bg-surface-2',
                )}
              >
                <Activity className="size-3" /> {autoRefresh ? 'Live' : 'Paused'}
              </button>
              <button onClick={() => void loadLogs()} className="p-1.5 rounded-lg border border-border text-muted hover:text-primary hover:bg-surface-2 transition-colors">
                <RefreshCw className="size-3.5" />
              </button>
            </div>

            <p className="text-xs text-muted">{filteredLogs.length} entries</p>

            <div className="rounded-xl border border-border overflow-hidden bg-surface-1">
              {filteredLogs.length === 0 ? (
                <div className="py-10 text-center text-sm text-muted">
                  {logs.length === 0 ? 'No logs captured yet — logs appear here as the server generates them.' : 'No entries match your filter.'}
                </div>
              ) : (
                <div className="overflow-y-auto max-h-[500px]">
                  {filteredLogs.map((entry, i) => (
                    <div
                      key={i}
                      className="flex items-start gap-3 px-4 py-2 border-b border-border last:border-0 hover:bg-surface-2/50 transition-colors"
                    >
                      <span className="text-[10px] text-muted font-mono shrink-0 mt-px">
                        {new Date(entry.time).toLocaleTimeString()}
                      </span>
                      <LevelBadge level={entry.level} />
                      <span className="flex-1 text-xs text-primary font-mono break-all">{entry.msg}</span>
                      {entry.attrs && Object.keys(entry.attrs).length > 0 && (
                        <span className="text-[10px] text-muted font-mono shrink-0">
                          {Object.entries(entry.attrs).map(([k, v]) => `${k}=${JSON.stringify(v)}`).join(' ')}
                        </span>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        )}

        {/* ── Settings & Config ──────────────────────────────────── */}
        {tab === 'config' && (
          <div className="space-y-4">
            {!adminConfig ? (
              <div className="text-sm text-muted text-center py-10">Loading configuration…</div>
            ) : (
              <>
                {/* Live Access Control Settings */}
                <div className="rounded-xl border border-border bg-surface-1 overflow-hidden">
                  <div className="flex items-center gap-2 px-4 py-3 border-b border-border bg-surface-2/50">
                    <Lock className="size-3.5 text-emerald-400" />
                    <h3 className="text-sm font-semibold text-primary">Access &amp; User Policy</h3>
                  </div>
                  <div className="p-4 space-y-4">
                    <div>
                      <p className="text-xs font-medium text-primary mb-2">Inbox Access Mode</p>
                      <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
                        <button
                          type="button"
                          disabled={savingSettings}
                          onClick={() => void handleToggleAccessMode('private')}
                          className={cn(
                            'text-left p-3 rounded-lg border transition-colors',
                            adminConfig.accessMode === 'private'
                              ? 'border-emerald-500/50 bg-emerald-500/10'
                              : 'border-border hover:bg-surface-2',
                          )}
                        >
                          <div className="text-xs font-semibold text-primary">Private (Login Required)</div>
                          <div className="text-[11px] text-muted mt-0.5">
                            Only users created in Admin can sign in and create/read mailboxes.
                          </div>
                        </button>
                        <button
                          type="button"
                          disabled={savingSettings}
                          onClick={() => void handleToggleAccessMode('public')}
                          className={cn(
                            'text-left p-3 rounded-lg border transition-colors',
                            adminConfig.accessMode === 'public'
                              ? 'border-emerald-500/50 bg-emerald-500/10'
                              : 'border-border hover:bg-surface-2',
                          )}
                        >
                          <div className="text-xs font-semibold text-primary">Public Disposable Mode</div>
                          <div className="text-[11px] text-muted mt-0.5">
                            Anyone can create temporary inboxes; signed-in users keep private mailboxes.
                          </div>
                        </button>
                      </div>
                    </div>

                    <label className="flex items-center justify-between gap-4 pt-2 border-t border-border cursor-pointer">
                      <div>
                        <span className="text-xs font-medium text-primary block">Allow permanent mailboxes for users</span>
                        <span className="text-[11px] text-muted">Logged-in users can create non-expiring custom addresses on their domains.</span>
                      </div>
                      <input
                        type="checkbox"
                        checked={adminConfig.allowPermanent}
                        disabled={savingSettings}
                        onChange={e => void handleToggleAllowPermanent(e.target.checked)}
                        className="accent-emerald-500 size-4"
                      />
                    </label>
                  </div>
                </div>

                <SmtpRelayCard />

                <SecurityInfraSection
                  signupMode={adminConfig.signupMode ?? 'disabled'}
                  savingSignup={savingSettings}
                  onChangeSignupMode={handleChangeSignupMode}
                />

                {[
                  {
                    title: 'Network & Domains', icon: <Activity className="size-3.5" />,
                    items: [
                      ['Default Domain', adminConfig.domain],
                      ['Enabled Domains', (adminConfig.domains ?? []).join(', ')],
                      ['HELO Hostname', adminConfig.smtpHeloHost || adminConfig.domain],
                      ['HTTP Port', String(adminConfig.httpPort)],
                      ['SMTP Port', String(adminConfig.smtpPort)],
                      ['Submission (587)', adminConfig.submissionEnabled ? `Enabled (:${adminConfig.submissionPort ?? 587})` : 'Disabled'],
                      ['SMTPS (465)', adminConfig.submissionsEnabled ? `Enabled (:${adminConfig.submissionsPort ?? 465})` : 'Disabled'],
                      ['IMAP / POP3', `${adminConfig.imapEnabled ? `IMAP :${adminConfig.imapPort ?? 1143}` : 'IMAP Off'} · ${adminConfig.pop3Enabled ? `POP3 :${adminConfig.pop3Port ?? 1110}` : 'POP3 Off'}`],
                      ['STARTTLS', adminConfig.starttls ? 'Enabled' : 'Disabled'],
                    ],
                  },
                  {
                    title: 'Storage', icon: <Database className="size-3.5" />,
                    items: [
                      ...(adminConfig.dbDriver ? [['Database Engine', adminConfig.dbDriver.toUpperCase()] as [string, string]] : []),
                      ['Database Target', adminConfig.dbPath],
                      ['Database Size', formatBytes(adminConfig.dbSizeBytes)],
                      ['S3 Object Storage', adminConfig.s3Enabled ? 'Enabled' : 'SQL (Default)'],
                      ['Automated Backups', adminConfig.backupEnabled ? 'Scheduled' : 'Manual / Off'],
                      ['Redis Cache', adminConfig.redisEnabled ? 'Enabled' : 'Disabled'],
                    ],
                  },
                  {
                    title: 'Mailboxes & Quotas', icon: <Mail className="size-3.5" />,
                    items: [
                      ['Default TTL', adminConfig.mailboxTTL],
                      ['SMTP Max Size', `${adminConfig.smtpMaxSizeMB} MB`],
                      ['Max Emails / Mailbox', adminConfig.maxEmailsPerMailbox > 0 ? String(adminConfig.maxEmailsPerMailbox) : 'Unlimited'],
                      ['Rate Limit', adminConfig.rateLimit],
                    ],
                  },
                  {
                    title: 'Security', icon: <Shield className="size-3.5" />,
                    items: [
                      ['Admin Panel', adminConfig.adminEnabled ? 'Enabled' : 'Disabled'],
                      ['Signup Policy', adminConfig.signupMode ?? 'disabled'],
                      ['API Key', adminConfig.apiKeySet ? 'Configured' : 'Not set'],
                      ['Trusted Proxies', adminConfig.trustedProxies?.length ? adminConfig.trustedProxies.join(', ') : 'None (direct TCP IP)'],
                      ['Log Level', adminConfig.logLevel],
                    ],
                  },
                  {
                    title: 'Server', icon: <ServerCrash className="size-3.5" />,
                    items: [
                      ['Version', adminConfig.version],
                    ],
                  },
                ].map(group => (
                  <div key={group.title} className="rounded-xl border border-border bg-surface-1 overflow-hidden">
                    <div className="flex items-center gap-2 px-4 py-3 border-b border-border bg-surface-2/50">
                      <span className="text-muted">{group.icon}</span>
                      <h3 className="text-sm font-semibold text-primary">{group.title}</h3>
                    </div>
                    <div className="divide-y divide-border">
                      {group.items.map(([k, v]) => (
                        <div key={k} className="flex items-center justify-between px-4 py-2.5 gap-4">
                          <span className="text-xs text-muted">{k}</span>
                          <div className="flex items-center gap-1.5 min-w-0">
                            <span className="text-xs font-mono text-primary truncate">{v}</span>
                            <CopyBtn value={v} />
                          </div>
                        </div>
                      ))}
                    </div>
                  </div>
                ))}

                {!adminConfig.envOverride && (
                  <div className="rounded-xl border border-border bg-surface-1 overflow-hidden">
                    <div className="flex items-center gap-2 px-4 py-3 border-b border-border bg-surface-2/50">
                      <KeyRound className="size-3.5 text-muted" />
                      <h3 className="text-sm font-semibold text-primary">Change Admin Password</h3>
                    </div>
                    <form onSubmit={handleChangePassword} className="p-4 space-y-3">
                      <div>
                        <label className="text-xs font-medium text-secondary block mb-1.5">Current password</label>
                        <input
                          type="password"
                          value={cpCurrent}
                          onChange={e => setCpCurrent(e.target.value)}
                          placeholder="••••••••"
                          autoComplete="current-password"
                          disabled={cpLoading}
                          className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                        />
                      </div>
                      <div>
                        <label className="text-xs font-medium text-secondary block mb-1.5">New password</label>
                        <div className="relative">
                          <input
                            type={cpShowNew ? 'text' : 'password'}
                            value={cpNew}
                            onChange={e => setCpNew(e.target.value)}
                            placeholder="••••••••"
                            autoComplete="new-password"
                            disabled={cpLoading}
                            className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 pr-9 text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                          />
                          <button
                            type="button"
                            onClick={() => setCpShowNew(v => !v)}
                            aria-pressed={cpShowNew}
                            aria-label={cpShowNew ? 'Hide password' : 'Show password'}
                            className="absolute right-2.5 top-1/2 -translate-y-1/2 text-muted hover:text-secondary transition-colors"
                          >
                            {cpShowNew ? <EyeOff className="size-3.5" /> : <Eye className="size-3.5" />}
                          </button>
                        </div>
                      </div>
                      <div>
                        <label className="text-xs font-medium text-secondary block mb-1.5">Confirm new password</label>
                        <input
                          type={cpShowNew ? 'text' : 'password'}
                          value={cpConfirm}
                          onChange={e => setCpConfirm(e.target.value)}
                          placeholder="••••••••"
                          autoComplete="new-password"
                          disabled={cpLoading}
                          className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                        />
                      </div>
                      {cpError && (
                        <div role="alert" className="rounded-lg px-3 py-2 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
                          {cpError}
                        </div>
                      )}
                      {cpSuccess && (
                        <div className="rounded-lg px-3 py-2 border bg-emerald-500/10 border-emerald-500/20 text-xs text-emerald-400">
                          Password changed successfully. Your current session remains active.
                        </div>
                      )}
                      <button
                        type="submit"
                        disabled={cpLoading}
                        className="px-3 py-1.5 bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold rounded-lg disabled:opacity-40 transition-colors"
                      >
                        {cpLoading ? 'Updating…' : 'Update password'}
                      </button>
                    </form>
                  </div>
                )}
              </>
            )}
          </div>
        )}
      </main>
    </div>
  )
}
