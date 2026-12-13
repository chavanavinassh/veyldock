import { useCallback, useEffect, useId, useState } from 'react'
import { BellRing, Plus, Send, Trash2, KeyRound } from 'lucide-react'
import { toast } from 'sonner'
import {
  createNotificationChannel,
  deleteNotificationChannel,
  listNotificationChannels,
  testNotificationChannel,
  updateNotificationChannel,
} from '@/api/client'
import { cn } from '@/lib/utils'
import { getAliasDisplayLabel } from '@/lib/inbox'
import type { MailboxTab } from '@/hooks/useMailboxTabs'
import type { NotificationChannel, NotificationChannelType } from '@/types'

interface Props {
  tabs: MailboxTab[]
  canManageRemote?: boolean
  desktopEnabled: boolean
  onDesktopToggle: (enabled: boolean) => void
  onTestDesktop: () => void
}

const TYPE_META: Record<NotificationChannelType, { label: string; hint: string }> = {
  ntfy:     { label: 'ntfy.sh',  hint: 'Instant iOS / Android push via ntfy topic' },
  telegram: { label: 'Telegram', hint: 'Receive alerts from your Telegram bot' },
  discord:  { label: 'Discord',  hint: 'Post alerts to a private Discord channel webhook' },
  webhook:  { label: 'Webhook',  hint: 'JSON POST payload with optional HMAC signature' },
}

