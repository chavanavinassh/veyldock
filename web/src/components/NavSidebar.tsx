import { lazy, Suspense, useState, useEffect, useCallback } from 'react'
import { motion, AnimatePresence } from 'framer-motion'
import {
  Inbox, Layers, Star, Archive, Paperclip, Settings,
  Copy, Check, Plus, Trash2, RotateCcw,
  Github, QrCode, X as XIcon,
  Clock, Infinity as InfinityIcon, Shield,
  PauseCircle, PlayCircle, Pencil, Send, Tag, FileEdit, Users,
} from 'lucide-react'
import { toast } from 'sonner'
import { cn, formatCountdown } from '@/lib/utils'
import { getAliasDisplayLabel } from '@/lib/inbox'
import { AliasDialog } from '@/components/AliasDialog'

const QRModal = lazy(() => import('@/components/QRModal').then(m => ({ default: m.QRModal })))
import { TTL_OPTIONS, type TTLHours } from '@/hooks/useSettings'
import { useAuth } from '@/contexts/AuthContext'
import type { MailboxTab } from '@/hooks/useMailboxTabs'
import type { Mailbox } from '@/types'

export type NavView = 'all' | 'inbox' | 'starred' | 'sent' | 'drafts' | 'archive' | 'attachments' | 'trash' | 'settings'

interface Props {
  tabs: MailboxTab[]
  activeTabId: string
  onSelectTab: (id: string) => void
  onAddTab: (
    localPart?: string,
    ttlHours?: number,
    domain?: string,
    permanent?: boolean,
    label?: string,
    notes?: string,
  ) => Promise<unknown>
  onCloseTab: (id: string) => void
  onExtendMailbox: (ttlHours: number, permanent?: boolean) => Promise<void>
  onUpdateMailbox: (patch: { label?: string; notes?: string; signature?: string; isPaused?: boolean }) => Promise<void>

  activeMailbox: Mailbox | null
  wsConnected: boolean
  loading: boolean
  emailCount: number
  allEmailCount: number
  unreadCount: number
  starredCount: number
  sentCount?: number
  draftsCount?: number
  archivedCount: number
  attachmentEmailCount: number
  trashedCount?: number
  tags?: { name: string; count: number }[]
  selectedTag?: string | null
  onSelectTag?: (tag: string | null) => void

  view: NavView
  onViewChange: (v: NavView) => void
  defaultTTLHours: TTLHours

  onCopyAddress: () => void
  onRefresh: () => void
  onDeleteMailbox: () => void
  onCompose?: () => void
  onCloseDrawer?: () => void
  drawerId?: string

  arrivalTimes?: number[]
}

function ExpiryCountdown({ expiresAt, isPermanent }: { expiresAt: string; isPermanent?: boolean }) {
  const [label, setLabel] = useState(() => (isPermanent ? 'permanent' : formatCountdown(expiresAt)))
  useEffect(() => {
    if (isPermanent) {
      setLabel('permanent')
      return
    }
    setLabel(formatCountdown(expiresAt))
    const id = setInterval(() => setLabel(formatCountdown(expiresAt)), 1_000)
    return () => clearInterval(id)
  }, [expiresAt, isPermanent])

  if (isPermanent) {
    return (
      <span className="text-xs font-mono text-emerald-400 flex items-center gap-1">
        <InfinityIcon className="size-3" /> Permanent
      </span>
    )
  }
  const expired = label === 'expired'
  return (
    <span className={cn(
      'text-xs font-mono tabular-nums',
      expired ? 'text-red-400' : 'text-amber-400/80',
    )}>
      {expired ? 'Expired' : `Expires in ${label}`}
    </span>
  )
}

