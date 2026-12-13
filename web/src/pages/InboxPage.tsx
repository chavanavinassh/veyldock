import { lazy, Suspense, useState, useCallback, useEffect, useRef, useMemo } from 'react'
import { toast } from 'sonner'
import { motion, AnimatePresence } from 'framer-motion'
import {
  X, KeyRound, PauseCircle, Shield,
  CheckSquare, Archive, ArchiveRestore, Star, MailOpen, Mail, Trash2, Search,
  Tag, RotateCcw, MessageSquare, Plus, Copy, Check, PenSquare, Sparkles,
} from 'lucide-react'
import { NavSidebar, type NavView } from '@/components/NavSidebar'
import { AppBar } from '@/components/AppBar'
import { EmailList } from '@/components/EmailList'
import { EmailDetail } from '@/components/EmailDetail'
import { CommandPalette } from '@/components/CommandPalette'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { QuickAliasDialog } from '@/components/QuickAliasDialog'
import { ComposeDialog, type ComposeMode } from '@/components/ComposeDialog'
import { DraftList } from '@/components/DraftList'

const SettingsPanel = lazy(() => import('@/components/SettingsPanel').then(m => ({ default: m.SettingsPanel })))
const QRModal = lazy(() => import('@/components/QRModal').then(m => ({ default: m.QRModal })))
import { useMailboxTabs } from '@/hooks/useMailboxTabs'
import { useWebSocket } from '@/hooks/useWebSocket'
import { useSettings } from '@/hooks/useSettings'
import { useAuth } from '@/contexts/AuthContext'
import {
  ApiError, bulkMailboxEmails, bulkMyEmails, deleteDraft, deleteEmail, emptyTrash,
  exportEmailsJSON, exportEmailsZIP, listAllMyEmails, listDrafts, markEmailRead, updateEmailFlags,
} from '@/api/client'
import {
  applyFlagsPatch, findTabIdForEmail, flagsPatchForBulkAction,
  getAliasDisplayLabel, matchesEmailSearch, mergeAllInboxEmails, resolveEmailMailboxAddress,
} from '@/lib/inbox'
import { deleteLocalDraft, extractLocalContacts, loadLocalDrafts } from '@/lib/compose'
import { groupEmailThreads, type EmailThread } from '@/lib/threads'
import { extractOTPCode } from '@/lib/otp'
import { cn, extractDisplayName } from '@/lib/utils'
import type { BulkEmailAction, Draft, Email, EmailFlagsPatch, WSMessage } from '@/types'

function TabWSBridge({
  tabId,
  address,
  onMessage,
  onDisconnect,
  onReconnect,
}: {
  tabId: string
  address: string | undefined
  onMessage: (tabId: string, msg: WSMessage) => void
  onDisconnect: (tabId: string) => void
  onReconnect: (tabId: string) => void
}) {
  const handleMessage   = useCallback((msg: WSMessage) => onMessage(tabId, msg), [tabId, onMessage])
  const handleDisconn   = useCallback(() => onDisconnect(tabId), [tabId, onDisconnect])
  const handleReconn    = useCallback(() => onReconnect(tabId), [tabId, onReconnect])
  useWebSocket(address, handleMessage, handleDisconn, handleReconn)
  return null
}

function FooterBar() {
  return (
    <footer className="hidden md:flex h-7 shrink-0 items-center justify-between px-4 border-t border-border bg-surface-1/60">
      <span className="text-[10px] text-muted">VeylDock · Self-hosted · Apache 2.0</span>
      <span className="text-[10px] text-faint">Self-hosted Email Platform</span>
    </footer>
  )
}

const VIEW_LABELS: Record<NavView, string> = {
  all: 'All Inboxes',
  inbox: 'Inbox',
  starred: 'Starred',
  sent: 'Sent',
  drafts: 'Drafts',
  archive: 'Archive',
  attachments: 'Attachments',
  trash: 'Trash',
  settings: 'Settings',
}