export function NotificationsSettings({
  tabs,
  canManageRemote = false,
  desktopEnabled,
  onDesktopToggle,
  onTestDesktop,
}: Props) {
  const [channels, setChannels] = useState<NotificationChannel[]>([])
  const [loading, setLoading] = useState(false)
  const [adding, setAdding] = useState(false)
  const [testingId, setTestingId] = useState<string | null>(null)
  const [permission, setPermission] = useState<NotificationPermission | 'unsupported'>(() =>
    typeof Notification === 'undefined' ? 'unsupported' : Notification.permission,
  )

  const [type, setType] = useState<NotificationChannelType>('ntfy')
  const [name, setName] = useState('')
  const [mailboxId, setMailboxId] = useState('')
  const [otpOnly, setOtpOnly] = useState(false)
  const [serverUrl, setServerUrl] = useState('https://ntfy.sh')
  const [topic, setTopic] = useState('')
  const [token, setToken] = useState('')
  const [botToken, setBotToken] = useState('')
  const [chatId, setChatId] = useState('')
  const [webhookUrl, setWebhookUrl] = useState('')

  const nameId = useId()
  const topicId = useId()

  const loadChannels = useCallback(async () => {
    if (!canManageRemote) return
    setLoading(true)
    try {
      const res = await listNotificationChannels()
      setChannels(res.channels ?? [])
    } catch {
      /* signed-out or unavailable */
    } finally {
      setLoading(false)
    }
  }, [canManageRemote])

  useEffect(() => {
    if (canManageRemote) void loadChannels()
  }, [canManageRemote, loadChannels])

  const handleDesktopSwitch = async () => {
    if (typeof Notification === 'undefined') {
      toast.error('Browser notifications are not supported here')
      return
    }
    if (!desktopEnabled) {
      let perm = Notification.permission
      if (perm === 'default') {
        perm = await Notification.requestPermission()
      }
      setPermission(perm)
      if (perm !== 'granted') {
        toast.error('Notification permission was not granted by the browser')
        return
      }
      onDesktopToggle(true)
      toast.success('Browser desktop alerts enabled')
    } else {
      onDesktopToggle(false)
    }
  }

  const handleAddChannel = async (e: React.FormEvent) => {
    e.preventDefault()
    setAdding(true)
    try {
      const ch = await createNotificationChannel({
        mailboxId: mailboxId || undefined,
        type,
        name: name.trim() || undefined,
        otpOnly,
        ...(type === 'ntfy' ? { serverUrl: serverUrl.trim(), topic: topic.trim(), token: token.trim() || undefined } : {}),
        ...(type === 'telegram' ? { botToken: botToken.trim(), chatId: chatId.trim() } : {}),
        ...(type === 'discord' ? { webhookUrl: webhookUrl.trim() } : {}),
        ...(type === 'webhook' ? { webhookUrl: webhookUrl.trim(), token: token.trim() || undefined } : {}),
      })
      setChannels(prev => [ch, ...prev])
      setName('')
      setTopic('')
      setToken('')
      setBotToken('')
      setChatId('')
      setWebhookUrl('')
      setOtpOnly(false)
      toast.success('Mobile / webhook alert channel added')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to add channel')
    } finally {
      setAdding(false)
    }
  }

  const handleToggleChannel = async (ch: NotificationChannel, patch: { enabled?: boolean; otpOnly?: boolean }) => {
    try {
      const updated = await updateNotificationChannel(ch.id, patch)
      setChannels(prev => prev.map(item => (item.id === ch.id ? updated : item)))
    } catch {
      toast.error('Failed to update channel')
    }
  }

  const handleDeleteChannel = async (id: string) => {
    try {
      await deleteNotificationChannel(id)
      setChannels(prev => prev.filter(item => item.id !== id))
      toast.success('Alert channel deleted')
    } catch {
      toast.error('Failed to delete channel')
    }
  }

  const handleTestChannel = async (id: string) => {
    setTestingId(id)
    try {
      await testNotificationChannel(id)
      toast.success('Test notification sent')
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Test failed')
    } finally {
      setTestingId(null)
    }
  }

  const mailboxes = tabs.map(t => t.mailbox).filter((m): m is NonNullable<typeof m> => m !== null)

  return (
    <div className="space-y-4">
      {/* Desktop / Browser Notification API */}
      <div className="flex items-center justify-between gap-4 pt-2 border-t border-border">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <p className="text-sm font-medium text-primary">Browser desktop alerts</p>
            <span className={cn(
              'text-[10px] px-1.5 py-0.5 rounded font-medium',
              permission === 'granted' ? 'bg-emerald-500/15 text-emerald-400'
                : permission === 'denied' ? 'bg-red-500/15 text-red-400'
                : 'bg-surface-2 text-muted',
            )}>
              {permission === 'unsupported' ? 'Unsupported' : permission}
            </span>
          </div>
          <p className="text-xs text-secondary mt-0.5">
            Show OS desktop notifications (with detected OTP codes) when new emails arrive.
          </p>
          {desktopEnabled && permission === 'granted' && (
            <button
              type="button"
              onClick={onTestDesktop}
              className="mt-1.5 text-[11px] font-medium text-emerald-400 hover:underline"
            >
              Send test browser alert
            </button>
          )}
        </div>
        <button
          type="button"
          onClick={() => void handleDesktopSwitch()}
          role="switch"
          aria-checked={desktopEnabled && permission === 'granted'}
          aria-label="Toggle browser desktop alerts"
          className={cn(
            'relative inline-flex h-5 w-9 shrink-0 cursor-pointer items-center rounded-full transition-colors',
            desktopEnabled && permission === 'granted' ? 'bg-emerald-600' : 'bg-surface-3',
          )}
        >
          <span
            className={cn(
              'size-3.5 rounded-full bg-white shadow transition-transform',
              desktopEnabled && permission === 'granted' ? 'translate-x-[19px]' : 'translate-x-[3px]',
            )}
          />
        </button>
      </div>

      {/* Server-pushed Mobile & Webhook Alerts */}
      <div className="pt-3 border-t border-border space-y-3">
        <div>
          <p className="text-xs font-semibold text-primary flex items-center gap-1.5">
            <BellRing className="size-3.5 text-emerald-400" />
            Mobile &amp; Webhook Push Channels
          </p>
          <p className="text-[11px] text-secondary mt-0.5">
            Get instant phone alerts even when your browser is closed via ntfy.sh, Telegram, Discord, or Webhook.
          </p>
        </div>

        {!canManageRemote ? (
          <p className="text-xs text-muted italic">
            Sign in with a personal user account to connect ntfy.sh, Telegram, Discord, or Webhook alerts.
          </p>
        ) : loading ? (
          <p className="text-xs text-muted">Loading alert channels…</p>
        ) : channels.length > 0 && (
          <div className="space-y-2">
            {channels.map(ch => {
              const alias = mailboxes.find(m => m.id === ch.mailboxId)
              return (
                <div key={ch.id} className="rounded-lg border border-border bg-surface-0 px-3 py-2 flex items-center gap-2.5">
                  <div className="min-w-0 flex-1">
                    <div className="flex items-center gap-1.5 flex-wrap">
                      <span className="text-xs font-semibold text-primary">{ch.name}</span>
                      <span className="text-[10px] uppercase font-mono px-1.5 py-0.5 rounded bg-surface-2 text-secondary">
                        {ch.type}
                      </span>
                      {alias && (
                        <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-surface-2 text-muted">
                          {getAliasDisplayLabel(alias)}
                        </span>
                      )}
                      {ch.otpOnly && (
                        <span className="inline-flex items-center gap-0.5 text-[10px] px-1.5 py-0.5 rounded bg-amber-500/15 text-amber-400">
                          <KeyRound className="size-2.5" /> OTP only
                        </span>
                      )}
                    </div>
                    <p className="text-[11px] font-mono text-muted truncate mt-0.5">{ch.targetHint}</p>
                  </div>

                  <button
                    type="button"
                    onClick={() => void handleToggleChannel(ch, { enabled: !ch.enabled })}
                    className={cn(
                      'px-2 py-1 rounded text-[10px] font-semibold border transition-colors',
                      ch.enabled
                        ? 'bg-emerald-500/15 text-emerald-400 border-emerald-500/30'
                        : 'bg-surface-2 text-muted border-border',
                    )}
                  >
                    {ch.enabled ? 'On' : 'Off'}
                  </button>
                  <button
                    type="button"
                    disabled={testingId === ch.id}
                    onClick={() => void handleTestChannel(ch.id)}
                    title="Send test push"
                    aria-label={`Test ${ch.name}`}
                    className="p-1.5 rounded border border-border text-secondary hover:text-emerald-400 hover:bg-surface-2 disabled:opacity-40 transition-colors"
                  >
                    <Send className="size-3" />
                  </button>
                  <button
                    type="button"
                    onClick={() => void handleDeleteChannel(ch.id)}
                    title="Delete channel"
                    aria-label={`Delete ${ch.name}`}
                    className="p-1.5 rounded border border-border text-muted hover:text-red-400 hover:bg-red-950/20 transition-colors"
                  >
                    <Trash2 className="size-3" />
                  </button>
                </div>
              )
            })}
          </div>
        )}

        {canManageRemote && (
        <form onSubmit={e => void handleAddChannel(e)} className="rounded-xl border border-border bg-surface-0 p-3 space-y-2.5">
          <div className="grid grid-cols-2 sm:grid-cols-4 gap-1.5">
            {(Object.keys(TYPE_META) as NotificationChannelType[]).map(t => (
              <button
                key={t}
                type="button"
                onClick={() => setType(t)}
                className={cn(
                  'py-1.5 px-2 rounded-lg text-[11px] font-semibold border transition-colors',
                  type === t
                    ? 'bg-emerald-600/20 text-emerald-400 border-emerald-500/40'
                    : 'bg-surface-1 text-secondary border-border hover:text-primary',
                )}
              >
                {TYPE_META[t].label}
              </button>
            ))}
          </div>
          <p className="text-[11px] text-muted">{TYPE_META[type].hint}</p>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            <div>
              <label htmlFor={nameId} className="sr-only">Channel Name</label>
              <input
                id={nameId}
                value={name}
                onChange={e => setName(e.target.value)}
                placeholder="Label (e.g. My Phone)"
                className="w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            </div>
            <select
              value={mailboxId}
              onChange={e => setMailboxId(e.target.value)}
              aria-label="Alias filter"
              className="w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
            >
              <option value="">All active aliases</option>
              {mailboxes.map(mb => (
                <option key={mb.id} value={mb.id}>
                  Only {getAliasDisplayLabel(mb)} ({mb.address})
                </option>
              ))}
            </select>
          </div>

          {type === 'ntfy' && (
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <input
                id={topicId}
                required
                value={topic}
                onChange={e => setTopic(e.target.value)}
                placeholder="ntfy topic (e.g. veyldock-secret-99)"
                className="w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
              <input
                value={serverUrl}
                onChange={e => setServerUrl(e.target.value)}
                placeholder="https://ntfy.sh"
                className="w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
              <input
                type="password"
                value={token}
                onChange={e => setToken(e.target.value)}
                placeholder="Bearer token (optional)"
                className="sm:col-span-2 w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            </div>
          )}

          {type === 'telegram' && (
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <input
                required
                type="password"
                value={botToken}
                onChange={e => setBotToken(e.target.value)}
                placeholder="Bot Token (123456:ABC...)"
                className="w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
              <input
                required
                value={chatId}
                onChange={e => setChatId(e.target.value)}
                placeholder="Chat ID (e.g. 987654321)"
                className="w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            </div>
          )}

          {(type === 'discord' || type === 'webhook') && (
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <input
                required
                type="url"
                value={webhookUrl}
                onChange={e => setWebhookUrl(e.target.value)}
                placeholder={type === 'discord' ? 'https://discord.com/api/webhooks/...' : 'https://example.com/webhook'}
                className={cn(
                  'w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50',
                  type === 'discord' && 'sm:col-span-2',
                )}
              />
              {type === 'webhook' && (
                <input
                  type="password"
                  value={token}
                  onChange={e => setToken(e.target.value)}
                  placeholder="HMAC Secret (optional)"
                  className="w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              )}
            </div>
          )}

          <div className="flex items-center justify-between gap-2 pt-1">
            <label className="flex items-center gap-1.5 text-[11px] text-secondary cursor-pointer">
              <input
                type="checkbox"
                checked={otpOnly}
                onChange={e => setOtpOnly(e.target.checked)}
                className="accent-emerald-500"
              />
              <span>Only alert when OTP / verification code is detected</span>
            </label>
            <button
              type="submit"
              disabled={adding}
              className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-semibold transition-colors shrink-0"
            >
              <Plus className="size-3.5" />
              {adding ? 'Adding…' : 'Add Alert'}
            </button>
          </div>
        </form>
        )}
      </div>
    </div>
  )
}