function Sparkline({
  emailCount,
  arrivalTimes = [],
}: {
  emailCount: number
  arrivalTimes: number[]
}) {
  const now = Date.now()
  const windowMs = 10 * 60 * 1000
  const bucketMs = windowMs / 10

  const bars = Array.from({ length: 10 }, (_, i) => {
    if (arrivalTimes.length > 0) {
      const bucketEnd   = now - (9 - i) * bucketMs
      const bucketStart = bucketEnd - bucketMs
      const count = arrivalTimes.filter(t => t >= bucketStart && t <= bucketEnd).length
      return count > 0 ? Math.min(1, 0.35 + count * 0.4) : 0.1
    }
    const seed = (emailCount * 7 + i * 13) % 10
    return Math.max(0.12, Math.min(0.6, (seed + 2) / 14))
  })

  return (
    <div className="flex items-end gap-px h-4 mt-1">
      {bars.map((h, i) => (
        <div
          key={i}
          className={cn(
            'w-1.5 rounded-sm transition-all duration-500',
            arrivalTimes.length > 0 && h > 0.3
              ? 'bg-emerald-400/70'
              : 'bg-emerald-500/30',
          )}
          style={{ height: `${h * 100}%` }}
        />
      ))}
    </div>
  )
}

function LogoMark() {
  return (
    <img
      src="/favicon-96x96.png"
      alt="VeylDock"
      className="size-7 rounded-lg shrink-0 object-cover"
    />
  )
}

