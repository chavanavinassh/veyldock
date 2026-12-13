import { useState, useEffect, useCallback, useRef } from 'react'
import * as api from '@/api/client'
import { applyFlagsPatch } from '@/lib/inbox'
import type { Email, EmailFlagsPatch, Mailbox } from '@/types'

// ─── Types ───────────────────────────────────────────────────────────────────

export interface MailboxTab {
  id: string
  mailbox: Mailbox | null
  emails: Email[]
  loading: boolean
  wsConnected: boolean
}

export interface UseMailboxTabsOptions {
  authenticated?: boolean
  userId?: string
  onAuthError?: (err: unknown) => void
}

export interface UseMailboxTabsReturn {
  tabs: MailboxTab[]
  activeTabId: string
  activeTab: MailboxTab | null
  unreadCount: number
  addTab: (
    localPart?: string,
    ttlHours?: number,
    domain?: string,
    permanent?: boolean,
    label?: string,
    notes?: string,
  ) => Promise<Mailbox>
  closeTab: (id: string) => void
  setActiveTab: (id: string) => void
  replaceTabMailbox: (
    tabId: string,
    localPart?: string,
    ttlHours?: number,
    domain?: string,
    permanent?: boolean,
    label?: string,
    notes?: string,
  ) => Promise<void>
  extendTabMailbox: (tabId: string, ttlHours: number, permanent?: boolean) => Promise<void>
  updateTabMailbox: (tabId: string, patch: { label?: string; notes?: string; signature?: string; isPaused?: boolean }) => Promise<void>
  deleteTabMailbox: (tabId: string) => Promise<void>
  refreshTab: (tabId: string) => Promise<void>
  refreshAllTabs: () => Promise<void>
  addEmailToTab: (tabId: string, email: Email) => void
  removeEmailFromTab: (tabId: string, emailId: string) => void
  removeEmailsFromTabs: (emailIds: string[]) => void
  markEmailReadInTab: (tabId: string, emailId: string) => void
  updateEmailsFlagsInTabs: (emailIds: string[], patch: EmailFlagsPatch) => void
  setTabWsConnected: (tabId: string, v: boolean) => void
}

// ─── Storage ─────────────────────────────────────────────────────────────────

const STORAGE_KEY = 'veyldock_tabs_v2'
const MAX_TABS = 5
const MAX_AUTH_TABS = 50

interface SavedTab { id: string; address: string }
interface PersistedState { tabs: SavedTab[]; activeTabId: string }

function loadPersisted(): PersistedState | null {
  try {
    const raw = localStorage.getItem(STORAGE_KEY)
    if (!raw) return null
    return JSON.parse(raw) as PersistedState
  } catch {
    return null
  }
}

function savePersisted(tabs: MailboxTab[], activeTabId: string) {
  try {
    const saved: PersistedState = {
      tabs: tabs
        .filter(t => t.mailbox !== null)
        .map(t => ({ id: t.id, address: t.mailbox!.address })),
      activeTabId,
    }
    localStorage.setItem(STORAGE_KEY, JSON.stringify(saved))
  } catch { /* ignore */ }
}

// ─── Hook ────────────────────────────────────────────────────────────────────

