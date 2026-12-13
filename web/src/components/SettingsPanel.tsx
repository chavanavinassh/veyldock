import { useState, useEffect, useId } from 'react'
import { motion } from 'framer-motion'
import {
  Moon, Sun, Monitor, Download, FileJson, Archive,
  Info, Loader2, Bell, ShieldOff, ShieldCheck, User, KeyRound, Eye, EyeOff, Globe, Send, Zap, Laptop,
} from 'lucide-react'
import { toast } from 'sonner'
import { cn } from '@/lib/utils'
import { useTheme, type Theme } from '@/contexts/ThemeContext'
import { useAuth } from '@/contexts/AuthContext'
import { TTL_OPTIONS, type TTLHours } from '@/hooks/useSettings'
import { changeOwnPassword, exportEmailsJSON, exportEmailsZIP, health, updateProfile } from '@/api/client'
import { NotificationsSettings } from '@/components/settings/NotificationsSettings'
import { OutboundSmtpSection } from '@/components/settings/OutboundSmtpSection'
import { PrivacyRulesSection } from '@/components/settings/PrivacyRulesSection'
import { QuickAliasSection } from '@/components/settings/QuickAliasSection'
import { MailClientsSection } from '@/components/settings/MailClientsSection'
import { Security2FASection } from '@/components/settings/Security2FASection'
import type { MailboxTab } from '@/hooks/useMailboxTabs'
import type { Email, Mailbox } from '@/types'

interface Props {
  defaultTTLHours: TTLHours
  onDefaultTTLChange: (h: TTLHours) => void
  tabs?: MailboxTab[]
  activeMailbox: Mailbox | null
  activeEmails: Email[]
  soundEnabled: boolean
  onSoundToggle: () => void
  desktopNotifications: boolean
  onDesktopNotificationsToggle: (enabled: boolean) => void
  onTestDesktopNotification: () => void
  blockRemoteImages: boolean
  onBlockRemoteImagesToggle: () => void
  onOutboundChanged?: () => void
  onOpenQuickAlias?: (site?: string) => void
}

function Section({
  title,
  icon,
  children,
}: {
  title: string
  icon: React.ReactNode
  children: React.ReactNode
}) {
  return (
    <section className="rounded-2xl border border-border bg-surface-1/95 overflow-hidden shadow-sm">
      <div className="flex items-center gap-2.5 px-4 sm:px-5 py-3.5 border-b border-border bg-surface-2/40">
        <span className="text-emerald-500 dark:text-emerald-400 shrink-0">{icon}</span>
        <h2 className="text-sm font-semibold text-primary">{title}</h2>
      </div>
      <div className="px-4 sm:px-5 py-4 sm:py-5">{children}</div>
    </section>
  )
}

const THEME_OPTIONS: { value: Theme; label: string; icon: React.ReactNode; desc: string }[] = [
  { value: 'dark',   label: 'Dark',   icon: <Moon className="size-4" />,    desc: 'Dark surface, emerald accent' },
  { value: 'light',  label: 'Light',  icon: <Sun className="size-4" />,     desc: 'Light surface, minimal' },
  { value: 'system', label: 'System', icon: <Monitor className="size-4" />, desc: 'Follow OS preference' },
]

function ThemePicker() {
  const { theme, resolved, setTheme } = useTheme()

  return (
    <div className="grid grid-cols-3 gap-2">
      {THEME_OPTIONS.map(opt => (
        <button
          key={opt.value}
          onClick={() => setTheme(opt.value)}
          className={cn(
            'flex flex-col items-center gap-1.5 p-3 rounded-lg border transition-all text-center',
            theme === opt.value
              ? 'border-accent/50 bg-accent/8 text-accent'
              : 'border-border text-secondary hover:border-border-muted hover:text-primary hover:bg-surface-2',
          )}
        >
          <span>{opt.icon}</span>
          <span className="text-xs font-semibold">{opt.label}</span>
          <span className="text-[10px] opacity-70 leading-tight">{opt.desc}</span>
          {opt.value === 'system' && (
            <span className="text-[9px] opacity-50">({resolved})</span>
          )}
        </button>
      ))}
    </div>
  )
}

