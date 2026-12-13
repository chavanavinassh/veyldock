import { useCallback, useEffect, useState } from 'react'
import { Ban, Plus, ShieldAlert, Sparkles, Trash2, Zap } from 'lucide-react'
import { toast } from 'sonner'
import {
  addBlockedSender,
  createEmailRule,
  deleteBlockedSender,
  deleteEmailRule,
  listBlockedSenders,
  listEmailRules,
  updateEmailRule,
} from '@/api/client'
import { cn } from '@/lib/utils'
import { getAliasDisplayLabel } from '@/lib/inbox'
import type { MailboxTab } from '@/hooks/useMailboxTabs'
import type { BlockedSender, EmailRule, EmailRuleAction } from '@/types'

interface Props {
  tabs: MailboxTab[]
}

const ACTION_LABELS: Record<EmailRuleAction, string> = {
  archive:      'Auto-archive',
  star:         'Auto-star',
  tag:          'Auto-tag',
  keep:         'Keep permanently',
  delete_after: 'Auto-delete after delay',
}

export function PrivacyRulesSection({ tabs }: Props) {
  const [blocked, setBlocked] = useState<BlockedSender[]>([])
  const [rules, setRules] = useState<EmailRule[]>([])
  const [loading, setLoading] = useState(true)

  // Blocklist form
  const [pattern, setPattern] = useState('')
  const [blockMailboxId, setBlockMailboxId] = useState('')
  const [addingBlock, setAddingBlock] = useState(false)

  // Rule form
  const [ruleName, setRuleName] = useState('')
  const [ruleMailboxId, setRuleMailboxId] = useState('')
  const [matchFrom, setMatchFrom] = useState('')
  const [matchSubject, setMatchSubject] = useState('')
  const [matchOtp, setMatchOtp] = useState(false)
  const [matchNewsletter, setMatchNewsletter] = useState(false)
  const [action, setAction] = useState<EmailRuleAction>('archive')
  const [deleteMins, setDeleteMins] = useState(60)
  const [tagName, setTagName] = useState('Receipts')
  const [addingRule, setAddingRule] = useState(false)

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const [bRes, rRes] = await Promise.all([listBlockedSenders(), listEmailRules()])
      setBlocked(bRes.blocked ?? [])
      setRules(rRes.rules ?? [])
    } catch {
      /* ignore */
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  const handleAddBlock = async (e: React.FormEvent) => {
    e.preventDefault()
    if (!pattern.trim()) return
    setAddingBlock(true)
    try {
      const created = await addBlockedSender({
        pattern: pattern.trim(),
        mailboxId: blockMailboxId || undefined,
      })
      setBlocked(prev => (prev.some(b => b.id === created.id) ? prev : [created, ...prev]))
      setPattern('')
      toast.success(`Blocked "${created.pattern}"`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to block sender')
    } finally {
      setAddingBlock(false)
    }
  }

  const handleDeleteBlock = async (id: string) => {
    try {
      await deleteBlockedSender(id)
      setBlocked(prev => prev.filter(b => b.id !== id))
      toast.success('Removed from blocklist')
    } catch {
      toast.error('Failed to remove blocked sender')
    }
  }

  const handleAddRule = async (e: React.FormEvent) => {
    e.preventDefault()
    setAddingRule(true)
    try {
      const created = await createEmailRule({
        mailboxId: ruleMailboxId || undefined,
        name: ruleName.trim() || undefined,
        matchFrom: matchFrom.trim() || undefined,
        matchSubject: matchSubject.trim() || undefined,
        matchOtp,
        matchNewsletter,
        action,
        deleteAfterMins: action === 'delete_after' ? Number(deleteMins) || 60 : 0,
        tagName: action === 'tag' ? tagName.trim() : undefined,
      })
      setRules(prev => [created, ...prev])
      setRuleName('')
      setMatchFrom('')
      setMatchSubject('')
      setMatchOtp(false)
      setMatchNewsletter(false)
      toast.success(`Rule "${created.name}" created`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to create rule')
    } finally {
      setAddingRule(false)
    }
  }

  const applyPreset = async (preset: 'otp_1h' | 'keep_receipts' | 'archive_newsletters' | 'tag_receipts') => {
    try {
      let payload: Parameters<typeof createEmailRule>[0]
      if (preset === 'otp_1h') {
        payload = { name: 'Auto-delete OTPs after 1h', matchOtp: true, action: 'delete_after', deleteAfterMins: 60 }
      } else if (preset === 'keep_receipts') {
        payload = { name: 'Keep receipts forever', matchSubject: 'receipt', action: 'keep' }
      } else if (preset === 'tag_receipts') {
        payload = { name: 'Auto-tag Receipts', matchSubject: 'receipt', action: 'tag', tagName: 'Receipts' }
      } else {
        payload = { name: 'Auto-archive newsletters', matchNewsletter: true, action: 'archive' }
      }
      const created = await createEmailRule(payload)
      setRules(prev => [created, ...prev])
      toast.success(`Added "${created.name}"`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to add preset rule')
    }
  }

  const handleToggleRule = async (rule: EmailRule) => {
    try {
      const updated = await updateEmailRule(rule.id, { enabled: !rule.enabled })
      setRules(prev => prev.map(r => (r.id === rule.id ? updated : r)))
    } catch {
      toast.error('Failed to update rule')
    }
  }

  const handleDeleteRule = async (id: string) => {
    try {
      await deleteEmailRule(id)
      setRules(prev => prev.filter(r => r.id !== id))
      toast.success('Rule deleted')
    } catch {
      toast.error('Failed to delete rule')
    }
  }

  if (loading) {
    return <p className="text-xs text-muted pt-3 border-t border-border">Loading privacy rules…</p>
  }

  const mailboxes = tabs.map(t => t.mailbox).filter((m): m is NonNullable<typeof m> => m !== null)

  return (
    <div className="space-y-5 pt-4 border-t border-border">
      {/* ── Personal Sender Blocklist ──────────────────────────── */}
      <div className="space-y-2.5">
        <div>
          <p className="text-xs font-semibold text-primary flex items-center gap-1.5">
            <Ban className="size-3.5 text-red-400" />
            Personal Sender &amp; Domain Blocklist
          </p>
          <p className="text-[11px] text-secondary mt-0.5">
            Emails from matching senders or domains (e.g. <code className="font-mono">spam@evil.com</code> or <code className="font-mono">@spamdomain.com</code>) are automatically dropped at SMTP delivery.
          </p>
        </div>

        {blocked.length > 0 && (
          <div className="flex flex-wrap gap-1.5">
            {blocked.map(entry => {
              const alias = mailboxes.find(m => m.id === entry.mailboxId)
              return (
                <span
                  key={entry.id}
                  className="inline-flex items-center gap-1.5 px-2 py-1 rounded-lg bg-surface-0 border border-border text-[11px] font-mono text-primary"
                >
                  <span>{entry.pattern}</span>
                  {alias && (
                    <span className="text-[9px] text-muted">({getAliasDisplayLabel(alias)})</span>
                  )}
                  <button
                    type="button"
                    onClick={() => void handleDeleteBlock(entry.id)}
                    aria-label={`Unblock ${entry.pattern}`}
                    className="text-muted hover:text-red-400 transition-colors"
                  >
                    <Trash2 className="size-3" />
                  </button>
                </span>
              )
            })}
          </div>
        )}

        <form onSubmit={e => void handleAddBlock(e)} className="flex flex-wrap items-center gap-2">
          <input
            value={pattern}
            onChange={e => setPattern(e.target.value)}
            placeholder="sender@domain.com or @domain.com"
            aria-label="Sender or domain to block"
            className="flex-1 min-w-[180px] bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50"
          />
          <select
            value={blockMailboxId}
            onChange={e => setBlockMailboxId(e.target.value)}
            aria-label="Blocklist alias scope"
            className="bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
          >
            <option value="">All my aliases</option>
            {mailboxes.map(mb => (
              <option key={mb.id} value={mb.id}>
                Only {getAliasDisplayLabel(mb)}
              </option>
            ))}
          </select>
          <button
            type="submit"
            disabled={addingBlock || !pattern.trim()}
            className="inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-red-600/90 hover:bg-red-500 disabled:opacity-40 text-white text-xs font-semibold transition-colors"
          >
            <Ban className="size-3" /> {addingBlock ? 'Blocking…' : 'Block'}
          </button>
        </form>
      </div>

      {/* ── Auto-Rules (Newsletters, OTP expiry, Receipts) ─────── */}
      <div className="pt-4 border-t border-border space-y-3">
        <div>
          <p className="text-xs font-semibold text-primary flex items-center gap-1.5">
            <Zap className="size-3.5 text-emerald-400" />
            Inbox Automation &amp; Retention Rules
          </p>
          <p className="text-[11px] text-secondary mt-0.5">
            Auto-archive newsletters, delete verification codes after 1 hour, and lock receipts permanently (<code className="font-mono">keep</code> rules override auto-delete).
          </p>
        </div>

        {/* One-click quick presets */}
        <div className="flex flex-wrap gap-1.5">
          <button
            type="button"
            onClick={() => void applyPreset('otp_1h')}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-border bg-surface-0 hover:bg-surface-2 text-[11px] text-secondary hover:text-primary transition-colors"
          >
            <Sparkles className="size-3 text-amber-400" /> Auto-delete OTPs after 1h
          </button>
          <button
            type="button"
            onClick={() => void applyPreset('keep_receipts')}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-border bg-surface-0 hover:bg-surface-2 text-[11px] text-secondary hover:text-primary transition-colors"
          >
            <Sparkles className="size-3 text-emerald-400" /> Keep receipts forever
          </button>
          <button
            type="button"
            onClick={() => void applyPreset('archive_newsletters')}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-border bg-surface-0 hover:bg-surface-2 text-[11px] text-secondary hover:text-primary transition-colors"
          >
            <Sparkles className="size-3 text-blue-400" /> Auto-archive newsletters
          </button>
          <button
            type="button"
            onClick={() => void applyPreset('tag_receipts')}
            className="inline-flex items-center gap-1 px-2 py-1 rounded-lg border border-border bg-surface-0 hover:bg-surface-2 text-[11px] text-secondary hover:text-primary transition-colors"
          >
            <Sparkles className="size-3 text-violet-400" /> Auto-tag Receipts
          </button>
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
                      <span className={cn(
                        'text-[10px] px-1.5 py-0.5 rounded font-medium',
                        rule.action === 'keep' ? 'bg-emerald-500/15 text-emerald-400'
                          : rule.action === 'delete_after' ? 'bg-amber-500/15 text-amber-400'
                          : 'bg-surface-2 text-secondary',
                      )}>
                        {rule.action === 'delete_after'
                          ? `Delete after ${rule.deleteAfterMins}m`
                          : rule.action === 'tag' && rule.tagName
                            ? `Tag "${rule.tagName}"`
                            : ACTION_LABELS[rule.action]}
                      </span>
                      {alias && (
                        <span className="text-[10px] font-mono px-1.5 py-0.5 rounded bg-surface-2 text-muted">
                          {getAliasDisplayLabel(alias)}
                        </span>
                      )}
                      {rule.matchOtp && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-surface-2 text-muted">OTP</span>
                      )}
                      {rule.matchNewsletter && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-surface-2 text-muted">Newsletter</span>
                      )}
                      {rule.matchSubject && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-surface-2 text-muted">
                          "{rule.matchSubject}"
                        </span>
                      )}
                      {rule.matchFrom && (
                        <span className="text-[10px] px-1.5 py-0.5 rounded bg-surface-2 text-muted">
                          from "{rule.matchFrom}"
                        </span>
                      )}
                    </div>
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
                    aria-label={`Delete rule ${rule.name}`}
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
              placeholder="Rule name (optional)"
              className="bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
            <select
              value={ruleMailboxId}
              onChange={e => setRuleMailboxId(e.target.value)}
              aria-label="Rule alias scope"
              className="bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
            >
              <option value="">All active aliases</option>
              {mailboxes.map(mb => (
                <option key={mb.id} value={mb.id}>
                  Only {getAliasDisplayLabel(mb)} ({mb.address})
                </option>
              ))}
            </select>
          </div>

          <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
            <input
              value={matchFrom}
              onChange={e => setMatchFrom(e.target.value)}
              placeholder="From contains (optional)"
              className="bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
            <input
              value={matchSubject}
              onChange={e => setMatchSubject(e.target.value)}
              placeholder="Subject or text contains (e.g. receipt)"
              className="bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
          </div>

          <div className="flex flex-wrap gap-4 py-0.5">
            <label className="flex items-center gap-1.5 text-[11px] text-secondary cursor-pointer">
              <input
                type="checkbox"
                checked={matchOtp}
                onChange={e => setMatchOtp(e.target.checked)}
                className="accent-emerald-500"
              />
              <span>Matches OTP / verification codes</span>
            </label>
            <label className="flex items-center gap-1.5 text-[11px] text-secondary cursor-pointer">
              <input
                type="checkbox"
                checked={matchNewsletter}
                onChange={e => setMatchNewsletter(e.target.checked)}
                className="accent-emerald-500"
              />
              <span>Matches newsletters (<code className="font-mono">List-Unsubscribe</code>)</span>
            </label>
          </div>

          <div className="flex flex-wrap items-center gap-2 pt-1">
            <select
              value={action}
              onChange={e => setAction(e.target.value as EmailRuleAction)}
              aria-label="Rule action"
              className="bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary outline-none focus:border-emerald-500/50"
            >
              <option value="archive">Auto-archive immediately</option>
              <option value="tag">Auto-tag (folder/label)</option>
              <option value="delete_after">Auto-delete after delay</option>
              <option value="keep">Keep permanently (protect from auto-delete)</option>
              <option value="star">Auto-star</option>
            </select>

            {action === 'tag' && (
              <input
                value={tagName}
                onChange={e => setTagName(e.target.value)}
                placeholder="Tag name (e.g. Receipts)"
                aria-label="Rule tag name"
                className="w-36 bg-surface-1 border border-border rounded-lg px-2 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            )}

            {action === 'delete_after' && (
              <div className="flex items-center gap-1.5">
                <input
                  type="number"
                  min={1}
                  max={525600}
                  value={deleteMins}
                  onChange={e => setDeleteMins(Number(e.target.value))}
                  aria-label="Auto-delete minutes"
                  className="w-20 bg-surface-1 border border-border rounded-lg px-2 py-1.5 text-xs font-mono text-primary outline-none focus:border-emerald-500/50"
                />
                <span className="text-[11px] text-muted">minutes</span>
              </div>
            )}

            <button
              type="submit"
              disabled={addingRule}
              className="ml-auto inline-flex items-center gap-1 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-semibold transition-colors"
            >
              <Plus className="size-3.5" />
              {addingRule ? 'Saving…' : 'Add Rule'}
            </button>
          </div>
          <p className="text-[10px] text-muted flex items-center gap-1">
            <ShieldAlert className="size-3 shrink-0" />
            Tip: Combine "Keep receipts forever" with "Auto-delete OTPs after 1h" so verification codes purge automatically while purchase receipts remain saved.
          </p>
        </form>
      </div>
    </div>
  )
}