export function NavSidebar({
  tabs,
  activeTabId,
  onSelectTab,
  onAddTab,
  onCloseTab,
  onExtendMailbox,
  onUpdateMailbox,
  activeMailbox,
  wsConnected,
  loading,
  emailCount,
  allEmailCount,
  unreadCount: _unreadCount,
  starredCount,
  sentCount = 0,
  draftsCount = 0,
  archivedCount,
  attachmentEmailCount,
  trashedCount = 0,
  tags = [],
  selectedTag = null,
  onSelectTag,
  view,
  onViewChange,
  defaultTTLHours,
  onCopyAddress: _onCopyAddress,
  onRefresh,
  onDeleteMailbox,
  onCompose,
  onCloseDrawer,
  drawerId = 'veyldock-nav-drawer',
  arrivalTimes = [],
}: Props) {
  const { auth, config } = useAuth()
  const isAuthenticated = Boolean(auth?.authenticated)
  const canPermanent = Boolean(isAuthenticated && (auth?.user?.role === 'admin' || config?.allowPermanent))
  const availableDomains = config?.domains?.length ? config.domains : ['localhost']
  const maxTabs = isAuthenticated ? 50 : 5
  const quotaMax = auth?.user?.maxMailboxes ?? 0

  const [copied, setCopied] = useState(false)
  const [showQR, setShowQR] = useState(false)
  const [showAliasDialog, setShowAliasDialog] = useState(false)
  const [savingAlias, setSavingAlias] = useState(false)
  const [togglingPause, setTogglingPause] = useState(false)
  const [showNewForm, setShowNewForm] = useState(false)
  const [newLocalPart, setNewLocalPart] = useState('')
  const [newLabel, setNewLabel] = useState('')
  const [newDomain, setNewDomain] = useState(availableDomains[0])
  const [newTTL, setNewTTL] = useState<TTLHours>(defaultTTLHours)
  const [newPermanent, setNewPermanent] = useState(false)
  const [creating, setCreating] = useState(false)
  const [showDelConfirm, setShowDelConfirm] = useState(false)
  const [extending, setExtending] = useState(false)

  useEffect(() => { setNewTTL(defaultTTLHours) }, [defaultTTLHours])
  useEffect(() => {
    if (availableDomains.length > 0 && !availableDomains.includes(newDomain)) {
      setNewDomain(availableDomains[0])
    }
  }, [availableDomains, newDomain])

  const handleCopy = useCallback(() => {
    if (!activeMailbox) return
    navigator.clipboard.writeText(activeMailbox.address).then(() => {
      setCopied(true)
      setTimeout(() => setCopied(false), 1_800)
      toast.success('Address copied')
    })
  }, [activeMailbox])

  const handleCreate = useCallback(async () => {
    setCreating(true)
    try {
      await onAddTab(
        newLocalPart.trim() || undefined,
        newTTL,
        newDomain || undefined,
        newPermanent,
        newLabel.trim() || undefined,
      )
      setShowNewForm(false)
      setNewLocalPart('')
      setNewLabel('')
      setNewPermanent(false)
    } catch (err) {
      toast.error((err as Error).message ?? 'Failed to create mailbox')
    } finally {
      setCreating(false)
    }
  }, [onAddTab, newLocalPart, newTTL, newDomain, newPermanent, newLabel])

  const handleQuickTogglePause = useCallback(async () => {
    if (!activeMailbox) return
    setTogglingPause(true)
    const nextPaused = !activeMailbox.isPaused
    try {
      await onUpdateMailbox({ isPaused: nextPaused })
      toast.success(nextPaused ? 'Alias paused — new emails rejected' : 'Alias resumed')
    } catch (err) {
      toast.error((err as Error).message ?? 'Failed to update alias')
    } finally {
      setTogglingPause(false)
    }
  }, [activeMailbox, onUpdateMailbox])

  const handleSaveAlias = useCallback(async (patch: { label: string; notes: string; signature: string; isPaused: boolean }) => {
    setSavingAlias(true)
    try {
      await onUpdateMailbox(patch)
      setShowAliasDialog(false)
      toast.success('Alias updated')
    } catch (err) {
      toast.error((err as Error).message ?? 'Failed to update alias')
    } finally {
      setSavingAlias(false)
    }
  }, [onUpdateMailbox])

  const handleExtend24h = async () => {
    setExtending(true)
    try {
      await onExtendMailbox(24, false)
      toast.success('Extended expiry by 24 hours')
    } catch (err) {
      toast.error((err as Error).message ?? 'Failed to extend mailbox')
    } finally {
      setExtending(false)
    }
  }

  const handleDeleteConfirmed = useCallback(async () => {
    setShowDelConfirm(false)
    await onDeleteMailbox()
  }, [onDeleteMailbox])

  const visibleTTLs = TTL_OPTIONS.filter(opt => !opt.authOnly || isAuthenticated)

  const navItems: { id: NavView; label: string; icon: React.ReactNode; count?: number }[] = [
    { id: 'all',         label: 'All Inboxes', icon: <Layers className="size-3.5" />,    count: allEmailCount > 0 ? allEmailCount : undefined },
    { id: 'inbox',       label: 'Inbox',       icon: <Inbox className="size-3.5" />,     count: emailCount > 0 ? emailCount : undefined },
    { id: 'starred',     label: 'Starred',     icon: <Star className="size-3.5" />,      count: starredCount > 0 ? starredCount : undefined },
    { id: 'sent',        label: 'Sent',        icon: <Send className="size-3.5" />,      count: sentCount > 0 ? sentCount : undefined },
    { id: 'drafts',      label: 'Drafts',      icon: <FileEdit className="size-3.5" />,  count: draftsCount > 0 ? draftsCount : undefined },
    { id: 'archive',     label: 'Archive',     icon: <Archive className="size-3.5" />,   count: archivedCount > 0 ? archivedCount : undefined },
    { id: 'attachments', label: 'Attachments', icon: <Paperclip className="size-3.5" />, count: attachmentEmailCount > 0 ? attachmentEmailCount : undefined },
    { id: 'trash',       label: 'Trash',       icon: <Trash2 className="size-3.5" />,    count: trashedCount > 0 ? trashedCount : undefined },
    { id: 'settings',    label: 'Settings',    icon: <Settings className="size-3.5" /> },
  ]

  return (
    <>
      <aside
        id={drawerId}
        aria-label="VeylDock sidebar"
        className="w-[272px] sm:w-[280px] lg:w-[244px] h-full shrink-0 flex flex-col bg-surface-1/95 backdrop-blur-md border-r border-border overflow-hidden select-none relative shadow-2xl lg:shadow-none"
      >

        {/* ── Brand header ─────────────────────────────────────── */}
        <div className="h-12 flex items-center gap-2.5 px-4 border-b border-border shrink-0">
          <LogoMark />
          <div className="min-w-0 flex-1">
            <div className="text-[13.5px] font-bold tracking-tight text-primary leading-none">VeylDock</div>
            <div className="text-[10px] text-muted leading-none mt-1 truncate">
              {auth?.user ? `@${auth.user.username}` : 'Disposable Email'}
            </div>
          </div>
          {auth?.user?.role === 'admin' && (
            <a
              href="/admin/dashboard"
              className="icon-btn size-7 text-emerald-400 hover:bg-emerald-500/10"
              title="Admin Dashboard"
              aria-label="Admin Dashboard"
            >
              <Shield className="size-3.5" />
            </a>
          )}
          {onCloseDrawer && (
            <button
              type="button"
              onClick={onCloseDrawer}
              aria-label="Close sidebar"
              className="lg:hidden icon-btn size-8 -mr-1.5 text-muted hover:text-primary"
            >
              <XIcon className="size-4" />
            </button>
          )}
        </div>

        {/* ── Tab strip (multi-mailbox) ─────────────────────────── */}
        {tabs.length > 1 && (
          <div className="flex items-center gap-1 px-2.5 py-2 border-b border-border shrink-0 overflow-x-auto scroll-pane">
            {tabs.map((tab, i) => (
              <div key={tab.id} className="flex items-center gap-0.5 shrink-0 group">
                <button
                  onClick={() => onSelectTab(tab.id)}
                  title={tab.mailbox?.address ?? undefined}
                  className={cn(
                    'flex items-center gap-1 px-2.5 py-1 rounded-lg text-[11px] font-medium transition-colors',
                    tab.id === activeTabId
                      ? 'bg-emerald-600/15 text-emerald-600 dark:text-emerald-300 border border-emerald-600/30 shadow-sm'
                      : 'text-muted hover:text-secondary hover:bg-surface-2',
                  )}
                >
                  {tab.loading ? (
                    <span className="opacity-50">Loading…</span>
                  ) : (
                    <>
                      {tab.mailbox?.isPaused && (
                        <PauseCircle className="size-2.5 text-amber-400 shrink-0" aria-label="paused" />
                      )}
                      {(tab.mailbox?.accessRole === 'editor' || tab.mailbox?.accessRole === 'viewer' || (tab.mailbox?.sharedCount ?? 0) > 0) && (
                        <Users className="size-2.5 text-sky-400 shrink-0" aria-label="shared" />
                      )}
                      <span className="truncate max-w-[88px]">
                        {getAliasDisplayLabel(tab.mailbox) || `Tab ${i + 1}`}
                      </span>
                    </>
                  )}
                </button>
                {tabs.length > 1 && (
                  <button
                    onClick={() => onCloseTab(tab.id)}
                    aria-label="Close tab"
                    className="opacity-70 lg:opacity-0 lg:group-hover:opacity-100 focus:opacity-100 transition-opacity text-muted hover:text-secondary p-1 rounded"
                  >
                    <XIcon className="size-2.5" />
                  </button>
                )}
              </div>
            ))}
          </div>
        )}

        {/* ── Mailbox section ───────────────────────────────────── */}
        <div className="px-3 pt-3 pb-2 border-b border-border shrink-0">
          <div className="flex items-center justify-between gap-1 mb-2">
            <div className="flex items-center gap-1.5 min-w-0">
              <p className="text-[9px] font-semibold uppercase tracking-widest text-muted truncate">
                {activeMailbox?.label?.trim() || 'Your Address'}
              </p>
              {activeMailbox?.isPaused && (
                <span className="text-[9px] font-semibold px-1 py-px rounded bg-amber-500/15 text-amber-400 border border-amber-500/25 shrink-0">
                  Paused
                </span>
              )}
              {(activeMailbox?.accessRole === 'editor' || activeMailbox?.accessRole === 'viewer') && (
                <span
                  title={`Shared by @${activeMailbox.ownerUsername || 'owner'}`}
                  className="text-[9px] font-semibold px-1 py-px rounded bg-sky-500/15 text-sky-400 border border-sky-500/25 shrink-0"
                >
                  Shared ({activeMailbox.accessRole})
                </span>
              )}
              {activeMailbox && (!activeMailbox.accessRole || activeMailbox.accessRole === 'owner') && (activeMailbox.sharedCount ?? 0) > 0 && (
                <span className="text-[9px] font-semibold px-1 py-px rounded bg-sky-500/15 text-sky-400 border border-sky-500/25 shrink-0">
                  Shared ({activeMailbox.sharedCount})
                </span>
              )}
            </div>
            {isAuthenticated && quotaMax > 0 && (
              <span className="text-[9px] font-mono text-muted shrink-0">
                {tabs.length}/{quotaMax}
              </span>
            )}
          </div>

          {loading || !activeMailbox ? (
            <div className="space-y-1.5 animate-pulse">
              <div className="h-7 bg-surface-3 rounded-md" />
              <div className="h-3 bg-surface-2 rounded w-24" />
            </div>
          ) : (
            <>
              <div className="flex items-center gap-1 bg-surface-2 rounded-md px-2 py-1.5 border border-border group">
                <span className="flex-1 min-w-0 font-mono text-[11px] text-secondary truncate">
                  {activeMailbox.address}
                </span>
                <button
                  onClick={handleCopy}
                  title="Copy address"
                  aria-label="Copy address"
                  className="shrink-0 text-muted hover:text-primary transition-colors"
                >
                  {copied
                    ? <Check className="size-3 text-emerald-500" />
                    : <Copy className="size-3" />}
                </button>
                <button
                  onClick={() => setShowQR(true)}
                  title="QR code"
                  aria-label="QR code"
                  className="shrink-0 text-muted hover:text-primary transition-colors"
                >
                  <QrCode className="size-3" />
                </button>
                <button
                  onClick={() => setShowAliasDialog(true)}
                  title="Edit alias label & notes"
                  aria-label="Edit alias settings"
                  className="shrink-0 text-muted hover:text-primary transition-colors"
                >
                  <Pencil className="size-3" />
                </button>
                <button
                  onClick={() => void handleQuickTogglePause()}
                  disabled={togglingPause}
                  aria-pressed={Boolean(activeMailbox.isPaused)}
                  title={activeMailbox.isPaused ? 'Resume receiving emails' : 'Pause receiving emails'}
                  aria-label={activeMailbox.isPaused ? 'Resume receiving emails' : 'Pause receiving emails'}
                  className={cn(
                    'shrink-0 transition-colors disabled:opacity-40',
                    activeMailbox.isPaused
                      ? 'text-amber-400 hover:text-emerald-400'
                      : 'text-muted hover:text-amber-400',
                  )}
                >
                  {activeMailbox.isPaused
                    ? <PlayCircle className="size-3" />
                    : <PauseCircle className="size-3" />}
                </button>
              </div>

              {activeMailbox.notes && (
                <p className="text-[10px] text-muted truncate mt-1 px-0.5" title={activeMailbox.notes}>
                  {activeMailbox.notes}
                </p>
              )}

              <div className="flex items-center justify-between gap-1 mt-1.5 px-0.5">
                <div className="flex items-center gap-1 min-w-0">
                  <Clock className="size-2.5 text-amber-400/60 shrink-0" />
                  <ExpiryCountdown expiresAt={activeMailbox.expiresAt} isPermanent={activeMailbox.isPermanent} />
                </div>
                {!activeMailbox.isPermanent && (
                  <button
                    onClick={handleExtend24h}
                    disabled={extending}
                    title="Extend lifetime by 24 hours"
                    className="text-[10px] text-emerald-400 hover:text-emerald-300 font-medium shrink-0 disabled:opacity-40"
                  >
                    +24h
                  </button>
                )}
              </div>
            </>
          )}

          {/* New Mailbox form / button */}
          <AnimatePresence mode="wait">
            {showNewForm ? (
              <motion.div
                key="form"
                initial={{ opacity: 0, height: 0 }}
                animate={{ opacity: 1, height: 'auto' }}
                exit={{ opacity: 0, height: 0 }}
                transition={{ duration: 0.15 }}
                className="overflow-hidden mt-2"
              >
                <div className="space-y-1.5">
                  <input
                    value={newLocalPart}
                    onChange={e => setNewLocalPart(e.target.value)}
                    onKeyDown={e => e.key === 'Enter' && void handleCreate()}
                    placeholder="custom-name (optional)"
                    aria-label="Custom local part"
                    className="w-full bg-surface-2 border border-border rounded-md px-2 py-1 text-[11px] font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50 transition-colors"
                    autoFocus
                  />

                  <input
                    value={newLabel}
                    onChange={e => setNewLabel(e.target.value)}
                    onKeyDown={e => e.key === 'Enter' && void handleCreate()}
                    maxLength={60}
                    placeholder="label (e.g. Shopping)"
                    aria-label="Alias label"
                    className="w-full bg-surface-2 border border-border rounded-md px-2 py-1 text-[11px] text-primary placeholder-muted outline-none focus:border-emerald-500/50 transition-colors"
                  />

                  {availableDomains.length > 1 && (
                    <select
                      value={newDomain}
                      onChange={e => setNewDomain(e.target.value)}
                      aria-label="Select email domain"
                      className="w-full bg-surface-2 border border-border rounded-md px-2 py-1 text-[11px] font-mono text-primary outline-none focus:border-emerald-500/50"
                    >
                      {availableDomains.map(d => (
                        <option key={d} value={d}>@{d}</option>
                      ))}
                    </select>
                  )}

                  {!newPermanent && (
                    <div className="flex gap-1">
                      {visibleTTLs.map(opt => (
                        <button
                          key={opt.hours}
                          type="button"
                          onClick={() => setNewTTL(opt.hours)}
                          className={cn(
                            'flex-1 py-1 rounded text-[10px] font-medium transition-colors border',
                            newTTL === opt.hours
                              ? 'bg-emerald-600/25 text-emerald-600 dark:text-emerald-300 border-emerald-600/40'
                              : 'bg-surface-2 text-muted border-border hover:text-secondary',
                          )}
                        >
                          {opt.short}
                        </button>
                      ))}
                    </div>
                  )}

                  {canPermanent && (
                    <label className="flex items-center gap-1.5 text-[10px] text-secondary cursor-pointer py-0.5">
                      <input
                        type="checkbox"
                        checked={newPermanent}
                        onChange={e => setNewPermanent(e.target.checked)}
                        className="accent-emerald-500"
                      />
                      <span>Permanent inbox (no expiry)</span>
                    </label>
                  )}

                  <div className="flex gap-1">
                    <button
                      type="button"
                      onClick={() => { setShowNewForm(false); setNewLocalPart(''); setNewLabel(''); setNewPermanent(false) }}
                      className="flex-1 py-1 rounded text-[10px] text-muted hover:text-secondary border border-border transition-colors"
                    >
                      Cancel
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleCreate()}
                      disabled={creating}
                      className="flex-1 py-1 rounded text-[10px] font-medium bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white transition-colors"
                    >
                      {creating ? 'Creating…' : 'Create'}
                    </button>
                  </div>
                </div>
              </motion.div>
            ) : (
              <div className="mt-2 flex items-center gap-1.5">
                <motion.button
                  key="btn"
                  initial={{ opacity: 0 }}
                  animate={{ opacity: 1 }}
                  exit={{ opacity: 0 }}
                  onClick={() => setShowNewForm(true)}
                  disabled={tabs.length >= maxTabs}
                  className="flex-1 flex items-center justify-center gap-1.5 py-1.5 rounded-md border border-border text-[11px] text-secondary hover:text-primary hover:border-emerald-500/30 hover:bg-emerald-600/8 transition-all disabled:opacity-30 disabled:cursor-not-allowed"
                >
                  <Plus className="size-3" />
                  New Mailbox
                </motion.button>
                {onCompose && isAuthenticated && (
                  <button
                    type="button"
                    onClick={onCompose}
                    title="Compose or send from alias"
                    aria-label="Compose email"
                    className="flex items-center justify-center gap-1 px-2.5 py-1.5 rounded-md bg-emerald-600 hover:bg-emerald-500 text-white text-[11px] font-medium transition-colors shrink-0"
                  >
                    <Send className="size-3" />
                    Send
                  </button>
                )}
              </div>
            )}
          </AnimatePresence>
        </div>

        {/* ── Menu navigation ────────────────────────────────────── */}
        <nav aria-label="Mailbox views" className="flex-1 min-h-0 px-2.5 py-2.5 overflow-y-auto scroll-pane">
          <p className="text-[10px] font-semibold uppercase tracking-widest text-muted px-2.5 mb-1.5">Menu</p>
          <ul className="space-y-0.5">
            {navItems.map(item => {
              const active = view === item.id && !selectedTag
              return (
                <li key={item.id}>
                  <button
                    type="button"
                    onClick={() => onViewChange(item.id)}
                    aria-current={active ? 'page' : undefined}
                    className={cn(
                      'w-full flex items-center gap-2.5 px-2.5 py-2 rounded-xl text-[12.5px] font-medium transition-all text-left border touch-target',
                      active
                        ? 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300 border-emerald-500/20 shadow-sm'
                        : 'border-transparent text-secondary hover:text-primary hover:bg-surface-2/80',
                    )}
                  >
                    <span className={cn(
                      'shrink-0',
                      active ? 'text-emerald-600 dark:text-emerald-400' : 'text-muted',
                    )}>
                      {item.icon}
                    </span>
                    <span className="flex-1 truncate">{item.label}</span>
                    {item.count != null && (
                      <span className={cn(
                        'text-[10px] font-semibold px-1.5 py-0.5 rounded-full tabular-nums',
                        active
                          ? 'bg-emerald-600/25 text-emerald-700 dark:text-emerald-300'
                          : 'bg-surface-3 text-secondary',
                      )}>
                        {item.count > 99 ? '99+' : item.count}
                      </span>
                    )}
                  </button>
                </li>
              )
            })}
          </ul>
          {onSelectTag && tags.length > 0 && (
            <div className="mt-3 pt-3 border-t border-border-subtle">
              <p className="text-[10px] font-semibold uppercase tracking-widest text-muted px-2.5 mb-1.5">Tags</p>
              <ul className="space-y-0.5">
                {tags.map(tag => {
                  const active = selectedTag?.toLowerCase() === tag.name.toLowerCase()
                  return (
                    <li key={tag.name}>
                      <button
                        type="button"
                        onClick={() => onSelectTag(active ? null : tag.name)}
                        aria-current={active ? 'page' : undefined}
                        className={cn(
                          'w-full flex items-center gap-2.5 px-2.5 py-1.5 rounded-xl text-[12px] font-medium transition-all text-left border touch-target',
                          active
                            ? 'bg-emerald-500/12 text-emerald-700 dark:text-emerald-300 border-emerald-500/20'
                            : 'border-transparent text-secondary hover:text-primary hover:bg-surface-2/80',
                        )}
                      >
                        <Tag className="size-3 shrink-0" />
                        <span className="truncate flex-1">{tag.name}</span>
                        {tag.count > 0 && (
                          <span className="text-[10px] font-mono tabular-nums text-muted">{tag.count}</span>
                        )}
                      </button>
                    </li>
                  )
                })}
              </ul>
            </div>
          )}
        </nav>

        {/* ── Delete mailbox confirm ─────────────────────────────── */}
        <AnimatePresence>
          {showDelConfirm && (
            <motion.div
              initial={{ opacity: 0, y: 4 }}
              animate={{ opacity: 1, y: 0 }}
              exit={{ opacity: 0, y: 4 }}
              className="absolute inset-x-0 bottom-3 mx-2.5 bg-surface-1 border border-red-900/50 rounded-xl p-3 shadow-xl z-10"
            >
              <p className="text-[11px] text-red-500 dark:text-red-300 font-medium mb-2">Delete this mailbox?</p>
              <p className="text-[10px] text-muted mb-3">All emails will be lost. A new address will be generated.</p>
              <div className="flex gap-1.5">
                <button
                  onClick={() => setShowDelConfirm(false)}
                  className="flex-1 py-1 rounded text-[10px] text-secondary border border-border hover:text-primary transition-colors"
                >
                  Cancel
                </button>
                <button
                  onClick={handleDeleteConfirmed}
                  className="flex-1 py-1 rounded text-[10px] font-medium bg-red-600 hover:bg-red-500 text-white transition-colors"
                >
                  Delete
                </button>
              </div>
            </motion.div>
          )}
        </AnimatePresence>

        {/* ── Status footer ──────────────────────────────────────── */}
        <div className="px-3 py-3 border-t border-border shrink-0">
          <div className="flex items-center gap-2 mb-0.5">
            <span className={cn(
              'size-1.5 rounded-full shrink-0 transition-colors',
              wsConnected ? 'bg-emerald-400 shadow-[0_0_4px_rgba(52,211,153,0.6)]' : 'bg-border-muted',
            )} />
            <span className="text-[11px] font-medium text-secondary">
              {wsConnected ? 'Live' : 'Connecting…'}
            </span>
            <span className="text-[10px] text-muted ml-auto">
              {wsConnected ? 'Connected' : 'Offline'}
            </span>
          </div>
          <p className="text-[10px] text-muted leading-snug mb-2">
            Emails arrive instantly via WebSocket
          </p>
          <Sparkline emailCount={emailCount} arrivalTimes={arrivalTimes} />

          <div className="flex items-center justify-between mt-2.5">
            <div className="flex items-center gap-1">
              <button
                onClick={onRefresh}
                title="Refresh"
                aria-label="Refresh"
                className="p-1.5 rounded text-muted hover:text-secondary hover:bg-surface-2 transition-colors"
              >
                <RotateCcw className="size-3" />
              </button>
              <button
                onClick={() => setShowDelConfirm(true)}
                title="Delete mailbox"
                aria-label="Delete mailbox"
                className="p-1.5 rounded text-muted hover:text-red-400 hover:bg-red-950/20 transition-colors"
              >
                <Trash2 className="size-3" />
              </button>
            </div>
            <div className="flex items-center gap-1">
              <a
                href={auth?.setupRequired ? '/admin/setup' : auth?.user?.role === 'admin' ? '/admin/dashboard' : '/admin/login'}
                title={auth?.setupRequired ? 'Admin Setup' : auth?.user?.role === 'admin' ? 'Admin Dashboard' : 'Admin Login'}
                aria-label={auth?.setupRequired ? 'Admin Setup' : auth?.user?.role === 'admin' ? 'Admin Dashboard' : 'Admin Login'}
                className={cn(
                  'p-1.5 rounded transition-colors',
                  auth?.setupRequired
                    ? 'text-emerald-400 hover:bg-emerald-500/15'
                    : 'text-muted hover:text-secondary hover:bg-surface-2',
                )}
              >
                <Shield className="size-3" />
              </a>
              <a
                href="https://github.com/dml-labs/veyldock"
                target="_blank"
                rel="noopener noreferrer"
                title="GitHub"
                className="p-1.5 rounded text-muted hover:text-secondary hover:bg-surface-2 transition-colors"
              >
                <Github className="size-3" />
              </a>
              <button
                onClick={() => onViewChange('settings')}
                title="Settings"
                aria-label="Settings"
                className={cn(
                  'p-1.5 rounded transition-colors',
                  view === 'settings'
                    ? 'text-emerald-600 dark:text-emerald-400 bg-emerald-600/15'
                    : 'text-muted hover:text-secondary hover:bg-surface-2',
                )}
              >
                <Settings className="size-3" />
              </button>
            </div>
          </div>
        </div>
      </aside>

      {showQR && activeMailbox && (
        <Suspense fallback={null}>
          <QRModal address={activeMailbox.address} onClose={() => setShowQR(false)} />
        </Suspense>
      )}

      <AliasDialog
        open={showAliasDialog}
        mailbox={activeMailbox}
        saving={savingAlias}
        onSave={handleSaveAlias}
        onClose={() => setShowAliasDialog(false)}
      />
    </>
  )
}
