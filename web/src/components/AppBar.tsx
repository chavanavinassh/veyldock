import { useState } from 'react'
import {
  Copy, Check, QrCode, RotateCcw, Trash2,
  Search, X as XIcon, Sun, Moon, Monitor,
  LogIn, LogOut, Shield, Layers, PauseCircle,
  Menu, PenSquare, Sparkles,
} from 'lucide-react'
import { cn } from '@/lib/utils'
import { useTheme, type Theme } from '@/contexts/ThemeContext'
import { useAuth } from '@/contexts/AuthContext'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import type { NavView } from '@/components/NavSidebar'
import type { Mailbox } from '@/types'

interface Props {
  activeMailbox: Mailbox | null
  wsConnected: boolean
  toolbarCopied: boolean
  onCopyAddress: () => void
  onQROpen: () => void
  onRefresh: () => void
  onDeleteMailbox: () => void
  searchQuery: string
  onSearchChange: (q: string) => void
  searchRef: React.RefObject<HTMLInputElement>
  view?: NavView
  totalAliases?: number
  onTogglePause?: () => void
  onMenuToggle?: () => void
  menuOpen?: boolean
  navDrawerId?: string
  onCompose?: () => void
  onQuickAlias?: () => void
}

const THEME_CYCLE: Record<Theme, Theme> = { dark: 'light', light: 'system', system: 'dark' }

const THEME_ICON: Record<Theme, React.ReactNode> = {
  dark:   <Moon className="size-3.5" />,
  light:  <Sun className="size-3.5" />,
  system: <Monitor className="size-3.5" />,
}