export default function InboxPage() {
  const { auth, config, refresh: refreshAuth, saveApiKey } = useAuth()
  const [apiKeyRequired, setApiKeyRequired] = useState(false)
  const [apiKeyInput, setApiKeyInput] = useState('')
  const [setupBannerDismissed, setSetupBannerDismissed] = useState(false)

  const handleAuthError = useCallback((err: unknown) => {
    if (err instanceof ApiError && err.status === 401) {
      if (err.code === 'api_key_required') {
        setApiKeyRequired(true)
      } else {
        void refreshAuth()
      }
    }
  }, [refreshAuth])

  const {
    tabs, activeTabId, activeTab, unreadCount,
    addTab, closeTab, setActiveTab,
    extendTabMailbox, updateTabMailbox, deleteTabMailbox, refreshTab, refreshAllTabs,
    addEmailToTab, removeEmailFromTab, removeEmailsFromTabs,
    markEmailReadInTab, updateEmailsFlagsInTabs, setTabWsConnected,
  } = useMailboxTabs({
    authenticated: Boolean(auth?.authenticated),
    userId: auth?.user?.id ?? '',
    onAuthError: handleAuthError,
  })

  const { settings, setSettings } = useSettings()

  const [selectedEmail, setSelectedEmail] = useState<Email | null>(null)
  const [view, setView] = useState<NavView>('inbox')
  const [selectedTag, setSelectedTag] = useState<string | null>(null)
  const [threadedMode, setThreadedMode] = useState(true)
  const [serverAllEmails, setServerAllEmails] = useState<Email[]>([])
  const [searchResults, setSearchResults] = useState<Email[]>([])
  const [loadingAll, setLoadingAll] = useState(false)
  const [searchingServer, setSearchingServer] = useState(false)
  const [searchQuery, setSearchQuery] = useState('')
  const [searchScope, setSearchScope] = useState<'everywhere' | 'current'>('everywhere')
  const [filter, setFilter] = useState<'all' | 'unread' | 'read'>('all')
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set())
  const [bulkBusy, setBulkBusy] = useState(false)
  const [bulkTagOpen, setBulkTagOpen] = useState(false)
  const [bulkTagInput, setBulkTagInput] = useState('')
  const [confirmBulkDelete, setConfirmBulkDelete] = useState(false)
  const [confirmEmptyTrash, setConfirmEmptyTrash] = useState(false)
  const [emptyTrashBusy, setEmptyTrashBusy] = useState(false)
  const [showQR, setShowQR] = useState(false)
  const [composeOpen, setComposeOpen] = useState(false)
  const [composeMode, setComposeMode] = useState<ComposeMode>('compose')
  const [composeRefEmail, setComposeRefEmail] = useState<Email | null>(null)
  const [composeDraft, setComposeDraft] = useState<Draft | null>(null)
  const [drafts, setDrafts] = useState<Draft[]>([])
  const [loadingDrafts, setLoadingDrafts] = useState(false)
  const [toolbarCopied, setToolbarCopied] = useState(false)
  const [arrivalTimes, setArrivalTimes] = useState<number[]>([])
  const [mobileNavOpen, setMobileNavOpen] = useState(false)
  const [mobilePane, setMobilePane] = useState<'list' | 'detail'>('list')
  const [paletteOpen, setPaletteOpen] = useState(false)
  const [quickAliasOpen, setQuickAliasOpen] = useState(() => {
    if (typeof window === 'undefined') return false
    return new URLSearchParams(window.location.search).has('quick')
  })
  const [quickSite, setQuickSite] = useState(() => {
    if (typeof window === 'undefined') return ''
    return new URLSearchParams(window.location.search).get('quick') ?? ''
  })
  const searchRef = useRef<HTMLInputElement>(null)

  const soundEnabledRef = useRef(settings.soundEnabled)
  useEffect(() => { soundEnabledRef.current = settings.soundEnabled }, [settings.soundEnabled])

  const desktopNotifyRef = useRef(settings.desktopNotifications)
  useEffect(() => { desktopNotifyRef.current = settings.desktopNotifications }, [settings.desktopNotifications])

  const prevTabId = useRef(activeTabId)
  useEffect(() => {
    if (activeTabId !== prevTabId.current) {
      prevTabId.current = activeTabId
      setSelectedEmail(null)
      setSelectedIds(new Set())
      setSearchQuery('')
      setFilter('all')
      setMobilePane('list')
    }
  }, [activeTabId])

  useEffect(() => {
    setSelectedIds(new Set())
    setBulkTagOpen(false)
  }, [view, selectedTag])

  useEffect(() => {
    const handleKeyDown = (e: KeyboardEvent) => {
      const meta = e.metaKey || e.ctrlKey
      if (meta && e.key === 'p') {
        e.preventDefault()
        setPaletteOpen(v => !v)
        return
      }
      if (meta && e.key === 'k') {
        e.preventDefault()
        searchRef.current?.focus()
        searchRef.current?.select()
        return
      }
      if (e.key === 'Escape') {
        setMobileNavOpen(v => (v ? false : v))
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [])

  const originalTitle = useRef('VeylDock')
  const faviconRef = useRef<HTMLLinkElement | null>(null)

  useEffect(() => {
    document.title = unreadCount > 0 ? `(${unreadCount}) VeylDock` : originalTitle.current
    const canvas = document.createElement('canvas')
    canvas.width = 32; canvas.height = 32
    const ctx = canvas.getContext('2d')
    if (!ctx) return
    const r = 6
    ctx.fillStyle = '#059669'
    ctx.beginPath()
    ctx.moveTo(r, 0); ctx.lineTo(32 - r, 0); ctx.quadraticCurveTo(32, 0, 32, r)
    ctx.lineTo(32, 32 - r); ctx.quadraticCurveTo(32, 32, 32 - r, 32)
    ctx.lineTo(r, 32); ctx.quadraticCurveTo(0, 32, 0, 32 - r)
    ctx.lineTo(0, r); ctx.quadraticCurveTo(0, 0, r, 0)
    ctx.closePath(); ctx.fill()
    ctx.strokeStyle = 'rgba(255,255,255,0.92)'
    ctx.lineWidth = 2
    ctx.strokeRect(4, 9, 24, 15)
    ctx.beginPath()
    ctx.moveTo(4, 9); ctx.lineTo(16, 19); ctx.lineTo(28, 9)
    ctx.stroke()
    if (unreadCount > 0) {
      const badge = unreadCount > 99 ? '99+' : String(unreadCount)
      const sz = 14
      ctx.fillStyle = '#ef4444'; ctx.beginPath()
      ctx.arc(32 - sz / 2, sz / 2, sz / 2, 0, Math.PI * 2); ctx.fill()
      ctx.fillStyle = '#ffffff'; ctx.font = `bold ${unreadCount > 9 ? 7 : 9}px sans-serif`
      ctx.textAlign = 'center'; ctx.textBaseline = 'middle'
      ctx.fillText(badge, 32 - sz / 2, sz / 2)
    }
    if (!faviconRef.current) {
      let link = document.querySelector<HTMLLinkElement>("link[rel~='icon']")
      if (!link) { link = document.createElement('link'); link.rel = 'icon'; document.head.appendChild(link) }
      faviconRef.current = link
    }
    faviconRef.current.href = canvas.toDataURL('image/png')
  }, [unreadCount])

  const playChime = useCallback(() => {
    try {
      const ctx = new AudioContext()
      const t = ctx.currentTime
      const notes = [523.25, 783.99]
      notes.forEach((freq, i) => {
        const osc  = ctx.createOscillator()
        const gain = ctx.createGain()
        osc.connect(gain); gain.connect(ctx.destination)
        osc.type = 'sine'
        osc.frequency.value = freq
        gain.gain.setValueAtTime(0.08, t + i * 0.16)
        gain.gain.exponentialRampToValueAtTime(0.001, t + i * 0.16 + 0.45)
        osc.start(t + i * 0.16)
        osc.stop(t + i * 0.16 + 0.5)
      })
      setTimeout(() => ctx.close(), 2000)
    } catch { /* AudioContext unavailable */ }
  }, [])

  const showDesktopNotification = useCallback((email: Email, tabId?: string) => {
    if (typeof Notification === 'undefined' || Notification.permission !== 'granted') return
    const otp = extractOTPCode(email)
    const title = otp
      ? `Code ${otp} · ${email.subject || email.from || 'VeylDock'}`
      : (email.subject || `New email from ${email.from || 'unknown'}`)
    const body = `From ${email.from || 'unknown'} → ${email.to}`
    const icon = '/icons/icon-192.png'
    try {
      const n = new Notification(title, { body, icon, tag: email.id })
      n.onclick = () => {
        window.focus()
        if (tabId) setActiveTab(tabId)
        setSelectedEmail(email)
        setMobilePane('detail')
        n.close()
      }
    } catch {
      void navigator.serviceWorker?.ready
        .then(reg => reg.showNotification(title, { body, icon, tag: email.id }))
        .catch(() => {})
    }
  }, [setActiveTab])

  const handleWsMessage = useCallback((tabId: string, msg: WSMessage) => {
    switch (msg.type) {
      case 'subscribed':
      case 'heartbeat':
        setTabWsConnected(tabId, true)
        break
      case 'new_email':
        if (msg.email) {
          addEmailToTab(tabId, msg.email)
          setServerAllEmails(prev => (prev.some(e => e.id === msg.email!.id) ? prev : [msg.email!, ...prev]))
          if (!msg.email.isSent) {
            setArrivalTimes(prev => [...prev.slice(-9), Date.now()])
            if (soundEnabledRef.current) playChime()
            if (desktopNotifyRef.current) showDesktopNotification(msg.email, tabId)
            if (tabId === activeTabId) {
              toast.success(`New email from ${msg.email.from || 'unknown'}`, {
                description: msg.email.subject || '(no subject)', duration: 5000,
              })
            } else {
              const tab = tabs.find(t => t.id === tabId)
              toast(`New email in ${tab?.mailbox?.localPart ?? 'another tab'}`, {
                description: msg.email.subject || '(no subject)', duration: 4000,
              })
            }
          }
        }
        break
      case 'email_update': {
        const ids = msg.emailIds?.length ? msg.emailIds : (msg.emailId ? [msg.emailId] : [])
        if (ids.length > 0 && msg.flags) {
          updateEmailsFlagsInTabs(ids, msg.flags)
          setServerAllEmails(prev => applyFlagsPatch(prev, ids, msg.flags!))
          setSearchResults(prev => applyFlagsPatch(prev, ids, msg.flags!))
          setSelectedEmail(prev => (prev && ids.includes(prev.id) ? applyFlagsPatch([prev], ids, msg.flags!)[0] : prev))
        }
        break
      }
      case 'email_delete':
        if (msg.emailId) {
          removeEmailFromTab(tabId, msg.emailId)
          setServerAllEmails(prev => prev.filter(e => e.id !== msg.emailId))
          setSearchResults(prev => prev.filter(e => e.id !== msg.emailId))
          setSelectedIds(prev => {
            if (!prev.has(msg.emailId!)) return prev
            const next = new Set(prev)
            next.delete(msg.emailId!)
            return next
          })
          setSelectedEmail(prev => (prev?.id === msg.emailId ? null : prev))
        }
        break
    }
  }, [addEmailToTab, removeEmailFromTab, updateEmailsFlagsInTabs, setTabWsConnected, activeTabId, tabs, playChime])

  const handleWsDisconnect = useCallback((tabId: string) => setTabWsConnected(tabId, false), [setTabWsConnected])
  const handleWsReconnect = useCallback((tabId: string) => { void refreshTab(tabId) }, [refreshTab])

  const isSignedInAccount = Boolean(auth?.authenticated && auth?.user && !auth.user.isEnvAdmin)

  useEffect(() => {
    if (!isSignedInAccount) {
      setServerAllEmails([])
      return
    }
    let cancelled = false
    setLoadingAll(true)
    listAllMyEmails({ archived: 'all', trashed: 'all', limit: 150 })
      .then(res => {
        if (!cancelled) setServerAllEmails(res.emails ?? [])
      })
      .catch(() => { /* fallback to open tabs */ })
      .finally(() => {
        if (!cancelled) setLoadingAll(false)
      })
    return () => { cancelled = true }
  }, [isSignedInAccount, view, selectedTag, tabs.length])

  useEffect(() => {
    if (!isSignedInAccount) {
      setDrafts(loadLocalDrafts())
      setLoadingDrafts(false)
      return
    }
    let cancelled = false
    setLoadingDrafts(true)
    listDrafts()
      .then(res => {
        if (!cancelled) setDrafts(res.drafts ?? [])
      })
      .catch(() => { /* ignore */ })
      .finally(() => {
        if (!cancelled) setLoadingDrafts(false)
      })
    return () => { cancelled = true }
  }, [isSignedInAccount])

  // Server-side Global Search when signed in and query >= 2 chars
  useEffect(() => {
    const q = searchQuery.trim()
    if (!isSignedInAccount || q.length < 2) {
      setSearchResults([])
      setSearchingServer(false)
      return
    }
    let cancelled = false
    setSearchingServer(true)
    const timer = setTimeout(() => {
      listAllMyEmails({
        q,
        archived: 'all',
        trashed: view === 'trash' ? 'true' : 'false',
        tag: selectedTag || undefined,
        mailbox: searchScope === 'current' ? activeTab?.mailbox?.address : undefined,
        limit: 100,
      })
        .then(res => {
          if (!cancelled) setSearchResults(res.emails ?? [])
        })
        .catch(() => { /* fall back to local open tabs */ })
        .finally(() => {
          if (!cancelled) setSearchingServer(false)
        })
    }, 220)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [isSignedInAccount, searchQuery, searchScope, view, selectedTag, activeTab?.mailbox?.address])

  const mailboxLabels = useMemo(() => {
    const map: Record<string, string> = {}
    for (const t of tabs) {
      if (t.mailbox) {
        map[t.mailbox.id] = getAliasDisplayLabel(t.mailbox) || t.mailbox.address
      }
    }
    return map
  }, [tabs])

  const activeEmails = activeTab?.emails ?? []
  const unifiedEmails = useMemo(
    () => mergeAllInboxEmails(tabs, serverAllEmails),
    [tabs, serverAllEmails],
  )
  const searchPool = useMemo(
    () => mergeAllInboxEmails(tabs, searchResults.length > 0 ? searchResults : serverAllEmails),
    [tabs, searchResults, serverAllEmails],
  )
  const localContacts = useMemo(
    () => extractLocalContacts(unifiedEmails),
    [unifiedEmails],
  )

  const trimmedQuery = searchQuery.trim()
  const isSearching = trimmedQuery.length > 0

  const availableTags = useMemo(() => {
    const counts = new Map<string, number>([
      ['Receipts', 0],
      ['Important', 0],
    ])
    const canonical = new Map<string, string>([
      ['receipts', 'Receipts'],
      ['important', 'Important'],
    ])
    for (const email of unifiedEmails) {
      if (email.isTrashed) continue
      for (const raw of email.tags ?? []) {
        const clean = raw.trim()
        if (!clean) continue
        const key = clean.toLowerCase()
        const display = canonical.get(key) ?? clean
        canonical.set(key, display)
        counts.set(display, (counts.get(display) ?? 0) + 1)
      }
    }
    return Array.from(counts.entries())
      .map(([name, count]) => ({ name, count }))
      .sort((a, b) => {
        const builtInOrder = (n: string) => (n === 'Receipts' ? 0 : n === 'Important' ? 1 : 2)
        const diff = builtInOrder(a.name) - builtInOrder(b.name)
        return diff !== 0 ? diff : a.name.localeCompare(b.name)
      })
  }, [unifiedEmails])

  const scopedEmails = useMemo(() => {
    if (selectedTag) {
      const needle = selectedTag.toLowerCase()
      return unifiedEmails.filter(
        e => !e.isTrashed && (e.tags ?? []).some(t => t.toLowerCase() === needle),
      )
    }
    if (view === 'all') return unifiedEmails.filter(e => !e.isSent && !e.isArchived && !e.isTrashed)
    if (view === 'sent') return unifiedEmails.filter(e => Boolean(e.isSent) && !e.isTrashed)
    if (view === 'drafts') return []
    if (view === 'starred') return unifiedEmails.filter(e => Boolean(e.isStarred) && !e.isTrashed)
    if (view === 'archive') return unifiedEmails.filter(e => Boolean(e.isArchived) && !e.isTrashed)
    if (view === 'attachments') return unifiedEmails.filter(e => !e.isArchived && !e.isTrashed && (e.attachments?.length ?? 0) > 0)
    if (view === 'trash') return unifiedEmails.filter(e => Boolean(e.isTrashed))
    return activeEmails.filter(e => !e.isSent && !e.isArchived && !e.isTrashed)
  }, [view, selectedTag, unifiedEmails, activeEmails])

  const filteredEmails = useMemo(() => {
    let list: Email[]
    if (isSearching) {
      list = searchScope === 'current' && activeTab?.mailbox
        ? searchPool.filter(e => e.mailboxId === activeTab.mailbox!.id)
        : searchPool
      list = list.filter(e => (view === 'trash' ? Boolean(e.isTrashed) : !e.isTrashed))
      if (selectedTag) {
        const needle = selectedTag.toLowerCase()
        list = list.filter(e => (e.tags ?? []).some(t => t.toLowerCase() === needle))
      }
      list = list.filter(e => matchesEmailSearch(e, trimmedQuery, mailboxLabels))
    } else {
      list = scopedEmails
    }
    if (filter === 'unread') list = list.filter(e => !e.isRead)
    if (filter === 'read')   list = list.filter(e =>  e.isRead)
    return list
  }, [isSearching, searchScope, activeTab, searchPool, view, selectedTag, trimmedQuery, mailboxLabels, scopedEmails, filter])

  const allUnarchivedCount   = useMemo(() => unifiedEmails.filter(e => !e.isSent && !e.isArchived && !e.isTrashed).length, [unifiedEmails])
  const inboxUnarchivedCount = useMemo(() => activeEmails.filter(e => !e.isSent && !e.isArchived && !e.isTrashed).length, [activeEmails])
  const starredCount         = useMemo(() => unifiedEmails.filter(e => Boolean(e.isStarred) && !e.isTrashed).length, [unifiedEmails])
  const sentCount            = useMemo(() => unifiedEmails.filter(e => Boolean(e.isSent) && !e.isTrashed).length, [unifiedEmails])
  const draftsCount          = drafts.length
  const archivedCount        = useMemo(() => unifiedEmails.filter(e => Boolean(e.isArchived) && !e.isTrashed).length, [unifiedEmails])
  const trashedCount         = useMemo(() => unifiedEmails.filter(e => Boolean(e.isTrashed)).length, [unifiedEmails])
  const attachmentEmailCount = useMemo(
    () => unifiedEmails.filter(e => !e.isArchived && !e.isTrashed && (e.attachments?.length ?? 0) > 0).length,
    [unifiedEmails],
  )

  const visibleThreads = useMemo(() => groupEmailThreads(filteredEmails), [filteredEmails])
  const allActiveThreads = useMemo(
    () => groupEmailThreads(unifiedEmails.filter(e => (view === 'trash' ? Boolean(e.isTrashed) : !e.isTrashed))),
    [unifiedEmails, view],
  )
  const displayedEmails = useMemo(
    () => (threadedMode ? visibleThreads.map(t => t.latest) : filteredEmails),
    [threadedMode, visibleThreads, filteredEmails],
  )

  const threadMeta = useMemo(() => {
    const counts: Record<string, number> = {}
    const unread: Record<string, number> = {}
    const tags: Record<string, string[]> = {}
    const participants: Record<string, string> = {}
    const threadByLead = new Map<string, EmailThread>()
    for (const thread of visibleThreads) {
      const leadId = thread.latest.id
      threadByLead.set(leadId, thread)
      counts[leadId] = thread.messages.length
      unread[leadId] = thread.unreadCount
      if (thread.tags.length > 0) tags[leadId] = thread.tags
      if (thread.participants.length > 1) {
        participants[leadId] = thread.participants
          .map(p => extractDisplayName(p) || p)
          .slice(0, 2)
          .join(', ') + (thread.participants.length > 2 ? ` +${thread.participants.length - 2}` : '')
      }
    }
    return { counts, unread, tags, participants, threadByLead }
  }, [visibleThreads])

  const selectedThread = useMemo(() => {
    if (!selectedEmail || !threadedMode) return null
    return allActiveThreads.find(t => t.messages.some(m => m.id === selectedEmail.id)) ?? null
  }, [selectedEmail, threadedMode, allActiveThreads])

  const selectedRowId = useMemo(() => {
    if (!selectedEmail) return null
    if (!threadedMode) return selectedEmail.id
    const visibleMatch = visibleThreads.find(t => t.messages.some(m => m.id === selectedEmail.id))
    return visibleMatch?.latest.id ?? selectedEmail.id
  }, [selectedEmail, threadedMode, visibleThreads])

  const patchLocalEmailFlags = useCallback((ids: string[], patch: EmailFlagsPatch) => {
    updateEmailsFlagsInTabs(ids, patch)
    setServerAllEmails(prev => applyFlagsPatch(prev, ids, patch))
    setSearchResults(prev => applyFlagsPatch(prev, ids, patch))
    setSelectedEmail(prev => (prev && ids.includes(prev.id) ? applyFlagsPatch([prev], ids, patch)[0] : prev))
  }, [updateEmailsFlagsInTabs])

  const handleSelectEmail = useCallback((email: Email) => {
    setSelectedEmail(email)
    setMobilePane('detail')
    if (!email.isRead) {
      const ownerTabId = findTabIdForEmail(email, tabs, activeTabId)
      const addr = resolveEmailMailboxAddress(email, tabs, activeTab?.mailbox?.address ?? '')
      if (ownerTabId) markEmailReadInTab(ownerTabId, email.id)
      patchLocalEmailFlags([email.id], { isRead: true })
      if (addr) {
        void markEmailRead(addr, email.id).catch(() => {})
      }
    }
  }, [tabs, activeTabId, activeTab, markEmailReadInTab, patchLocalEmailFlags])

  const handleToggleEmailFlag = useCallback(async (
    email: Email,
    patch: EmailFlagsPatch,
    successMsg?: string,
  ) => {
    const addr = resolveEmailMailboxAddress(email, tabs, activeTab?.mailbox?.address ?? '')
    if (!addr) return
    const revert: EmailFlagsPatch = {
      ...(patch.isRead !== undefined ? { isRead: email.isRead } : {}),
      ...(patch.isStarred !== undefined ? { isStarred: Boolean(email.isStarred) } : {}),
      ...(patch.isArchived !== undefined ? { isArchived: Boolean(email.isArchived) } : {}),
      ...(patch.isTrashed !== undefined ? { isTrashed: Boolean(email.isTrashed) } : {}),
      ...(patch.addTag !== undefined || patch.removeTag !== undefined || patch.tags !== undefined
        ? { tags: email.tags ?? [] }
        : {}),
    }
    patchLocalEmailFlags([email.id], patch)
    try {
      await updateEmailFlags(addr, email.id, patch)
      if (successMsg) toast.success(successMsg)
    } catch {
      patchLocalEmailFlags([email.id], revert)
      toast.error('Failed to sync email state')
    }
  }, [tabs, activeTab, patchLocalEmailFlags])

  const handleToggleStar = useCallback((email: Email) => {
    const next = !email.isStarred
    void handleToggleEmailFlag(email, { isStarred: next })
  }, [handleToggleEmailFlag])

  const handleToggleArchive = useCallback((email: Email) => {
    const next = !email.isArchived
    void handleToggleEmailFlag(email, { isArchived: next }, next ? 'Moved to Archive' : 'Restored to Inbox')
  }, [handleToggleEmailFlag])

  const handleToggleRead = useCallback((email: Email) => {
    const next = !email.isRead
    void handleToggleEmailFlag(email, { isRead: next })
  }, [handleToggleEmailFlag])

  const handleAddTag = useCallback((email: Email, tag: string) => {
    void handleToggleEmailFlag(email, { addTag: tag }, `Tagged "${tag}"`)
  }, [handleToggleEmailFlag])

  const handleRemoveTag = useCallback((email: Email, tag: string) => {
    void handleToggleEmailFlag(email, { removeTag: tag })
  }, [handleToggleEmailFlag])

  const handleRestoreEmail = useCallback((email: Email) => {
    void handleToggleEmailFlag(email, { isTrashed: false }, 'Restored from Trash')
    if (view === 'trash' && selectedEmail?.id === email.id) {
      setSelectedEmail(null)
      setMobilePane('list')
    }
  }, [handleToggleEmailFlag, view, selectedEmail])

  const handleToggleSelect = useCallback((id: string) => {
    setSelectedIds(prev => {
      const next = new Set(prev)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }, [])

  const handleSelectAllToggle = useCallback(() => {
    if (displayedEmails.length === 0) return
    const allChecked = displayedEmails.every(e => selectedIds.has(e.id))
    if (allChecked) {
      setSelectedIds(new Set())
    } else {
      setSelectedIds(new Set(displayedEmails.slice(0, 200).map(e => e.id)))
    }
  }, [displayedEmails, selectedIds])

  const expandSelectedEmailIds = useCallback((idsSet: Set<string>) => {
    if (!threadedMode) return Array.from(idsSet).slice(0, 200)
    const out = new Set<string>()
    for (const id of idsSet) {
      const thread = threadMeta.threadByLead.get(id)
      if (thread) {
        for (const msg of thread.messages) {
          out.add(msg.id)
          if (out.size >= 200) break
        }
      } else {
        out.add(id)
      }
      if (out.size >= 200) break
    }
    return Array.from(out)
  }, [threadedMode, threadMeta.threadByLead])

  const handleBulkAction = useCallback(async (action: BulkEmailAction, tag?: string) => {
    const ids = expandSelectedEmailIds(selectedIds)
    if (ids.length === 0) return
    setBulkBusy(true)
    try {
      const patch = flagsPatchForBulkAction(action, tag)
      if (isSignedInAccount) {
        await bulkMyEmails(ids, action, tag)
      } else {
        const grouped = new Map<string, string[]>()
        for (const id of ids) {
          const email = searchPool.find(e => e.id === id)
          const addr = resolveEmailMailboxAddress(email, tabs, activeTab?.mailbox?.address ?? '')
          if (!addr) continue
          const list = grouped.get(addr) ?? []
          list.push(id)
          grouped.set(addr, list)
        }
        await Promise.all(
          Array.from(grouped.entries()).map(([addr, groupIds]) =>
            bulkMailboxEmails(addr, groupIds, action, tag),
          ),
        )
      }

      if (action === 'delete') {
        const idSet = new Set(ids)
        removeEmailsFromTabs(ids)
        setServerAllEmails(prev => prev.filter(e => !idSet.has(e.id)))
        setSearchResults(prev => prev.filter(e => !idSet.has(e.id)))
        if (selectedEmail && idSet.has(selectedEmail.id)) {
          setSelectedEmail(null)
          setMobilePane('list')
        }
        toast.success(`Deleted ${ids.length} email${ids.length !== 1 ? 's' : ''} permanently`)
      } else if (patch) {
        patchLocalEmailFlags(ids, patch)
        if ((action === 'trash' || action === 'untrash') && selectedEmail && ids.includes(selectedEmail.id)) {
          setSelectedEmail(null)
          setMobilePane('list')
        }
        const labels: Record<Exclude<BulkEmailAction, 'delete'>, string> = {
          read: 'Marked as read',
          unread: 'Marked as unread',
          star: 'Starred',
          unstar: 'Unstarred',
          archive: 'Archived',
          unarchive: 'Restored to Inbox',
          trash: 'Moved to Trash',
          untrash: 'Restored from Trash',
          tag: `Tagged "${tag ?? ''}"`,
          untag: `Removed tag "${tag ?? ''}"`,
        }
        toast.success(`${labels[action]} (${ids.length})`)
      }
      setSelectedIds(new Set())
      setBulkTagOpen(false)
      setBulkTagInput('')
    } catch {
      toast.error('Bulk action failed')
    } finally {
      setBulkBusy(false)
      setConfirmBulkDelete(false)
    }
  }, [
    expandSelectedEmailIds, selectedIds, isSignedInAccount, searchPool, tabs, activeTab,
    removeEmailsFromTabs, selectedEmail, patchLocalEmailFlags,
  ])

  const handleEmailClose = useCallback(() => {
    if (window.innerWidth < 768) {
      setMobilePane('list')
    } else {
      setSelectedEmail(null)
    }
  }, [])

  const handleDeleteEmail = useCallback(async (id: string) => {
    const target = selectedEmail?.id === id
      ? selectedEmail
      : searchPool.find(e => e.id === id)
    const addr = resolveEmailMailboxAddress(target, tabs, activeTab?.mailbox?.address ?? '')
    if (!addr) return
    if (target && !target.isTrashed) {
      await handleToggleEmailFlag(target, { isTrashed: true }, 'Moved to Trash')
      if (selectedEmail?.id === id) { setSelectedEmail(null); setMobilePane('list') }
      return
    }
    const ownerTabId = target ? findTabIdForEmail(target, tabs, activeTabId) : activeTabId
    try {
      await deleteEmail(addr, id)
      if (ownerTabId) removeEmailFromTab(ownerTabId, id)
      setServerAllEmails(prev => prev.filter(e => e.id !== id))
      setSearchResults(prev => prev.filter(e => e.id !== id))
      setSelectedIds(prev => {
        if (!prev.has(id)) return prev
        const next = new Set(prev)
        next.delete(id)
        return next
      })
      if (selectedEmail?.id === id) { setSelectedEmail(null); setMobilePane('list') }
      toast.success('Email permanently deleted')
    } catch {
      toast.error('Failed to delete email')
    }
  }, [selectedEmail, searchPool, tabs, activeTab, activeTabId, removeEmailFromTab, handleToggleEmailFlag])

  const handleEmptyTrash = useCallback(async () => {
    setEmptyTrashBusy(true)
    try {
      const trashed = unifiedEmails.filter(e => Boolean(e.isTrashed))
      const trashedIds = trashed.map(e => e.id)
      const idSet = new Set(trashedIds)
      if (isSignedInAccount) {
        await emptyTrash()
      } else if (trashedIds.length > 0) {
        const grouped = new Map<string, string[]>()
        for (const email of trashed) {
          const addr = resolveEmailMailboxAddress(email, tabs, activeTab?.mailbox?.address ?? '')
          if (!addr) continue
          const list = grouped.get(addr) ?? []
          list.push(email.id)
          grouped.set(addr, list)
        }
        await Promise.all(
          Array.from(grouped.entries()).map(([addr, ids]) => bulkMailboxEmails(addr, ids, 'delete')),
        )
      }
      if (trashedIds.length > 0) {
        removeEmailsFromTabs(trashedIds)
        setServerAllEmails(prev => prev.filter(e => !idSet.has(e.id)))
        setSearchResults(prev => prev.filter(e => !idSet.has(e.id)))
        setSelectedIds(new Set())
        if (selectedEmail && idSet.has(selectedEmail.id)) {
          setSelectedEmail(null)
          setMobilePane('list')
        }
      }
      toast.success('Trash emptied')
    } catch {
      toast.error('Failed to empty Trash')
    } finally {
      setEmptyTrashBusy(false)
      setConfirmEmptyTrash(false)
    }
  }, [unifiedEmails, isSignedInAccount, tabs, activeTab, removeEmailsFromTabs, selectedEmail])

  const handleDeleteMailbox = useCallback(async () => {
    if (!activeTab) return
    try {
      await deleteTabMailbox(activeTabId)
      setSelectedEmail(null)
      setMobilePane('list')
      toast.success('Mailbox deleted — new address generated')
    } catch {
      toast.error('Failed to delete mailbox')
    }
  }, [activeTab, activeTabId, deleteTabMailbox])

  const handleAddTab = useCallback(async (
    localPart?: string,
    ttlHours?: number,
    domain?: string,
    permanent?: boolean,
    label?: string,
    notes?: string,
  ) => {
    try { return await addTab(localPart, ttlHours, domain, permanent, label, notes) }
    catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to create mailbox')
      throw err
    }
  }, [addTab])

  const handleCloseQuickAlias = useCallback(() => {
    setQuickAliasOpen(false)
    if (typeof window !== 'undefined' && window.location.search) {
      const url = new URL(window.location.href)
      if (url.searchParams.has('quick')) {
        url.searchParams.delete('quick')
        window.history.replaceState({}, '', url.pathname + url.search + url.hash)
      }
    }
  }, [])

  const handleExtendMailbox = useCallback(async (ttlHours: number, permanent = false) => {
    await extendTabMailbox(activeTabId, ttlHours, permanent)
  }, [extendTabMailbox, activeTabId])

  const handleUpdateMailbox = useCallback(async (patch: { label?: string; notes?: string; signature?: string; isPaused?: boolean }) => {
    await updateTabMailbox(activeTabId, patch)
  }, [updateTabMailbox, activeTabId])

  const openFreshCompose = useCallback((nextMode: ComposeMode = 'compose', refEmail: Email | null = null) => {
    setComposeDraft(null)
    setComposeMode(nextMode)
    setComposeRefEmail(refEmail)
    setComposeOpen(true)
  }, [])

  const handleOpenDraft = useCallback((draft: Draft) => {
    const refId = draft.replyToEmailId || draft.forwardEmailId
    const refEmail = refId ? (unifiedEmails.find(e => e.id === refId) ?? null) : null
    setComposeDraft(draft)
    setComposeMode(draft.mode ?? 'compose')
    setComposeRefEmail(refEmail)
    setComposeOpen(true)
  }, [unifiedEmails])

  const handleDiscardDraftItem = useCallback(async (id: string) => {
    if (isSignedInAccount) {
      try {
        await deleteDraft(id)
      } catch {
        toast.error('Failed to delete draft')
        return
      }
    } else {
      deleteLocalDraft(id)
    }
    setDrafts(prev => prev.filter(d => d.id !== id))
    toast.success('Draft discarded')
  }, [isSignedInAccount])

  const handleSentEmail = useCallback((sentEmail?: Email) => {
    if (!sentEmail) return
    const ownerTab = tabs.find(t => t.mailbox?.id === sentEmail.mailboxId)
    if (ownerTab) addEmailToTab(ownerTab.id, sentEmail)
    setServerAllEmails(prev => (prev.some(e => e.id === sentEmail.id) ? prev : [sentEmail, ...prev]))
  }, [tabs, addEmailToTab])

  const handleTogglePause = useCallback(async () => {
    const mb = activeTab?.mailbox
    if (!mb) return
    const next = !mb.isPaused
    try {
      await updateTabMailbox(activeTabId, { isPaused: next })
      toast.success(next ? 'Alias paused — new emails rejected' : 'Alias resumed')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to update alias')
    }
  }, [activeTab, activeTabId, updateTabMailbox])

  const handleRefresh = useCallback(async () => {
    if (view !== 'inbox') {
      await refreshAllTabs()
      if (isSignedInAccount) {
        try {
          const [res, draftsRes] = await Promise.all([
            listAllMyEmails({ archived: 'all', trashed: 'all', limit: 150 }),
            listDrafts(),
          ])
          setServerAllEmails(res.emails ?? [])
          setDrafts(draftsRes.drafts ?? [])
        } catch { /* ignore */ }
      } else {
        setDrafts(loadLocalDrafts())
      }
      return
    }
    await refreshTab(activeTabId)
  }, [view, refreshAllTabs, refreshTab, activeTabId, isSignedInAccount])

  const handleCopyAddress = useCallback(() => {
    if (!activeTab?.mailbox) return
    navigator.clipboard.writeText(activeTab.mailbox.address).then(() => {
      setToolbarCopied(true)
      setTimeout(() => setToolbarCopied(false), 1_800)
      toast.success('Address copied')
    })
  }, [activeTab])

  const handleExportJSON = useCallback(() => {
    if (scopedEmails.length === 0) { toast.error('No emails to export'); return }
    const prefix = view === 'all' ? 'all_inboxes' : (activeTab?.mailbox?.localPart ?? 'inbox')
    exportEmailsJSON(scopedEmails, `${prefix}_${new Date().toISOString().slice(0, 10)}.json`)
    toast.success(`Exported ${scopedEmails.length} email${scopedEmails.length !== 1 ? 's' : ''} as JSON`)
  }, [scopedEmails, view, activeTab])

  const handleExportZIP = useCallback(async () => {
    if (scopedEmails.length === 0) { toast.error('No emails to export'); return }
    const prefix = view === 'all' ? 'all_inboxes' : (activeTab?.mailbox?.localPart ?? 'inbox')
    try {
      await exportEmailsZIP(scopedEmails, `${prefix}_${new Date().toISOString().slice(0, 10)}.zip`)
      toast.success('Exported as .eml ZIP')
    } catch { toast.error('Export failed') }
  }, [scopedEmails, view, activeTab])

  if (apiKeyRequired) {
    return (
      <div className="min-h-dvh bg-surface-0 bg-mesh flex items-center justify-center px-4 py-8 pt-safe pb-safe">
        <form
          onSubmit={async e => {
            e.preventDefault()
            await saveApiKey(apiKeyInput)
            setApiKeyRequired(false)
            window.location.reload()
          }}
          className="w-full max-w-sm bg-surface-1 border border-border rounded-2xl p-6 shadow-2xl space-y-4"
        >
          <div className="flex items-center gap-2.5">
            <div className="size-8 rounded-lg bg-emerald-500/15 flex items-center justify-center">
              <KeyRound className="size-4 text-emerald-400" />
            </div>
            <div>
              <h1 className="text-sm font-semibold text-primary">API Key Required</h1>
              <p className="text-xs text-muted">Enter the server API key or sign in with an account.</p>
            </div>
          </div>
          <input
            type="password"
            required
            value={apiKeyInput}
            onChange={e => setApiKeyInput(e.target.value)}
            placeholder="X-API-Key"
            className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-sm text-primary"
          />
          <div className="flex gap-2">
            <a
              href="/login"
              className="flex-1 text-center py-2 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary"
            >
              User Login
            </a>
            <button
              type="submit"
              className="flex-1 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold"
            >
              Continue
            </button>
          </div>
        </form>
      </div>
    )
  }

  return (
    <div className="h-dvh flex flex-col overflow-hidden bg-surface-0">
      <div className="pointer-events-none fixed inset-0 overflow-hidden">
        <div className="absolute -top-40 left-40 w-[500px] h-[280px] bg-emerald-900/6 rounded-full blur-3xl" />
      </div>

      {tabs.map(tab => (
        <TabWSBridge
          key={tab.id}
          tabId={tab.id}
          address={tab.mailbox?.address}
          onMessage={handleWsMessage}
          onDisconnect={handleWsDisconnect}
          onReconnect={handleWsReconnect}
        />
      ))}

      <AppBar
        activeMailbox={activeTab?.mailbox ?? null}
        wsConnected={activeTab?.wsConnected ?? false}
        toolbarCopied={toolbarCopied}
        onCopyAddress={handleCopyAddress}
        onQROpen={() => setShowQR(true)}
        onRefresh={() => void handleRefresh()}
        onDeleteMailbox={handleDeleteMailbox}
        searchQuery={searchQuery}
        onSearchChange={setSearchQuery}
        searchRef={searchRef}
        view={view}
        totalAliases={tabs.length}
        onTogglePause={() => void handleTogglePause()}
        onMenuToggle={() => setMobileNavOpen(v => !v)}
        menuOpen={mobileNavOpen}
        navDrawerId="veyldock-nav-drawer"
        onCompose={Boolean(auth?.authenticated) ? () => openFreshCompose('compose', null) : undefined}
        onQuickAlias={() => {
          setQuickSite('')
          setQuickAliasOpen(true)
        }}
      />

      {auth?.setupRequired && !setupBannerDismissed && (
        <div
          role="status"
          className="shrink-0 px-3 sm:px-4 py-2 border-b border-emerald-500/25 bg-emerald-500/10 flex flex-wrap items-center justify-between gap-2 text-xs z-20"
        >
          <div className="flex items-center gap-2 min-w-0">
            <Shield className="size-3.5 text-emerald-400 shrink-0" />
            <span className="text-primary font-medium truncate">
              First-run Admin Setup pending — configure your admin login, custom domain &amp; privacy mode.
            </span>
          </div>
          <div className="flex items-center gap-2 shrink-0">
            <a
              href="/admin/setup"
              className="px-2.5 py-1 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-[11px] font-semibold transition-colors"
            >
              Setup Admin
            </a>
            <button
              type="button"
              onClick={() => setSetupBannerDismissed(true)}
              aria-label="Dismiss setup notice"
              className="p-1 rounded text-muted hover:text-primary transition-colors"
            >
              <X className="size-3.5" />
            </button>
          </div>
        </div>
      )}

      <main className="flex-1 flex overflow-hidden min-h-0 relative">
        {mobileNavOpen && (
          <div
            className="fixed inset-0 z-30 bg-black/60 backdrop-blur-sm lg:hidden"
            onClick={() => setMobileNavOpen(false)}
            aria-hidden="true"
          />
        )}

        <div className={cn(
          'fixed inset-y-0 left-0 z-40 transition-[transform,visibility] duration-200 ease-out',
          'lg:relative lg:z-auto lg:translate-x-0 lg:visible',
          mobileNavOpen ? 'translate-x-0 visible' : '-translate-x-full invisible',
        )}>
          <NavSidebar
            drawerId="veyldock-nav-drawer"
            onCloseDrawer={() => setMobileNavOpen(false)}
            tabs={tabs}
            activeTabId={activeTabId}
            onSelectTab={id => {
              setActiveTab(id)
              setSelectedTag(null)
              if (view === 'all' || view === 'trash' || view === 'sent' || view === 'drafts') setView('inbox')
              setMobileNavOpen(false)
            }}
            onAddTab={handleAddTab}
            onCloseTab={closeTab}
            onExtendMailbox={handleExtendMailbox}
            onUpdateMailbox={handleUpdateMailbox}
            activeMailbox={activeTab?.mailbox ?? null}
            wsConnected={activeTab?.wsConnected ?? false}
            loading={activeTab?.loading ?? true}
            emailCount={inboxUnarchivedCount}
            allEmailCount={allUnarchivedCount}
            unreadCount={unreadCount}
            starredCount={starredCount}
            sentCount={sentCount}
            draftsCount={draftsCount}
            archivedCount={archivedCount}
            attachmentEmailCount={attachmentEmailCount}
            trashedCount={trashedCount}
            tags={availableTags}
            selectedTag={selectedTag}
            onSelectTag={tag => {
              setSelectedTag(tag)
              if (tag && view === 'settings') setView('all')
              setMobileNavOpen(false)
            }}
            view={view}
            onViewChange={v => { setSelectedTag(null); setView(v); setMobileNavOpen(false) }}
            defaultTTLHours={settings.defaultTTLHours}
            onCopyAddress={handleCopyAddress}
            onRefresh={() => void handleRefresh()}
            onDeleteMailbox={handleDeleteMailbox}
            onCompose={() => openFreshCompose('compose', null)}
            arrivalTimes={arrivalTimes}
          />
        </div>

        <AnimatePresence mode="wait">
          {view === 'settings' ? (
            <Suspense
              fallback={
                <div className="flex-1 flex items-center justify-center">
                  <div className="size-5 border-2 border-emerald-500 border-t-transparent rounded-full animate-spin" />
                </div>
              }
            >
              <SettingsPanel
                key="settings"
                defaultTTLHours={settings.defaultTTLHours}
                onDefaultTTLChange={h => setSettings({ defaultTTLHours: h })}
                tabs={tabs}
                activeMailbox={activeTab?.mailbox ?? null}
                activeEmails={activeEmails}
                soundEnabled={settings.soundEnabled}
                onSoundToggle={() => setSettings({ soundEnabled: !settings.soundEnabled })}
                desktopNotifications={settings.desktopNotifications}
                onDesktopNotificationsToggle={enabled => setSettings({ desktopNotifications: enabled })}
                onTestDesktopNotification={() => {
                  showDesktopNotification({
                    id: 'test-desktop',
                    mailboxId: activeTab?.mailbox?.id ?? 'test',
                    from: 'alerts@veyldock.local',
                    to: activeTab?.mailbox?.address ?? 'you@veyldock.local',
                    subject: 'Test Alert · Verification Code 482910',
                    bodyText: 'Desktop notifications are enabled.',
                    bodyHtml: '',
                    headers: {},
                    size: 64,
                    isRead: false,
                    receivedAt: new Date().toISOString(),
                  }, activeTabId)
                }}
                blockRemoteImages={settings.blockRemoteImages}
                onBlockRemoteImagesToggle={() => setSettings({ blockRemoteImages: !settings.blockRemoteImages })}
                onOutboundChanged={() => void refreshAuth()}
                onOpenQuickAlias={site => {
                  setQuickSite(site ?? '')
                  setQuickAliasOpen(true)
                }}
              />
            </Suspense>
          ) : (
            <motion.div
              key="inbox"
              initial={{ opacity: 0 }}
              animate={{ opacity: 1 }}
              exit={{ opacity: 0 }}
              transition={{ duration: 0.15 }}
              className="flex-1 flex min-w-0 overflow-hidden"
            >
              <div className={cn(
                'w-full md:w-[296px] lg:w-[316px] xl:w-[356px] shrink-0 flex flex-col border-r border-border bg-surface-1/90',
                mobilePane === 'detail' ? 'hidden md:flex' : 'flex',
              )}>
                <div className="flex items-center gap-2 px-3 py-2.5 border-b border-border shrink-0">
                  <span className="text-sm font-semibold text-primary truncate">
                    {isSearching ? 'Search' : selectedTag ? selectedTag : VIEW_LABELS[view]}
                  </span>
                  {(view === 'drafts' && !isSearching ? drafts.length : displayedEmails.length) > 0 && (
                    <span className="text-xs font-semibold px-1.5 py-0.5 rounded-full bg-surface-3 text-secondary">
                      {view === 'drafts' && !isSearching ? drafts.length : displayedEmails.length}
                    </span>
                  )}
                  <div className="ml-auto flex items-center gap-0.5">
                    {(view !== 'drafts' || isSearching) && (
                      <>
                        {(['all', 'unread', 'read'] as const).map(f => (
                          <button
                            key={f}
                            onClick={() => setFilter(f)}
                            className={cn(
                              'px-2 py-0.5 rounded text-[10px] font-medium capitalize transition-colors',
                              filter === f
                                ? 'bg-surface-3 text-primary'
                                : 'text-muted hover:text-secondary',
                            )}
                          >
                            {f}
                          </button>
                        ))}
                        <button
                          type="button"
                          onClick={() => setThreadedMode(v => !v)}
                          title={threadedMode ? 'Threaded conversations on (click to ungroup)' : 'Threaded conversations off (click to group)'}
                          aria-label={threadedMode ? 'Disable conversation threading' : 'Enable conversation threading'}
                          className={cn(
                            'ml-0.5 p-1 rounded transition-colors',
                            threadedMode
                              ? 'text-emerald-400 bg-emerald-500/15'
                              : 'text-muted hover:text-primary',
                          )}
                        >
                          <MessageSquare className="size-3.5" />
                        </button>
                      </>
                    )}
                    {view === 'trash' && filteredEmails.length > 0 && (
                      <button
                        type="button"
                        onClick={() => setConfirmEmptyTrash(true)}
                        title="Empty Trash"
                        className="ml-0.5 px-1.5 py-0.5 rounded text-[10px] font-semibold text-red-400 hover:bg-red-950/30 transition-colors"
                      >
                        Empty
                      </button>
                    )}
                    {displayedEmails.length > 0 && (
                      <button
                        type="button"
                        onClick={handleSelectAllToggle}
                        title={displayedEmails.every(e => selectedIds.has(e.id)) ? 'Clear selection' : 'Select all visible'}
                        aria-label={displayedEmails.every(e => selectedIds.has(e.id)) ? 'Clear selection' : 'Select all visible'}
                        className={cn(
                          'ml-0.5 p-1 rounded transition-colors',
                          selectedIds.size > 0
                            ? 'text-emerald-400 bg-emerald-500/15'
                            : 'text-muted hover:text-primary',
                        )}
                      >
                        <CheckSquare className="size-3.5" />
                      </button>
                    )}
                  </div>
                </div>

                {/* Mobile search bar */}
                <div className="sm:hidden px-3 py-2 border-b border-border-subtle shrink-0">
                  <div className="flex items-center gap-1.5 bg-surface-0 border border-border rounded-lg px-2.5 h-7">
                    <Search className="size-3 text-muted shrink-0" />
                    <input
                      value={searchQuery}
                      onChange={e => setSearchQuery(e.target.value)}
                      placeholder="Global search…"
                      aria-label="Global search emails mobile"
                      className="flex-1 min-w-0 bg-transparent text-xs text-primary placeholder-muted outline-none"
                    />
                    {searchQuery && (
                      <button
                        type="button"
                        onClick={() => setSearchQuery('')}
                        aria-label="Clear mobile search"
                        className="text-muted hover:text-secondary"
                      >
                        <X className="size-3" />
                      </button>
                    )}
                  </div>
                </div>

                {/* Bulk action toolbar */}
                {selectedIds.size > 0 && (
                  <div className="border-b border-emerald-500/20 bg-emerald-500/10 shrink-0">
                    <div className="px-3 py-1.5 flex items-center justify-between gap-1.5">
                      <span className="text-[11px] font-semibold text-emerald-400 tabular-nums">
                        {selectedIds.size} selected
                      </span>
                      <div className="flex items-center gap-0.5">
                        <button
                          type="button"
                          disabled={bulkBusy}
                          onClick={() => void handleBulkAction('read')}
                          title="Mark selected as read"
                          aria-label="Mark selected as read"
                          className="icon-btn size-6 text-secondary hover:text-primary"
                        >
                          <MailOpen className="size-3" />
                        </button>
                        <button
                          type="button"
                          disabled={bulkBusy}
                          onClick={() => void handleBulkAction('unread')}
                          title="Mark selected as unread"
                          aria-label="Mark selected as unread"
                          className="icon-btn size-6 text-secondary hover:text-primary"
                        >
                          <Mail className="size-3" />
                        </button>
                        <button
                          type="button"
                          disabled={bulkBusy}
                          onClick={() => {
                            const selectedList = displayedEmails.filter(e => selectedIds.has(e.id))
                            const allStarred = selectedList.length > 0 && selectedList.every(e => Boolean(e.isStarred))
                            void handleBulkAction(allStarred ? 'unstar' : 'star')
                          }}
                          title="Star / Unstar selected"
                          aria-label="Star or unstar selected"
                          className="icon-btn size-6 text-secondary hover:text-amber-400"
                        >
                          <Star className="size-3" />
                        </button>
                        <button
                          type="button"
                          disabled={bulkBusy}
                          onClick={() => setBulkTagOpen(v => !v)}
                          title="Tag selected"
                          aria-label="Tag selected"
                          className={cn(
                            'icon-btn size-6',
                            bulkTagOpen ? 'text-emerald-400 bg-emerald-500/15' : 'text-secondary hover:text-primary',
                          )}
                        >
                          <Tag className="size-3" />
                        </button>
                        {view === 'trash' ? (
                          <button
                            type="button"
                            disabled={bulkBusy}
                            onClick={() => void handleBulkAction('untrash')}
                            title="Restore selected from Trash"
                            aria-label="Restore selected from Trash"
                            className="icon-btn size-6 text-secondary hover:text-emerald-400"
                          >
                            <RotateCcw className="size-3" />
                          </button>
                        ) : (
                          <button
                            type="button"
                            disabled={bulkBusy}
                            onClick={() => void handleBulkAction(view === 'archive' ? 'unarchive' : 'archive')}
                            title={view === 'archive' ? 'Restore selected to Inbox' : 'Archive selected'}
                            aria-label={view === 'archive' ? 'Restore selected to Inbox' : 'Archive selected'}
                            className="icon-btn size-6 text-secondary hover:text-emerald-400"
                          >
                            {view === 'archive' ? <ArchiveRestore className="size-3" /> : <Archive className="size-3" />}
                          </button>
                        )}
                        <button
                          type="button"
                          disabled={bulkBusy}
                          onClick={() => {
                            if (view === 'trash') {
                              setConfirmBulkDelete(true)
                            } else {
                              void handleBulkAction('trash')
                            }
                          }}
                          title={view === 'trash' ? 'Delete selected forever' : 'Move selected to Trash'}
                          aria-label={view === 'trash' ? 'Delete selected forever' : 'Move selected to Trash'}
                          className="icon-btn size-6 text-secondary hover:text-red-400"
                        >
                          <Trash2 className="size-3" />
                        </button>
                        <button
                          type="button"
                          onClick={() => { setSelectedIds(new Set()); setBulkTagOpen(false) }}
                          title="Clear selection"
                          aria-label="Clear selection"
                          className="icon-btn size-6 text-muted hover:text-primary"
                        >
                          <X className="size-3" />
                        </button>
                      </div>
                    </div>
                    {bulkTagOpen && (
                      <div className="px-3 pb-2 pt-1 border-t border-emerald-500/15 flex flex-wrap items-center gap-1">
                        {availableTags.map(t => (
                          <button
                            key={t.name}
                            type="button"
                            disabled={bulkBusy}
                            onClick={() => void handleBulkAction('tag', t.name)}
                            className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded bg-surface-1 border border-border text-[10px] text-secondary hover:text-primary hover:border-emerald-500/40"
                          >
                            <Plus className="size-2.5" /> {t.name}
                          </button>
                        ))}
                        <form
                          onSubmit={e => {
                            e.preventDefault()
                            const clean = bulkTagInput.trim()
                            if (clean) void handleBulkAction('tag', clean)
                          }}
                          className="inline-flex items-center gap-1 ml-auto"
                        >
                          <input
                            value={bulkTagInput}
                            onChange={e => setBulkTagInput(e.target.value)}
                            placeholder="New tag…"
                            aria-label="Bulk custom tag"
                            className="w-24 px-1.5 py-0.5 rounded border border-border bg-surface-0 text-[10px] text-primary placeholder-muted outline-none"
                          />
                          <button
                            type="submit"
                            disabled={bulkBusy || !bulkTagInput.trim()}
                            className="px-1.5 py-0.5 rounded bg-emerald-600 text-white text-[10px] font-medium disabled:opacity-40"
                          >
                            Apply
                          </button>
                        </form>
                      </div>
                    )}
                  </div>
                )}

                {view === 'inbox' && activeTab?.mailbox?.isPaused && !isSearching && (
                  <div className="px-3 py-1.5 border-b border-amber-500/20 bg-amber-500/10 flex items-center justify-between gap-2 shrink-0">
                    <span className="text-[11px] text-amber-400 flex items-center gap-1.5 truncate">
                      <PauseCircle className="size-3.5 shrink-0" />
                      Paused — incoming emails rejected
                    </span>
                    <button
                      type="button"
                      onClick={() => void handleTogglePause()}
                      className="text-[10px] font-semibold text-amber-300 hover:text-amber-200 underline shrink-0"
                    >
                      Resume
                    </button>
                  </div>
                )}

                {isSearching && (
                  <div className="px-3 py-1.5 border-b border-border-subtle flex items-center justify-between gap-2 shrink-0">
                    <p className="text-[10px] text-muted truncate">
                      {searchingServer ? 'Searching…' : `${filteredEmails.length} result${filteredEmails.length !== 1 ? 's' : ''} for "${trimmedQuery}"`}
                    </p>
                    {tabs.length > 1 && activeTab?.mailbox && (
                      <div className="flex items-center gap-0.5 shrink-0">
                        <button
                          type="button"
                          onClick={() => setSearchScope('everywhere')}
                          className={cn(
                            'px-1.5 py-0.5 rounded text-[9px] font-medium transition-colors',
                            searchScope === 'everywhere'
                              ? 'bg-emerald-500/15 text-emerald-400'
                              : 'text-muted hover:text-secondary',
                          )}
                        >
                          Everywhere
                        </button>
                        <button
                          type="button"
                          onClick={() => setSearchScope('current')}
                          className={cn(
                            'px-1.5 py-0.5 rounded text-[9px] font-medium transition-colors',
                            searchScope === 'current'
                              ? 'bg-emerald-500/15 text-emerald-400'
                              : 'text-muted hover:text-secondary',
                          )}
                        >
                          This alias
                        </button>
                      </div>
                    )}
                  </div>
                )}

                {view === 'drafts' && !isSearching ? (
                  <DraftList
                    drafts={drafts}
                    loading={loadingDrafts}
                    onSelectDraft={handleOpenDraft}
                    onDeleteDraft={id => void handleDiscardDraftItem(id)}
                  />
                ) : ((view !== 'inbox' || isSearching) ? (tabs.length === 0 || (loadingAll && unifiedEmails.length === 0)) : activeTab?.loading) ? (
                  <EmailListSkeleton />
                ) : (
                  <EmailList
                    emails={displayedEmails}
                    selectedId={selectedRowId}
                    onSelect={handleSelectEmail}
                    selectedIds={selectedIds}
                    onToggleSelect={handleToggleSelect}
                    onToggleStar={handleToggleStar}
                    onToggleArchive={view === 'trash' ? undefined : handleToggleArchive}
                    showMailboxBadge={isSearching ? searchScope === 'everywhere' : (view === 'all' || view === 'sent' || view === 'starred' || view === 'archive' || view === 'attachments' || view === 'trash' || Boolean(selectedTag))}
                    mailboxLabels={mailboxLabels}
                    threadCounts={threadedMode ? threadMeta.counts : undefined}
                    threadUnreadCounts={threadedMode ? threadMeta.unread : undefined}
                    threadTags={threadedMode ? threadMeta.tags : undefined}
                    threadParticipants={threadedMode ? threadMeta.participants : undefined}
                    emptyTitle={
                      isSearching ? 'No matching emails'
                        : selectedTag ? `No "${selectedTag}" emails`
                        : view === 'sent' ? 'No sent emails yet'
                        : view === 'trash' ? 'Trash is empty'
                        : view === 'archive' ? 'Archive is empty'
                        : view === 'starred' ? 'No starred emails'
                        : 'Inbox is empty'
                    }
                    emptyDescription={
                      isSearching ? 'Try a different keyword or search scope.'
                        : selectedTag ? 'Apply tags from any email detail view or add an Auto-Tag rule in Settings.'
                        : view === 'sent' ? 'Messages and replies you send from any alias appear here automatically.'
                        : view === 'trash' ? 'Deleted messages stay in Trash for 30 days before permanent removal.'
                        : view === 'archive' ? 'Archived messages stay safely stored here out of your main inbox.'
                        : view === 'starred' ? 'Star important messages to sync them across all your devices.'
                        : 'Emails sent to your address appear here instantly, no refresh needed.'
                    }
                  />
                )}
              </div>

              <div className={cn(
                'flex-1 flex flex-col overflow-hidden bg-surface-0',
                mobilePane === 'list' ? 'hidden md:flex' : 'flex',
              )}>
                <EmailDetail
                  email={selectedEmail}
                  mailboxAddress={resolveEmailMailboxAddress(selectedEmail, tabs, activeTab?.mailbox?.address ?? '')}
                  canManagePrivacy={isSignedInAccount}
                  onDelete={handleDeleteEmail}
                  onRestore={handleRestoreEmail}
                  onClose={handleEmailClose}
                  onCopyAddress={handleCopyAddress}
                  onQuickAlias={() => {
                    setQuickSite('')
                    setQuickAliasOpen(true)
                  }}
                  onCompose={Boolean(auth?.authenticated) ? () => openFreshCompose('compose', null) : undefined}
                  onReply={Boolean(auth?.authenticated) ? email => openFreshCompose('reply', email) : undefined}
                  onForward={Boolean(auth?.authenticated) ? email => openFreshCompose('forward', email) : undefined}
                  onToggleStar={handleToggleStar}
                  onToggleArchive={handleToggleArchive}
                  onToggleRead={handleToggleRead}
                  onAddTag={handleAddTag}
                  onRemoveTag={handleRemoveTag}
                  threadEmails={selectedThread?.messages}
                  onSelectThreadMessage={handleSelectEmail}
                  blockRemoteImages={settings.blockRemoteImages}
                />
              </div>
            </motion.div>
          )}
        </AnimatePresence>
      </main>

      {/* Mobile quick-action thumb bar */}
      {view !== 'settings' && (!selectedEmail || mobilePane === 'list') && (
        <div className="md:hidden shrink-0 border-t border-border bg-surface-1/95 backdrop-blur-md px-3 py-2 pb-safe flex items-center gap-2 z-20">
          {activeTab?.mailbox && (
            <button
              type="button"
              onClick={handleCopyAddress}
              className="flex-1 flex items-center justify-center gap-1.5 h-9 rounded-xl border border-border bg-surface-0 text-xs font-medium text-secondary hover:text-primary active:scale-95 transition-all"
            >
              {toolbarCopied ? <Check className="size-3.5 text-emerald-400" /> : <Copy className="size-3.5" />}
              <span>{toolbarCopied ? 'Copied' : 'Copy Alias'}</span>
            </button>
          )}
          <button
            type="button"
            onClick={() => {
              setQuickSite('')
              setQuickAliasOpen(true)
            }}
            className="flex-1 flex items-center justify-center gap-1.5 h-9 rounded-xl border border-border bg-surface-0 text-xs font-medium text-secondary hover:text-primary active:scale-95 transition-all"
          >
            <Sparkles className="size-3.5 text-emerald-400" />
            <span>Quick Alias</span>
          </button>
          {auth?.authenticated ? (
            <button
              type="button"
              onClick={() => openFreshCompose('compose', null)}
              className="flex-1 flex items-center justify-center gap-1.5 h-9 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold shadow-sm active:scale-95 transition-all"
            >
              <PenSquare className="size-3.5" />
              <span>Compose</span>
            </button>
          ) : (
            <button
              type="button"
              onClick={() => void handleRefresh()}
              className="h-9 px-3 flex items-center justify-center rounded-xl border border-border bg-surface-0 text-secondary hover:text-primary active:scale-95 transition-all"
              aria-label="Refresh inbox"
            >
              <RotateCcw className="size-3.5" />
            </button>
          )}
        </div>
      )}

      <FooterBar />

      {showQR && activeTab?.mailbox && (
        <Suspense fallback={null}>
          <QRModal address={activeTab.mailbox.address} onClose={() => setShowQR(false)} />
        </Suspense>
      )}

      <ConfirmDialog
        open={confirmBulkDelete}
        title={`Permanently delete ${selectedIds.size} item${selectedIds.size !== 1 ? 's' : ''}?`}
        description="Selected emails and their attachments will be permanently deleted from the server."
        confirmLabel="Delete forever"
        cancelLabel="Cancel"
        danger
        loading={bulkBusy}
        onCancel={() => setConfirmBulkDelete(false)}
        onConfirm={() => void handleBulkAction('delete')}
      />

      <ConfirmDialog
        open={confirmEmptyTrash}
        title="Empty Trash permanently?"
        description="All trashed messages and their attachments will be permanently deleted and cannot be recovered."
        confirmLabel="Empty Trash"
        cancelLabel="Cancel"
        danger
        loading={emptyTrashBusy}
        onCancel={() => setConfirmEmptyTrash(false)}
        onConfirm={() => void handleEmptyTrash()}
      />

      <ComposeDialog
        open={composeOpen}
        mode={composeMode}
        tabs={tabs}
        defaultFromAddress={activeTab?.mailbox?.address ?? ''}
        referenceEmail={composeRefEmail}
        initialDraft={composeDraft}
        outboundEnabled={Boolean(config?.outboundEnabled)}
        isSignedInAccount={isSignedInAccount}
        localContacts={localContacts}
        maxAttachmentSizeMB={config?.maxAttachmentSizeMB}
        maxTotalAttachmentMB={config?.maxTotalAttachmentMB}
        onOpenSettings={() => setView('settings')}
        onClose={() => {
          setComposeOpen(false)
          setComposeDraft(null)
        }}
        onSent={handleSentEmail}
        onDraftSaved={saved => {
          setDrafts(prev => [saved, ...prev.filter(d => d.id !== saved.id)])
        }}
        onDraftDeleted={deletedId => {
          setDrafts(prev => prev.filter(d => d.id !== deletedId))
        }}
      />

      <CommandPalette
        open={paletteOpen}
        onClose={() => setPaletteOpen(false)}
        activeMailbox={activeTab?.mailbox ?? null}
        onNewMailbox={() => void handleAddTab(undefined, settings.defaultTTLHours)}
        onQuickAlias={() => {
          setQuickSite('')
          setQuickAliasOpen(true)
        }}
        onCompose={Boolean(auth?.authenticated) ? () => openFreshCompose('compose', null) : undefined}
        onCopyAddress={handleCopyAddress}
        onRefresh={handleRefresh}
        onDeleteMailbox={handleDeleteMailbox}
        onExportJSON={handleExportJSON}
        onExportZIP={handleExportZIP}
        onViewChange={v => { setSelectedTag(null); setView(v as NavView) }}
      />

      <QuickAliasDialog
        open={quickAliasOpen}
        initialSite={quickSite}
        defaultTTLHours={settings.defaultTTLHours}
        onCreateAlias={opts =>
          handleAddTab(opts.localPart, opts.ttlHours, opts.domain, opts.permanent, opts.label)
        }
        onClose={handleCloseQuickAlias}
      />
    </div>
  )
}

function EmailListSkeleton() {
  return (
    <div className="flex-1 overflow-hidden">
      {[...Array(6)].map((_, i) => (
        <div
          key={i}
          className="flex gap-2.5 px-3 py-2.5 border-b border-border animate-pulse"
          style={{ animationDelay: `${i * 80}ms` }}
        >
          <div className="size-8 rounded-full bg-surface-3 shrink-0" />
          <div className="flex-1 py-px space-y-1.5">
            <div className="flex justify-between gap-4">
              <div className="h-2.5 bg-surface-3 rounded-full w-24" />
              <div className="h-2 bg-surface-2 rounded-full w-10" />
            </div>
            <div className="h-2 bg-surface-2 rounded-full w-3/4" />
          </div>
        </div>
      ))}
    </div>
  )
}