export function useMailboxTabs(options: UseMailboxTabsOptions = {}): UseMailboxTabsReturn {
  const { authenticated = false, userId = '', onAuthError } = options
  const maxTabs = authenticated ? MAX_AUTH_TABS : MAX_TABS

  const [tabs, setTabs] = useState<MailboxTab[]>([])
  const [activeTabId, setActiveTabIdState] = useState('')
  const didInitKey = useRef<string | null>(null)
  const onAuthErrorRef = useRef(onAuthError)
  onAuthErrorRef.current = onAuthError

  const tabsRef = useRef<MailboxTab[]>([])
  tabsRef.current = tabs
  const activeTabIdRef = useRef(activeTabId)
  activeTabIdRef.current = activeTabId

  useEffect(() => {
    if (didInitKey.current !== null && tabs.length > 0) {
      savePersisted(tabs, activeTabId)
    }
  }, [tabs, activeTabId])

  useEffect(() => {
    const sessionKey = `${authenticated ? 'auth' : 'anon'}:${userId}`
    if (didInitKey.current === sessionKey) return
    didInitKey.current = sessionKey

    let cancelled = false

    async function createFreshTab(localPart?: string, ttlHours?: number, domain?: string, permanent?: boolean): Promise<MailboxTab> {
      const id = crypto.randomUUID()
      const mb = await api.createMailbox({ localPart, ttlHours, domain, permanent })
      return { id, mailbox: mb, emails: [], loading: false, wsConnected: false }
    }

    async function init() {
      // When authenticated as a DB user, load their server-persisted owned mailboxes first.
      if (authenticated && userId && userId !== '__env_admin__' && typeof api.listMyMailboxes === 'function') {
        try {
          const { mailboxes } = await api.listMyMailboxes()
          if (cancelled) return
          if (mailboxes && mailboxes.length > 0) {
            const loaded = await Promise.all(
              mailboxes.slice(0, MAX_AUTH_TABS).map(async (mb): Promise<MailboxTab> => {
                try {
                  const { emails } = await api.listEmails(mb.address)
                  return { id: mb.id, mailbox: mb, emails: emails ?? [], loading: false, wsConnected: false }
                } catch {
                  return { id: mb.id, mailbox: mb, emails: [], loading: false, wsConnected: false }
                }
              }),
            )
            if (cancelled) return
            const saved = loadPersisted()
            const matchedActive = saved?.tabs.find(st => loaded.some(l => l.mailbox?.address === st.address))
            const activeTab = matchedActive
              ? loaded.find(l => l.mailbox?.address === matchedActive.address) ?? loaded[0]
              : loaded[0]
            setTabs(loaded)
            setActiveTabIdState(activeTab.id)
            return
          }
        } catch (err) {
          onAuthErrorRef.current?.(err)
        }
      }

      const saved = loadPersisted()
      if (saved && saved.tabs.length > 0) {
        const placeholders: MailboxTab[] = saved.tabs.map(s => ({
          id: s.id,
          mailbox: null,
          emails: [],
          loading: true,
          wsConnected: false,
        }))
        setTabs(placeholders)

        const validActiveId = saved.tabs.find(t => t.id === saved.activeTabId)
          ? saved.activeTabId
          : saved.tabs[0].id
        setActiveTabIdState(validActiveId)

        const restored = await Promise.all(
          saved.tabs.map(async (s): Promise<MailboxTab> => {
            try {
              const { mailbox } = await api.getMailbox(s.address)
              const { emails } = await api.listEmails(s.address)
              return { id: s.id, mailbox, emails: emails ?? [], loading: false, wsConnected: false }
            } catch {
              try {
                const mb = await api.createMailbox()
                return { id: s.id, mailbox: mb, emails: [], loading: false, wsConnected: false }
              } catch (err) {
                onAuthErrorRef.current?.(err)
                return { id: s.id, mailbox: null, emails: [], loading: false, wsConnected: false }
              }
            }
          }),
        )
        if (cancelled) return

        const live = restored.filter(t => t.mailbox !== null)
        if (live.length === 0) {
          try {
            const fresh = await createFreshTab()
            if (!cancelled) {
              setTabs([fresh])
              setActiveTabIdState(fresh.id)
            }
          } catch (err) {
            onAuthErrorRef.current?.(err)
            if (!cancelled) setTabs([])
          }
        } else {
          setTabs(live)
          if (!live.find(t => t.id === validActiveId)) {
            setActiveTabIdState(live[0].id)
          }
        }
      } else {
        try {
          const fresh = await createFreshTab()
          if (!cancelled) {
            setTabs([fresh])
            setActiveTabIdState(fresh.id)
          }
        } catch (err) {
          onAuthErrorRef.current?.(err)
          if (!cancelled) setTabs([])
        }
      }
    }

    void init()
    return () => { cancelled = true }
  }, [authenticated, userId])

  const mutateTab = useCallback((tabId: string, updater: (t: MailboxTab) => MailboxTab) => {
    setTabs(prev => prev.map(t => (t.id === tabId ? updater(t) : t)))
  }, [])

  const addTab = useCallback(async (
    localPart?: string,
    ttlHours?: number,
    domain?: string,
    permanent?: boolean,
    label?: string,
    notes?: string,
  ): Promise<Mailbox> => {
    if (tabsRef.current.length >= maxTabs) {
      throw new Error(`Maximum ${maxTabs} open tabs reached — close a tab first`)
    }
    const id = crypto.randomUUID()
    const placeholder: MailboxTab = { id, mailbox: null, emails: [], loading: true, wsConnected: false }
    setTabs(prev => [...prev, placeholder])
    setActiveTabIdState(id)
    try {
      const hasOpts = Boolean(domain || permanent || label || notes)
      const mb = await api.createMailbox(
        hasOpts ? { localPart, ttlHours, domain, permanent, label, notes } : localPart,
        hasOpts ? undefined : ttlHours,
      )
      setTabs(prev => prev.map(t => t.id === id ? { ...t, mailbox: mb, loading: false } : t))
      return mb
    } catch (err) {
      setTabs(prev => prev.filter(t => t.id !== id))
      if (tabsRef.current.length > 0) setActiveTabIdState(tabsRef.current[0].id)
      throw err
    }
  }, [maxTabs])

  const closeTab = useCallback((id: string) => {
    setTabs(prev => {
      const next = prev.filter(t => t.id !== id)
      if (next.length === 0) return prev
      return next
    })
    setActiveTabIdState(prev => {
      if (prev !== id) return prev
      const remaining = tabsRef.current.filter(t => t.id !== id)
      return remaining.length > 0 ? remaining[0].id : prev
    })
  }, [])

  const setActiveTab = useCallback((id: string) => {
    setActiveTabIdState(id)
  }, [])

  const replaceTabMailbox = useCallback(async (
    tabId: string,
    localPart?: string,
    ttlHours?: number,
    domain?: string,
    permanent?: boolean,
    label?: string,
    notes?: string,
  ) => {
    mutateTab(tabId, t => ({ ...t, loading: true, emails: [] }))
    try {
      const hasOpts = Boolean(domain || permanent || label || notes)
      const mb = await api.createMailbox(
        hasOpts ? { localPart, ttlHours, domain, permanent, label, notes } : localPart,
        hasOpts ? undefined : ttlHours,
      )
      mutateTab(tabId, t => ({ ...t, mailbox: mb, loading: false }))
    } catch (err) {
      mutateTab(tabId, t => ({ ...t, loading: false }))
      throw err
    }
  }, [mutateTab])

  const extendTabMailbox = useCallback(async (tabId: string, ttlHours: number, permanent = false) => {
    const tab = tabsRef.current.find(t => t.id === tabId)
    if (!tab?.mailbox) return
    const updated = await api.extendMailbox(tab.mailbox.address, ttlHours, permanent)
    mutateTab(tabId, t => ({ ...t, mailbox: updated }))
  }, [mutateTab])

  const updateTabMailbox = useCallback(async (
    tabId: string,
    patch: { label?: string; notes?: string; signature?: string; isPaused?: boolean },
  ) => {
    const tab = tabsRef.current.find(t => t.id === tabId)
    if (!tab?.mailbox) return
    const updated = await api.updateMailbox(tab.mailbox.address, patch)
    mutateTab(tabId, t => ({
      ...t,
      mailbox: updated,
      emails: t.emails.map(e => ({ ...e, mailboxLabel: updated.label || undefined })),
    }))
  }, [mutateTab])

  const deleteTabMailbox = useCallback(async (tabId: string) => {
    const tab = tabsRef.current.find(t => t.id === tabId)
    if (!tab?.mailbox) return
    try {
      await api.deleteMailbox(tab.mailbox.address)
    } catch { /* ignore */ }
    await replaceTabMailbox(tabId)
  }, [replaceTabMailbox])

  const refreshTab = useCallback(async (tabId: string) => {
    const tab = tabsRef.current.find(t => t.id === tabId)
    if (!tab?.mailbox) return
    try {
      const { emails } = await api.listEmails(tab.mailbox.address)
      mutateTab(tabId, t => ({ ...t, emails: emails ?? [] }))
    } catch { /* ignore */ }
  }, [mutateTab])

  const refreshAllTabs = useCallback(async () => {
    await Promise.all(tabsRef.current.map(t => refreshTab(t.id)))
  }, [refreshTab])

  const addEmailToTab = useCallback((tabId: string, email: Email) => {
    setTabs(prev => prev.map(t => {
      if (t.id !== tabId) return t
      if (t.emails.some(e => e.id === email.id)) return t
      return { ...t, emails: [email, ...t.emails] }
    }))
  }, [])

  const removeEmailFromTab = useCallback((tabId: string, emailId: string) => {
    setTabs(prev => prev.map(t =>
      t.id !== tabId ? t : { ...t, emails: t.emails.filter(e => e.id !== emailId) }
    ))
  }, [])

  const removeEmailsFromTabs = useCallback((emailIds: string[]) => {
    const idSet = new Set(emailIds)
    if (idSet.size === 0) return
    setTabs(prev => prev.map(t => ({
      ...t,
      emails: t.emails.filter(e => !idSet.has(e.id)),
    })))
  }, [])

  const markEmailReadInTab = useCallback((tabId: string, emailId: string) => {
    setTabs(prev => prev.map(t =>
      t.id !== tabId ? t : {
        ...t,
        emails: t.emails.map(e => e.id === emailId ? { ...e, isRead: true } : e),
      }
    ))
  }, [])

  const updateEmailsFlagsInTabs = useCallback((emailIds: string[], patch: EmailFlagsPatch) => {
    const idSet = new Set(emailIds)
    if (idSet.size === 0) return
    setTabs(prev => prev.map(t => ({
      ...t,
      emails: applyFlagsPatch(t.emails, idSet, patch),
    })))
  }, [])

  const setTabWsConnected = useCallback((tabId: string, v: boolean) => {
    mutateTab(tabId, t => ({ ...t, wsConnected: v }))
  }, [mutateTab])

  const activeTab = tabs.find(t => t.id === activeTabId) ?? null
  const unreadCount = tabs.reduce(
    (sum, t) => sum + t.emails.filter(e => !e.isRead && !e.isArchived && !e.isTrashed).length,
    0,
  )

  return {
    tabs,
    activeTabId,
    activeTab,
    unreadCount,
    addTab,
    closeTab,
    setActiveTab,
    replaceTabMailbox,
    extendTabMailbox,
    updateTabMailbox,
    deleteTabMailbox,
    refreshTab,
    refreshAllTabs,
    addEmailToTab,
    removeEmailFromTab,
    removeEmailsFromTabs,
    markEmailReadInTab,
    updateEmailsFlagsInTabs,
    setTabWsConnected,
  }
}