export function AppBar({
  activeMailbox,
  wsConnected,
  toolbarCopied,
  onCopyAddress,
  onQROpen,
  onRefresh,
  onDeleteMailbox,
  searchQuery,
  onSearchChange,
  searchRef,
  view,
  totalAliases = 1,
  onTogglePause,
  onMenuToggle,
  menuOpen = false,
  navDrawerId = 'veyldock-nav-drawer',
  onCompose,
  onQuickAlias,
}: Props) {
  const { theme, setTheme } = useTheme()
  const { auth, logout } = useAuth()
  const [confirmDeleteOpen, setConfirmDeleteOpen] = useState(false)

  const user = auth?.user

  return (
    <>
      <header className="h-12 shrink-0 flex items-center gap-2 px-3 sm:px-4 border-b border-border bg-surface-1/85 backdrop-blur-md z-20">
        {onMenuToggle && (
          <button
            type="button"
            onClick={onMenuToggle}
            aria-expanded={menuOpen}
            aria-controls={navDrawerId}
            aria-label={menuOpen ? 'Close navigation menu' : 'Open navigation menu'}
            className="lg:hidden icon-btn size-8 shrink-0 text-secondary hover:text-primary -ml-1"
          >
            {menuOpen ? <XIcon className="size-4" /> : <Menu className="size-4" />}
          </button>
        )}

        {/* ── Address chip + actions ────────────────── */}
        {activeMailbox ? (
          <div className="flex items-center gap-1.5 min-w-0">
            {view === 'all' && (
              <span className="hidden xl:inline-flex items-center gap-1 text-[10px] font-semibold px-2 py-1 rounded-lg bg-emerald-500/15 text-emerald-600 dark:text-emerald-400 border border-emerald-500/25 shrink-0">
                <Layers className="size-3" />
                All ({totalAliases})
              </span>
            )}
            {activeMailbox.label && (
              <span className="hidden xl:inline-block text-[11px] font-medium px-2 py-1 rounded-lg bg-surface-2 text-primary border border-border truncate max-w-[120px] shrink-0">
                {activeMailbox.label}
              </span>
            )}
            <div className="flex items-center gap-1 min-w-0 bg-surface-0/90 border border-border rounded-xl pl-2.5 pr-1 py-0.5 shadow-sm">
              <span className="font-mono text-[12px] text-secondary truncate max-w-[140px] sm:max-w-[190px] md:max-w-[220px] lg:max-w-[280px] select-all">
                {activeMailbox.address}
              </span>
              <button
                type="button"
                onClick={onCopyAddress}
                title="Copy address"
                aria-label="Copy address"
                className={cn('icon-btn size-7 shrink-0', toolbarCopied && 'text-emerald-400')}
              >
                {toolbarCopied
                  ? <Check className="size-3.5 text-emerald-400" />
                  : <Copy className="size-3.5" />}
              </button>
            </div>

            {activeMailbox.isPaused && (
              <button
                type="button"
                onClick={onTogglePause}
                disabled={!onTogglePause}
                title="Receiving paused — click to resume"
                className="inline-flex items-center gap-1 text-[10px] font-semibold px-2 py-1 rounded-lg bg-amber-500/15 text-amber-500 dark:text-amber-400 border border-amber-500/30 hover:bg-amber-500/25 shrink-0 transition-colors"
              >
                <PauseCircle className="size-3" />
                <span className="hidden sm:inline">Paused</span>
              </button>
            )}

            <div className="flex items-center gap-0.5 shrink-0">
              <button
                type="button"
                onClick={onQROpen}
                title="QR code"
                aria-label="QR code"
                className="hidden lg:inline-flex icon-btn size-8"
              >
                <QrCode className="size-3.5" />
              </button>

              <button
                type="button"
                onClick={onRefresh}
                title="Refresh inbox"
                aria-label="Refresh inbox"
                className="icon-btn size-8"
              >
                <RotateCcw className="size-3.5" />
              </button>

              <button
                type="button"
                onClick={() => setConfirmDeleteOpen(true)}
                title="Delete mailbox"
                aria-label="Delete mailbox"
                className="hidden lg:inline-flex icon-btn size-8 hover:text-red-400 hover:bg-red-950/30"
              >
                <Trash2 className="size-3.5" />
              </button>
            </div>
          </div>
        ) : (
          <span className="text-xs text-muted italic">No mailbox</span>
        )}

        {/* ── Spacer ───────────────────────────────── */}
        <div className="flex-1" />

        {/* ── Quick actions (desktop / tablet) ─────── */}
        {onQuickAlias && (
          <button
            type="button"
            onClick={onQuickAlias}
            title="Quick alias generator"
            aria-label="Quick alias generator"
            className="hidden xl:inline-flex items-center gap-1.5 px-2.5 h-8 rounded-xl border border-border bg-surface-0/70 text-xs font-medium text-secondary hover:text-primary hover:border-emerald-500/35 transition-colors shrink-0"
          >
            <Sparkles className="size-3.5 text-emerald-400" />
            Quick Alias
          </button>
        )}

        {onCompose && user && (
          <button
            type="button"
            onClick={onCompose}
            title="Compose new email"
            aria-label="Compose new email"
            className="hidden md:inline-flex items-center gap-1.5 px-3 h-8 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold shadow-sm transition-colors shrink-0"
          >
            <PenSquare className="size-3.5" />
            Compose
          </button>
        )}

        {/* ── Search ───────────────────────────────── */}
        <div className="hidden sm:flex items-center gap-1.5 bg-surface-0/90 border border-border rounded-xl px-2.5 h-8 w-[170px] lg:w-[220px] xl:w-[250px] focus-within:border-emerald-500/50 focus-within:ring-2 focus-within:ring-emerald-500/15 transition-all shrink-0">
          <Search className="size-3 text-muted shrink-0" />
          <input
            ref={searchRef}
            value={searchQuery}
            onChange={e => onSearchChange(e.target.value)}
            placeholder="Global search…  ⌘K"
            aria-label="Global search emails"
            className="flex-1 min-w-0 bg-transparent text-xs text-primary placeholder-muted outline-none"
          />
          {searchQuery && (
            <button
              onClick={() => onSearchChange('')}
              aria-label="Clear search"
              className="text-muted hover:text-secondary transition-colors"
            >
              <XIcon className="size-3" />
            </button>
          )}
        </div>

        {/* ── Theme cycle ──────────────────────────── */}
        <button
          onClick={() => setTheme(THEME_CYCLE[theme])}
          title={`Theme: ${theme} (click to cycle)`}
          aria-label={`Switch theme (current: ${theme})`}
          className="icon-btn size-7"
        >
          {THEME_ICON[theme]}
        </button>

        {/* ── WS status dot ────────────────────────── */}
        <span
          title={wsConnected ? 'WebSocket connected' : 'WebSocket connecting…'}
          className={cn(
            'size-1.5 rounded-full shrink-0 transition-colors',
            wsConnected
              ? 'bg-emerald-400 shadow-[0_0_4px_rgba(52,211,153,0.7)]'
              : 'bg-border-muted',
          )}
        />

        {/* ── Auth / User actions ──────────────────── */}
        {user ? (
          <div className="flex items-center gap-1">
            {user.role === 'admin' && (
              <a
                href="/admin/dashboard"
                title="Open Admin Dashboard"
                className="icon-btn size-7 text-emerald-400 hover:bg-emerald-500/10"
              >
                <Shield className="size-3.5" />
              </a>
            )}
            <div
              title={`${user.displayName || user.username} (@${user.username} · ${user.role})`}
              className="hidden sm:flex h-7 px-2.5 rounded-full bg-emerald-600/90 items-center justify-center text-[11px] font-semibold text-white shrink-0 select-none"
            >
              {user.username.slice(0, 2).toUpperCase()}
            </div>
            <button
              type="button"
              onClick={() => void logout()}
              title="Sign out"
              aria-label="Sign out"
              className="icon-btn size-8 hover:text-red-400"
            >
              <LogOut className="size-3.5" />
            </button>
          </div>
        ) : (
          <div className="flex items-center gap-1.5 shrink-0">
            {auth?.setupRequired ? (
              <a
                href="/admin/setup"
                title="First-run Admin Setup"
                className="flex items-center gap-1.5 px-2.5 h-8 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold shadow-sm transition-colors shrink-0"
              >
                <Shield className="size-3.5" />
                <span className="hidden sm:inline">Admin Setup</span>
              </a>
            ) : (
              <a
                href="/admin/login"
                title="Admin Login"
                aria-label="Admin Login"
                className="icon-btn size-8 text-muted hover:text-emerald-400"
              >
                <Shield className="size-3.5" />
              </a>
            )}
            <a
              href="/login"
              title="Sign in"
              className="flex items-center gap-1.5 px-2.5 h-8 rounded-xl border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 transition-colors shrink-0"
            >
              <LogIn className="size-3.5" />
              <span className="hidden md:inline">Sign in</span>
            </a>
          </div>
        )}
      </header>

      <ConfirmDialog
        open={confirmDeleteOpen}
        title="Delete this mailbox?"
        description={`All emails in ${activeMailbox?.address ?? 'this mailbox'} will be permanently deleted and a new address will be created.`}
        confirmLabel="Delete mailbox"
        cancelLabel="Cancel"
        danger
        onCancel={() => setConfirmDeleteOpen(false)}
        onConfirm={() => {
          setConfirmDeleteOpen(false)
          onDeleteMailbox()
        }}
      />
    </>
  )
}