function TTLPicker({
  value,
  onChange,
  isAuthenticated,
}: {
  value: TTLHours
  onChange: (h: TTLHours) => void
  isAuthenticated: boolean
}) {
  const opts = TTL_OPTIONS.filter(o => !o.authOnly || isAuthenticated)
  return (
    <div>
      <p className="text-xs text-secondary mb-2">
        Default expiry for new mailboxes. You can override this per-mailbox at creation time.
      </p>
      <div className={cn('grid gap-2', opts.length > 4 ? 'grid-cols-5' : 'grid-cols-4')}>
        {opts.map(opt => (
          <button
            key={opt.hours}
            onClick={() => onChange(opt.hours)}
            className={cn(
              'py-2 rounded-lg border text-xs font-semibold transition-all',
              value === opt.hours
                ? 'border-accent/50 bg-accent/8 text-accent'
                : 'border-border text-secondary hover:border-border-muted hover:text-primary',
            )}
          >
            <div className="text-sm font-bold">{opt.short}</div>
            <div className="text-[10px] opacity-70">{opt.label}</div>
          </button>
        ))}
      </div>
    </div>
  )
}

function AccountSection() {
  const { auth, config, logout, refresh } = useAuth()
  const [curPw, setCurPw] = useState('')
  const [newPw, setNewPw] = useState('')
  const [confPw, setConfPw] = useState('')
  const [showPw, setShowPw] = useState(false)
  const [saving, setSaving] = useState(false)
  const [displayName, setDisplayName] = useState('')
  const [recoveryEmail, setRecoveryEmail] = useState('')
  const [savingProfile, setSavingProfile] = useState(false)

  const curId = useId()
  const newId = useId()
  const confId = useId()
  const dispNameId = useId()
  const recEmailId = useId()

  useEffect(() => {
    if (auth?.user) {
      setDisplayName(auth.user.displayName ?? '')
      setRecoveryEmail(auth.user.email ?? '')
    }
  }, [auth?.user?.displayName, auth?.user?.email])

  if (!auth?.user) {
    return (
      <div className="flex items-center justify-between gap-3">
        <div>
          <p className="text-sm font-medium text-primary">Guest session</p>
          <p className="text-xs text-secondary mt-0.5">
            Sign in with an account created by your admin to save private mailboxes across devices.
          </p>
        </div>
        <a
          href="/login"
          className="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold shrink-0 transition-colors"
        >
          Sign in
        </a>
      </div>
    )
  }

  const u = auth.user

  async function handleSaveProfile(e: React.FormEvent) {
    e.preventDefault()
    setSavingProfile(true)
    try {
      await updateProfile({ displayName: displayName.trim(), email: recoveryEmail.trim() })
      await refresh()
      toast.success('Profile updated')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to update profile')
    } finally {
      setSavingProfile(false)
    }
  }

  async function handleChangePassword(e: React.FormEvent) {
    e.preventDefault()
    if (newPw.length < 8) {
      toast.error('New password must be at least 8 characters')
      return
    }
    if (newPw !== confPw) {
      toast.error('Passwords do not match')
      return
    }
    setSaving(true)
    try {
      await changeOwnPassword(curPw, newPw, confPw)
      setCurPw(''); setNewPw(''); setConfPw('')
      toast.success('Password updated')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to change password')
    } finally {
      setSaving(false)
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex items-center justify-between gap-3">
        <div>
          <p className="text-sm font-semibold text-primary">
            {u.displayName || u.username} <span className="font-mono text-xs text-muted">@{u.username}</span>
          </p>
          <p className="text-xs text-secondary mt-0.5">
            Role: <span className="uppercase font-mono text-emerald-400">{u.role}</span> · Quota:{' '}
            {u.maxMailboxes === 0 ? 'Unlimited' : `${u.maxMailboxes} mailboxes`}
          </p>
        </div>
        <button
          onClick={() => void logout()}
          className="px-3 py-1.5 rounded-lg border border-border text-xs text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
        >
          Sign out
        </button>
      </div>

      {config?.domains && config.domains.length > 0 && (
        <div className="flex items-center gap-1.5 flex-wrap text-[11px] text-muted">
          <Globe className="size-3 text-emerald-400" />
          <span>Available domains:</span>
          {config.domains.map(d => (
            <span key={d} className="px-1.5 py-0.5 rounded bg-surface-2 border border-border font-mono text-secondary">
              {d}
            </span>
          ))}
        </div>
      )}

      {!u.isEnvAdmin && (
        <form onSubmit={e => void handleSaveProfile(e)} className="pt-3 border-t border-border space-y-2.5">
          <p className="text-xs font-semibold text-primary">Profile &amp; Recovery Email</p>
          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            <div>
              <label htmlFor={dispNameId} className="block text-[11px] font-medium text-secondary mb-1">Display name</label>
              <input
                id={dispNameId}
                type="text"
                maxLength={80}
                value={displayName}
                onChange={e => setDisplayName(e.target.value)}
                placeholder="Your name"
                className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            </div>
            <div>
              <label htmlFor={recEmailId} className="block text-[11px] font-medium text-secondary mb-1">
                Recovery email (for password resets)
              </label>
              <input
                id={recEmailId}
                type="email"
                spellCheck={false}
                value={recoveryEmail}
                onChange={e => setRecoveryEmail(e.target.value)}
                placeholder="you@example.com"
                className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            </div>
          </div>
          <button
            type="submit"
            disabled={savingProfile}
            className="px-3 py-1.5 rounded-lg border border-border bg-surface-0 hover:bg-surface-2 text-xs font-semibold text-primary disabled:opacity-40 transition-colors"
          >
            {savingProfile ? 'Saving…' : 'Save Profile'}
          </button>
        </form>
      )}

      {!u.isEnvAdmin && (
        <form onSubmit={handleChangePassword} className="pt-3 border-t border-border space-y-2.5">
          <p className="text-xs font-semibold text-primary flex items-center gap-1.5">
            <KeyRound className="size-3.5 text-muted" /> Change password
          </p>
          <div className="grid grid-cols-1 sm:grid-cols-3 gap-2">
            <div>
              <label htmlFor={curId} className="sr-only">Current password</label>
              <input
                id={curId}
                type="password"
                autoComplete="current-password"
                required
                value={curPw}
                onChange={e => setCurPw(e.target.value)}
                placeholder="Current password"
                className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            </div>
            <div className="relative">
              <label htmlFor={newId} className="sr-only">New password</label>
              <input
                id={newId}
                type={showPw ? 'text' : 'password'}
                autoComplete="new-password"
                minLength={8}
                required
                value={newPw}
                onChange={e => setNewPw(e.target.value)}
                placeholder="New password (8+ chars)"
                className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 pr-8 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
              <button
                type="button"
                onClick={() => setShowPw(v => !v)}
                aria-pressed={showPw}
                aria-label={showPw ? 'Hide password' : 'Show password'}
                className="absolute right-2 top-1/2 -translate-y-1/2 text-muted hover:text-secondary"
              >
                {showPw ? <EyeOff className="size-3.5" /> : <Eye className="size-3.5" />}
              </button>
            </div>
            <div>
              <label htmlFor={confId} className="sr-only">Confirm password</label>
              <input
                id={confId}
                type={showPw ? 'text' : 'password'}
                autoComplete="new-password"
                minLength={8}
                required
                value={confPw}
                onChange={e => setConfPw(e.target.value)}
                placeholder="Confirm password"
                className="w-full bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            </div>
          </div>
          <button
            type="submit"
            disabled={saving}
            className="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold disabled:opacity-40 transition-colors"
          >
            {saving ? 'Updating…' : 'Update password'}
          </button>
        </form>
      )}
    </div>
  )
}

function SoundSection({ enabled, onToggle }: { enabled: boolean; onToggle: () => void }) {
  return (
    <div className="flex items-center justify-between gap-4">
      <div>
        <p className="text-sm font-medium text-primary">Arrival chime</p>
        <p className="text-xs text-secondary mt-0.5">
          Play a soft chime when a new email arrives (uses Web Audio API).
        </p>
      </div>
      <button
        onClick={onToggle}
        role="switch"
        aria-checked={enabled}
        title={enabled ? 'Disable sound' : 'Enable sound'}
        className={cn(
          'relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent',
          enabled ? 'bg-emerald-600' : 'bg-surface-3',
        )}
      >
        <span
          className={cn(
            'size-3.5 rounded-full bg-white shadow transition-transform',
            enabled ? 'translate-x-[19px]' : 'translate-x-[3px]',
          )}
        />
      </button>
    </div>
  )
}

function ExportSection({ emails, mailbox }: { emails: Email[]; mailbox: Mailbox | null }) {
  const [exportingZip, setExportingZip] = useState(false)
  const address = mailbox?.localPart ?? 'inbox'
  const count = emails.length

  const handleJSON = () => {
    if (count === 0) { toast.error('No emails to export'); return }
    exportEmailsJSON(emails, `${address}_${dateStamp()}.json`)
    toast.success(`Exported ${count} email${count !== 1 ? 's' : ''} as JSON`)
  }

  const handleZIP = async () => {
    if (count === 0) { toast.error('No emails to export'); return }
    setExportingZip(true)
    try {
      await exportEmailsZIP(emails, `${address}_${dateStamp()}.zip`)
      toast.success(`Exported ${count} email${count !== 1 ? 's' : ''} as .eml ZIP`)
    } catch {
      toast.error('Export failed')
    } finally {
      setExportingZip(false)
    }
  }

  return (
    <div className="space-y-3">
      <p className="text-xs text-secondary">
        {count > 0
          ? `Export all ${count} email${count !== 1 ? 's' : ''} from the active inbox.`
          : 'No emails in the active inbox to export.'}
      </p>
      <div className="flex gap-2">
        <button
          onClick={handleJSON}
          disabled={count === 0}
          className={cn(
            'flex-1 flex items-center justify-center gap-2 py-2.5 px-3 rounded-lg border text-xs font-medium transition-all',
            count > 0
              ? 'border-border text-primary hover:border-border-muted hover:bg-surface-2'
              : 'border-border text-faint cursor-not-allowed',
          )}
        >
          <FileJson className="size-3.5" />
          Export JSON
        </button>
        <button
          onClick={handleZIP}
          disabled={count === 0 || exportingZip}
          className={cn(
            'flex-1 flex items-center justify-center gap-2 py-2.5 px-3 rounded-lg border text-xs font-medium transition-all',
            count > 0 && !exportingZip
              ? 'border-border text-primary hover:border-border-muted hover:bg-surface-2'
              : 'border-border text-faint cursor-not-allowed',
          )}
        >
          {exportingZip
            ? <Loader2 className="size-3.5 animate-spin" />
            : <Archive className="size-3.5" />}
          Export .eml ZIP
        </button>
      </div>
    </div>
  )
}

function dateStamp() {
  return new Date().toISOString().slice(0, 10)
}

function AboutSection() {
  const [version, setVersion] = useState('v1.0.0')

  useEffect(() => {
    health()
      .then(h => {
        if (typeof h.version === 'string') setVersion(h.version)
      })
      .catch(() => {})
  }, [])

  return (
    <div className="space-y-3">
      <div className="grid grid-cols-2 gap-2 text-xs">
        {[
          ['Version', version],
          ['License', 'Apache 2.0'],
        ].map(([k, v]) => (
          <div key={k} className="flex flex-col">
            <span className="text-muted">{k}</span>
            <span className="text-primary font-medium font-mono text-[11px]">{v}</span>
          </div>
        ))}
      </div>
      <div className="flex flex-col gap-1 pt-2 border-t border-border">
        <div className="flex items-center gap-3">
          <a
            href="https://github.com/dml-labs/veyldock"
            target="_blank"
            rel="noopener noreferrer"
            className="text-xs text-secondary hover:text-primary transition-colors underline underline-offset-2"
          >
            GitHub →
          </a>
          <a
            href="https://github.com/dml-labs/veyldock/releases"
            target="_blank"
            rel="noopener noreferrer"
            className="text-xs text-secondary hover:text-primary transition-colors underline underline-offset-2"
          >
            Releases →
          </a>
          <a
            href="https://github.com/dml-labs/veyldock/issues"
            target="_blank"
            rel="noopener noreferrer"
            className="text-xs text-secondary hover:text-primary transition-colors underline underline-offset-2"
          >
            Issues →
          </a>
        </div>
      </div>
    </div>
  )
}

function ToggleRow({
  label, description, enabled, onToggle,
}: {
  label: string; description: string; enabled: boolean; onToggle: () => void
}) {
  return (
    <div className="flex items-center justify-between gap-4">
      <div>
        <p className="text-sm font-medium text-primary">{label}</p>
        <p className="text-xs text-secondary mt-0.5">{description}</p>
      </div>
      <button
        onClick={onToggle}
        role="switch"
        aria-checked={enabled}
        className={cn(
          'relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full transition-colors focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-accent',
          enabled ? 'bg-emerald-600' : 'bg-surface-3',
        )}
      >
        <span
          className={cn(
            'size-3.5 rounded-full bg-white shadow transition-transform',
            enabled ? 'translate-x-[19px]' : 'translate-x-[3px]',
          )}
        />
      </button>
    </div>
  )
}

export function SettingsPanel({
  defaultTTLHours,
  onDefaultTTLChange,
  tabs = [],
  activeMailbox,
  activeEmails,
  soundEnabled,
  onSoundToggle,
  desktopNotifications,
  onDesktopNotificationsToggle,
  onTestDesktopNotification,
  blockRemoteImages,
  onBlockRemoteImagesToggle,
  onOutboundChanged,
  onOpenQuickAlias,
}: Props) {
  const { auth } = useAuth()
  const isDbUser = Boolean(auth?.authenticated && auth?.user && !auth.user.isEnvAdmin)
  return (
    <motion.div
      initial={{ opacity: 0, x: 12 }}
      animate={{ opacity: 1, x: 0 }}
      transition={{ duration: 0.2 }}
      className="flex-1 min-h-0 w-full overflow-y-auto scroll-pane bg-surface-0 bg-mesh"
    >
      <div className="max-w-2xl mx-auto px-4 sm:px-6 py-6 sm:py-8 pb-safe space-y-4">
        <div className="mb-6">
          <h1 className="text-xl font-bold text-primary tracking-tight">Settings</h1>
          <p className="text-sm text-secondary mt-1">Account, appearance, mailbox defaults, alerts, privacy, and export.</p>
        </div>

        <Section title="Account" icon={<User className="size-3.5" />}>
          <AccountSection />
        </Section>

        {isDbUser && (
          <Section title="Two-Factor Auth (2FA) & Passkeys" icon={<ShieldCheck className="size-3.5" />}>
            <Security2FASection />
          </Section>
        )}

        <Section title="Appearance" icon={<Sun className="size-3.5" />}>
          <ThemePicker />
        </Section>

        <Section title="Mailbox" icon={<Info className="size-3.5" />}>
          <TTLPicker value={defaultTTLHours} onChange={onDefaultTTLChange} isAuthenticated={Boolean(auth?.authenticated)} />
        </Section>

        <Section title="Notifications & Mobile Alerts" icon={<Bell className="size-3.5" />}>
          <div className="space-y-4">
            <SoundSection enabled={soundEnabled} onToggle={onSoundToggle} />
            <NotificationsSettings
              tabs={tabs}
              canManageRemote={isDbUser}
              desktopEnabled={desktopNotifications}
              onDesktopToggle={onDesktopNotificationsToggle}
              onTestDesktop={onTestDesktopNotification}
            />
          </div>
        </Section>

        {isDbUser && (
          <Section title="Sending, SMTP Relay & Auto-Forwarding" icon={<Send className="size-3.5" />}>
            <OutboundSmtpSection tabs={tabs} onRelayChanged={onOutboundChanged} />
          </Section>
        )}

        {isDbUser && (
          <Section title="Mail Clients (IMAP / POP3) & App Passwords" icon={<Laptop className="size-3.5" />}>
            <MailClientsSection />
          </Section>
        )}

        {onOpenQuickAlias && (
          <Section title="Quick Alias & Browser Extension" icon={<Zap className="size-3.5" />}>
            <QuickAliasSection onOpenQuickWidget={onOpenQuickAlias} />
          </Section>
        )}

        <Section title="Privacy, Blocklist & Auto-Rules" icon={<ShieldOff className="size-3.5" />}>
          <div className="space-y-4">
            <ToggleRow
              label="Block remote images"
              description="Prevent tracking pixels and remote images from loading in HTML emails."
              enabled={blockRemoteImages}
              onToggle={onBlockRemoteImagesToggle}
            />
            {isDbUser && <PrivacyRulesSection tabs={tabs} />}
          </div>
        </Section>

        <Section title="Export" icon={<Download className="size-3.5" />}>
          <ExportSection emails={activeEmails} mailbox={activeMailbox} />
        </Section>

        <Section title="About VeylDock" icon={<Info className="size-3.5" />}>
          <AboutSection />
        </Section>
      </div>
    </motion.div>
  )
}
