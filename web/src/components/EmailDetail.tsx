import { useState, useMemo, useEffect } from 'react'
import { motion } from 'framer-motion'
import {
  Trash2, Code2, AlignLeft, List, Download, Paperclip,
  Mail, MailOpen, Clock, ArrowLeft, FileText, Image, Archive, ArchiveRestore, File,
  ShieldCheck, ShieldAlert, KeyRound, Check, Copy, Eye, Star, Reply, Forward,
  Ban, BellOff, Link2, AlertTriangle, ExternalLink,
  Tag, Plus, RotateCcw, MessageSquare, X, Printer, Calendar, FileCode,
  PenSquare, Sparkles,
} from 'lucide-react'
import { toast } from 'sonner'
import { cn, formatBytes, extractDisplayName, formatRelativeTime } from '@/lib/utils'
import { extractOTPCode } from '@/lib/otp'
import { classifyAttachment } from '@/lib/attachments'
import { printEmail } from '@/lib/print'
import {
  parseListUnsubscribe, parsePlainTextLinks, sanitizeAndProcessEmailHTML,
  type ExtractedLink,
} from '@/lib/links'
import { AttachmentPreviewPanel } from '@/components/AttachmentPreviewPanel'
import { LinkPreviewDialog } from '@/components/LinkPreviewDialog'
import {
  addBlockedSender, downloadAttachment, downloadEmailEML, unsubscribeEmail,
} from '@/api/client'
import type { Attachment, Email } from '@/types'

interface Props {
  email: Email | null
  mailboxAddress: string
  canManagePrivacy?: boolean
  onDelete: (id: string) => void
  onRestore?: (email: Email) => void
  onClose: () => void
  onReply?: (email: Email) => void
  onForward?: (email: Email) => void
  onToggleStar?: (email: Email) => void
  onToggleArchive?: (email: Email) => void
  onToggleRead?: (email: Email) => void
  onAddTag?: (email: Email, tag: string) => void
  onRemoveTag?: (email: Email, tag: string) => void
  threadEmails?: Email[]
  onSelectThreadMessage?: (email: Email) => void
  blockRemoteImages?: boolean
  onCopyAddress?: () => void
  onCompose?: () => void
  onQuickAlias?: () => void
}

type Tab = 'html' | 'text' | 'headers'

function extractDomain(from: string | null | undefined): string | null {
  if (!from) return null
  const match = from.match(/@([\w.-]+)/)
  return match ? match[1] : null
}

function extractSenderEmail(from: string | null | undefined): string {
  if (!from) return ''
  const m = from.match(/<([^>]+)>/)
  return (m ? m[1] : from).trim().toLowerCase()
}

/** Extracts SPF / DKIM / DMARC summary from Authentication-Results or Received-SPF headers. */
function extractAuthStatus(headers: Record<string, string> | undefined): { label: string; pass: boolean } | null {
  if (!headers) return null
  const authRes = headers['Authentication-Results'] ?? headers['authentication-results'] ?? ''
  const spfRes = headers['Received-SPF'] ?? headers['received-spf'] ?? ''
  const combined = `${authRes} ${spfRes}`.toLowerCase()
  if (!combined.trim()) return null
  if (combined.includes('dmarc=pass') || combined.includes('dkim=pass') || combined.includes('spf=pass')) {
    return { label: 'Verified (SPF/DKIM)', pass: true }
  }
  if (combined.includes('fail') || combined.includes('softfail')) {
    return { label: 'Auth warning', pass: false }
  }
  return null
}

function hasExternalMedia(html: string): boolean {
  return /https?:\/\/|src=["']\/\//i.test(html)
}

const EMPTY_HTML_PLACEHOLDER =
  '<html><body style="font-family:system-ui,sans-serif;color:#64748b;padding:32px 24px;background:#fff;font-size:14px;line-height:1.6">No HTML content for this email.</body></html>'

export function EmailDetail({
  email,
  mailboxAddress,
  canManagePrivacy = false,
  onDelete,
  onRestore,
  onClose,
  onReply,
  onForward,
  onToggleStar,
  onToggleArchive,
  onToggleRead,
  onAddTag,
  onRemoveTag,
  threadEmails,
  onSelectThreadMessage,
  blockRemoteImages,
  onCopyAddress,
  onCompose,
  onQuickAlias,
}: Props) {
  const [tab, setTab] = useState<Tab>('html')
  const [allowImagesOnceForId, setAllowImagesOnceForId] = useState<string | null>(null)
  const [otpCopied, setOtpCopied] = useState(false)
  const [previewLink, setPreviewLink] = useState<ExtractedLink | null>(null)
  const [showLinksDrawer, setShowLinksDrawer] = useState(false)
  const [unsubBusy, setUnsubBusy] = useState(false)
  const [unsubscribedForId, setUnsubscribedForId] = useState<string | null>(null)
  const [blockingSender, setBlockingSender] = useState(false)
  const [showTagInput, setShowTagInput] = useState(false)
  const [tagInput, setTagInput] = useState('')
  const [previewAtt, setPreviewAtt] = useState<Attachment | null>(null)

  useEffect(() => {
    setShowLinksDrawer(false)
    setPreviewLink(null)
    setShowTagInput(false)
    setTagInput('')
    setPreviewAtt(null)
  }, [email?.id])

  const effectiveBlockRemote = Boolean(blockRemoteImages) && (email ? allowImagesOnceForId !== email.id : false)

  const otpCode = useMemo(() => (email ? extractOTPCode(email) : null), [email])
  const authBadge = useMemo(() => (email ? extractAuthStatus(email.headers) : null), [email])
  const unsubMeta = useMemo(() => (email ? parseListUnsubscribe(email.headers) : { oneClickPost: false }), [email])
  const processedHTML = useMemo(() => {
    if (!email) return null
    return sanitizeAndProcessEmailHTML(
      email.bodyHtml || EMPTY_HTML_PLACEHOLDER,
      email,
      mailboxAddress,
      effectiveBlockRemote,
    )
  }, [email, mailboxAddress, effectiveBlockRemote])

  const plainChunks = useMemo(
    () => (email?.bodyText ? parsePlainTextLinks(email.bodyText) : []),
    [email?.bodyText],
  )

  const allLinks = useMemo(() => {
    const htmlLinks = processedHTML?.links ?? []
    if (htmlLinks.length > 0) return htmlLinks
    return plainChunks
      .filter((c): c is { type: 'link'; link: ExtractedLink } => c.type === 'link')
      .map(c => c.link)
  }, [processedHTML, plainChunks])

  const totalStripped = useMemo(() => {
    const htmlCount = processedHTML?.totalStripped ?? 0
    if (htmlCount > 0) return htmlCount
    return allLinks.reduce((sum, l) => sum + l.stripped.length, 0)
  }, [processedHTML, allLinks])

  if (!email) {
    return (
      <div className="flex-1 flex flex-col items-center justify-center text-center p-6 sm:p-10 select-none bg-mesh overflow-y-auto scroll-pane">
        <div className="w-full max-w-md rounded-2xl border border-border bg-surface-1/80 backdrop-blur-md p-6 sm:p-8 shadow-xl">
          <div className="size-14 rounded-2xl bg-gradient-to-br from-emerald-500/20 to-teal-500/10 border border-emerald-500/25 mx-auto flex items-center justify-center mb-4 shadow-sm">
            <Mail className="size-6 text-emerald-400" />
          </div>
          <h2 className="text-base font-semibold text-primary mb-1.5">No email selected</h2>
          <p className="text-xs text-muted max-w-[260px] mx-auto leading-relaxed text-balance mb-5">
            Select a message from the list to read it here, or share your active alias below.
          </p>

          {mailboxAddress && (
            <div className="flex items-center gap-2 rounded-xl border border-border bg-surface-0/90 px-3 py-2 mb-4">
              <span className="font-mono text-xs text-secondary truncate flex-1 text-left select-all">
                {mailboxAddress}
              </span>
              {onCopyAddress && (
                <button
                  type="button"
                  onClick={onCopyAddress}
                  className="inline-flex items-center gap-1 px-2.5 py-1 rounded-lg bg-emerald-600/15 hover:bg-emerald-600/25 text-emerald-500 dark:text-emerald-400 text-[11px] font-semibold transition-colors shrink-0"
                >
                  <Copy className="size-3" /> Copy
                </button>
              )}
            </div>
          )}

          {(onQuickAlias || onCompose) && (
            <div className="flex flex-wrap items-center justify-center gap-2 mb-4">
              {onQuickAlias && (
                <button
                  type="button"
                  onClick={onQuickAlias}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl border border-border bg-surface-0 hover:bg-surface-2 text-xs font-medium text-secondary hover:text-primary transition-colors"
                >
                  <Sparkles className="size-3.5 text-emerald-400" />
                  Quick Alias
                </button>
              )}
              {onCompose && (
                <button
                  type="button"
                  onClick={onCompose}
                  className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold transition-colors shadow-sm"
                >
                  <PenSquare className="size-3.5" />
                  Compose
                </button>
              )}
            </div>
          )}

          <div className="hidden sm:flex items-center justify-center gap-4 pt-3 border-t border-border-subtle text-[10px] text-muted">
            <span><kbd className="px-1.5 py-0.5 rounded bg-surface-2 border border-border font-mono">⌘K</kbd> Search</span>
            <span><kbd className="px-1.5 py-0.5 rounded bg-surface-2 border border-border font-mono">⌘P</kbd> Commands</span>
          </div>
        </div>
      </div>
    )
  }

  const showBlockedBanner =
    effectiveBlockRemote && Boolean(email.bodyHtml) && hasExternalMedia(email.bodyHtml)

  const handleBlockSender = async () => {
    const sender = extractSenderEmail(email.from)
    if (!sender) return
    setBlockingSender(true)
    try {
      await addBlockedSender({ pattern: sender })
      toast.success(`Blocked ${sender}`)
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to block sender')
    } finally {
      setBlockingSender(false)
    }
  }

  const handleUnsubscribe = async () => {
    if (!canManagePrivacy && unsubMeta.httpUrl) {
      let host = ''
      try { host = new URL(unsubMeta.httpUrl).hostname } catch { /* ignore */ }
      setPreviewLink({
        id: 'unsub',
        text: 'Unsubscribe link',
        originalHref: unsubMeta.httpUrl,
        cleanHref: unsubMeta.httpUrl,
        actualHost: host,
        visibleHost: host || null,
        mismatch: false,
        stripped: [],
      })
      return
    }

    setUnsubBusy(true)
    try {
      const res = await unsubscribeEmail(mailboxAddress, email.id)
      if (res.method === 'open_url' && res.url) {
        let host = ''
        try { host = new URL(res.url).hostname } catch { /* ignore */ }
        setPreviewLink({
          id: 'unsub-open',
          text: 'Unsubscribe link',
          originalHref: res.url,
          cleanHref: res.url,
          actualHost: host,
          visibleHost: host || null,
          mismatch: false,
          stripped: [],
        })
      } else {
        setUnsubscribedForId(email.id)
        toast.success(
          res.method === 'one_click_post'
            ? 'Unsubscribed via RFC 8058 One-Click POST'
            : `Unsubscribe email sent to ${res.target}`,
        )
      }
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Unsubscribe failed')
    } finally {
      setUnsubBusy(false)
    }
  }

  const handleDelete = () => {
    onDelete(email.id)
  }

  const handleSubmitTag = (e: React.FormEvent) => {
    e.preventDefault()
    const clean = tagInput.trim()
    if (!clean || !onAddTag) return
    onAddTag(email, clean)
    setTagInput('')
    setShowTagInput(false)
  }

  const handleCopyOTP = () => {
    if (!otpCode) return
    navigator.clipboard.writeText(otpCode).then(() => {
      setOtpCopied(true)
      setTimeout(() => setOtpCopied(false), 1800)
      toast.success(`Code ${otpCode} copied`)
    })
  }

  const handleDownloadAttachment = async (attachmentId: string, filename: string) => {
    try {
      await downloadAttachment(mailboxAddress, email.id, attachmentId, filename)
    } catch {
      toast.error('Failed to download attachment')
    }
  }

  const handleDownloadEML = () => {
    try {
      downloadEmailEML(email)
      toast.success('Downloaded as .eml')
    } catch {
      toast.error('Failed to generate .eml file')
    }
  }

  const visibleAttachments = (email.attachments ?? []).filter(a => !a.isInline)
  const senderDomain = extractDomain(email.from)
  const ccHeader = email.headers?.['Cc'] ?? email.headers?.['cc'] ?? ''
  const bccHeader = email.headers?.['Bcc'] ?? email.headers?.['bcc'] ?? ''

  return (
    <motion.div
      key={email.id}
      initial={{ opacity: 0, y: 6 }}
      animate={{ opacity: 1, y: 0 }}
      transition={{ duration: 0.18, ease: 'easeOut' }}
      className="flex flex-col flex-1 min-h-0 overflow-hidden"
    >
      {/* ── Header ───────────────────────────────────────────── */}
      <div className="shrink-0 border-b border-border bg-surface-1/50 backdrop-blur-sm px-4 sm:px-6 pt-3.5 pb-3.5">
        {/* Action bar above subject so narrow mobile & tablet widths never crush title or buttons */}
        <div className="flex flex-wrap items-center justify-between gap-2 mb-3">
          <button
            type="button"
            onClick={onClose}
            className="inline-flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 transition-colors -ml-1.5 touch-target"
            title="Back to inbox"
            aria-label="Back to inbox"
          >
            <ArrowLeft className="size-3.5" />
            <span className="md:hidden">Back</span>
          </button>

          <div className="flex flex-wrap items-center justify-end gap-1 ml-auto flex-1 min-w-0">
            {otpCode && (
              <button
                type="button"
                onClick={handleCopyOTP}
                className="shrink-0 flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-emerald-600/15 border border-emerald-500/30 text-emerald-500 dark:text-emerald-400 hover:bg-emerald-600/25 text-xs font-mono font-semibold transition-colors mr-1"
                title="Copy detected verification code"
              >
                {otpCopied ? <Check className="size-3" /> : <KeyRound className="size-3" />}
                <span>{otpCode}</span>
                <Copy className="size-2.5 opacity-75" />
              </button>
            )}

            {onReply && (
              <button
                type="button"
                onClick={() => onReply(email)}
                className="shrink-0 icon-btn size-8"
                title="Reply from alias"
                aria-label="Reply from alias"
              >
                <Reply className="size-3.5" />
              </button>
            )}

            {onForward && (
              <button
                type="button"
                onClick={() => onForward(email)}
                className="shrink-0 icon-btn size-8"
                title="Forward email"
                aria-label="Forward email"
              >
                <Forward className="size-3.5" />
              </button>
            )}

            {onToggleStar && (
              <button
                type="button"
                onClick={() => onToggleStar(email)}
                className={cn(
                  'shrink-0 icon-btn size-8',
                  email.isStarred && 'text-amber-400',
                )}
                title={email.isStarred ? 'Unstar' : 'Star'}
                aria-label={email.isStarred ? 'Unstar' : 'Star'}
              >
                <Star className={cn('size-3.5', email.isStarred && 'fill-amber-400')} />
              </button>
            )}

            {onToggleRead && (
              <button
                type="button"
                onClick={() => onToggleRead(email)}
                className="shrink-0 icon-btn size-8"
                title={email.isRead ? 'Mark as unread' : 'Mark as read'}
                aria-label={email.isRead ? 'Mark as unread' : 'Mark as read'}
              >
                {email.isRead ? <Mail className="size-3.5" /> : <MailOpen className="size-3.5" />}
              </button>
            )}

            {onToggleArchive && (
              <button
                type="button"
                onClick={() => onToggleArchive(email)}
                className={cn(
                  'shrink-0 icon-btn size-8',
                  email.isArchived && 'text-emerald-400',
                )}
                title={email.isArchived ? 'Restore to Inbox' : 'Archive'}
                aria-label={email.isArchived ? 'Restore to Inbox' : 'Archive'}
              >
                {email.isArchived ? <ArchiveRestore className="size-3.5" /> : <Archive className="size-3.5" />}
              </button>
            )}

            <button
              type="button"
              onClick={() => printEmail(email, mailboxAddress, effectiveBlockRemote)}
              className="shrink-0 icon-btn size-8 no-print"
              title="Print / Save as PDF"
              aria-label="Print or save email as PDF"
            >
              <Printer className="size-3.5" />
            </button>

            <button
              type="button"
              onClick={handleDownloadEML}
              className="shrink-0 icon-btn size-8 no-print"
              title="Download as .eml"
              aria-label="Download as .eml"
            >
              <Download className="size-3.5" />
            </button>

            {email.isTrashed && onRestore && (
              <button
                type="button"
                onClick={() => onRestore(email)}
                className="shrink-0 icon-btn size-8 text-emerald-400 hover:bg-emerald-500/15"
                title="Restore from Trash"
                aria-label="Restore from Trash"
              >
                <RotateCcw className="size-3.5" />
              </button>
            )}

            <button
              type="button"
              onClick={handleDelete}
              className="shrink-0 icon-btn size-8 hover:text-red-400 hover:bg-red-950/30"
              title={email.isTrashed ? 'Delete forever' : 'Move to Trash'}
              aria-label={email.isTrashed ? 'Delete forever' : 'Move to Trash'}
            >
              <Trash2 className="size-3.5" />
            </button>
          </div>
        </div>

        <h2 className="text-base sm:text-[17px] font-semibold text-primary leading-snug break-words mb-3">
          {email.subject || <span className="text-muted italic">(no subject)</span>}
        </h2>

        {/* Metadata grid */}
        <div className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-[11px]">
          <MetaLabel icon={<Mail className="size-3" />}>From</MetaLabel>
          <div className="flex items-center gap-1.5 min-w-0 flex-wrap">
            <span className="text-secondary truncate" title={email.from ?? undefined}>{email.from}</span>
            {email.isSent ? (
              <span className="badge-green shrink-0">Sent</span>
            ) : (
              senderDomain && (
                <span className="badge-green shrink-0 flex items-center gap-0.5">
                  <ShieldCheck className="size-2.5" />
                  {senderDomain}
                </span>
              )
            )}
            {authBadge && (
              <span className={cn('shrink-0 flex items-center gap-0.5', authBadge.pass ? 'badge-green' : 'badge-amber')}>
                {authBadge.pass ? <ShieldCheck className="size-2.5" /> : <ShieldAlert className="size-2.5" />}
                {authBadge.label}
              </span>
            )}
            {!email.isSent && canManagePrivacy && email.from && (
              <button
                type="button"
                disabled={blockingSender}
                onClick={() => void handleBlockSender()}
                title="Block future emails from this sender"
                className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded border border-border text-[10px] text-muted hover:text-red-400 hover:border-red-500/30 transition-colors"
              >
                <Ban className="size-2.5" /> Block
              </button>
            )}
            {!email.isSent && (unsubMeta.httpUrl || unsubMeta.mailto) && (
              <button
                type="button"
                disabled={unsubBusy || unsubscribedForId === email.id}
                onClick={() => void handleUnsubscribe()}
                title={unsubMeta.oneClickPost ? 'One-click unsubscribe (RFC 8058)' : 'Unsubscribe from mailing list'}
                className={cn(
                  'inline-flex items-center gap-1 px-1.5 py-0.5 rounded border text-[10px] font-medium transition-colors',
                  unsubscribedForId === email.id
                    ? 'border-emerald-500/30 bg-emerald-500/15 text-emerald-400'
                    : 'border-border text-secondary hover:text-primary hover:bg-surface-2',
                )}
              >
                <BellOff className="size-2.5" />
                {unsubscribedForId === email.id
                  ? 'Unsubscribed'
                  : unsubBusy
                    ? 'Unsubscribing…'
                    : 'Unsubscribe'}
              </button>
            )}
          </div>

          <MetaLabel icon={<Mail className="size-3" />}>To</MetaLabel>
          <span className="text-secondary truncate font-mono text-[10px]" title={email.to ?? undefined}>{email.to}</span>

          {ccHeader && (
            <>
              <MetaLabel icon={<Mail className="size-3" />}>Cc</MetaLabel>
              <span className="text-secondary truncate font-mono text-[10px]" title={ccHeader}>{ccHeader}</span>
            </>
          )}

          {email.isSent && bccHeader && (
            <>
              <MetaLabel icon={<Mail className="size-3" />}>Bcc</MetaLabel>
              <span className="text-secondary truncate font-mono text-[10px]" title={bccHeader}>{bccHeader}</span>
            </>
          )}

          <MetaLabel icon={<Clock className="size-3" />}>Date</MetaLabel>
          <div className="flex items-center gap-2 flex-wrap">
            <span className="text-secondary">
              {new Date(email.receivedAt).toLocaleString(undefined, {
                dateStyle: 'medium', timeStyle: 'short',
              })}
            </span>
            {email.autoDeleteAt && (
              <span className="badge-amber text-[10px]">
                Auto-deletes {new Date(email.autoDeleteAt).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })}
              </span>
            )}
          </div>

          <MetaLabel icon={<FileText className="size-3" />}>Size</MetaLabel>
          <span className="text-muted">{formatBytes(email.size)}</span>

          {(onAddTag || (email.tags?.length ?? 0) > 0) && (
            <>
              <MetaLabel icon={<Tag className="size-3" />}>Tags</MetaLabel>
              <div className="flex flex-wrap items-center gap-1">
                {(email.tags ?? []).map(tag => (
                  <span
                    key={tag}
                    className="inline-flex items-center gap-1 px-1.5 py-0.5 rounded bg-emerald-500/15 border border-emerald-500/30 text-[10px] font-medium text-emerald-400"
                  >
                    <span>{tag}</span>
                    {onRemoveTag && (
                      <button
                        type="button"
                        onClick={() => onRemoveTag(email, tag)}
                        aria-label={`Remove tag ${tag}`}
                        className="hover:text-red-300 transition-colors"
                      >
                        <X className="size-2.5" />
                      </button>
                    )}
                  </span>
                ))}
                {onAddTag && ['Receipts', 'Important'].filter(preset =>
                  !(email.tags ?? []).some(t => t.toLowerCase() === preset.toLowerCase()),
                ).map(preset => (
                  <button
                    key={preset}
                    type="button"
                    onClick={() => onAddTag(email, preset)}
                    className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded border border-dashed border-border text-[10px] text-muted hover:text-primary hover:border-border-strong transition-colors"
                  >
                    <Plus className="size-2.5" /> {preset}
                  </button>
                ))}
                {onAddTag && (
                  showTagInput ? (
                    <form onSubmit={handleSubmitTag} className="inline-flex items-center gap-1">
                      <input
                        value={tagInput}
                        onChange={e => setTagInput(e.target.value)}
                        placeholder="Tag…"
                        aria-label="Custom tag name"
                        autoFocus
                        className="w-24 px-1.5 py-0.5 rounded border border-border bg-surface-0 text-[10px] text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                      />
                      <button
                        type="submit"
                        className="px-1.5 py-0.5 rounded bg-emerald-600 text-white text-[10px] font-medium"
                      >
                        Add
                      </button>
                      <button
                        type="button"
                        onClick={() => { setShowTagInput(false); setTagInput('') }}
                        className="text-muted hover:text-primary"
                        aria-label="Cancel custom tag"
                      >
                        <X className="size-3" />
                      </button>
                    </form>
                  ) : (
                    <button
                      type="button"
                      onClick={() => setShowTagInput(true)}
                      className="inline-flex items-center gap-0.5 px-1.5 py-0.5 rounded border border-border text-[10px] text-muted hover:text-primary hover:bg-surface-2 transition-colors"
                    >
                      <Plus className="size-2.5" /> Tag
                    </button>
                  )
                )}
              </div>
            </>
          )}
        </div>
      </div>

      {/* ── Conversation Thread Timeline ────────────────────────── */}
      {threadEmails && threadEmails.length > 1 && onSelectThreadMessage && (
        <div className="shrink-0 px-5 py-2 border-b border-border bg-surface-1/30">
          <p className="text-[10px] font-semibold uppercase tracking-wider text-muted flex items-center gap-1.5 mb-1.5">
            <MessageSquare className="size-3 text-emerald-400" />
            Conversation ({threadEmails.length} messages)
          </p>
          <div className="flex flex-col gap-1 max-h-36 overflow-y-auto pr-1">
            {threadEmails.map((msg, idx) => {
              const active = msg.id === email.id
              const sender = extractDisplayName(msg.from) || msg.from
              return (
                <button
                  key={msg.id}
                  type="button"
                  onClick={() => onSelectThreadMessage(msg)}
                  className={cn(
                    'w-full flex items-center gap-2 px-2.5 py-1.5 rounded-lg border text-left transition-colors text-[11px]',
                    active
                      ? 'border-emerald-500/40 bg-emerald-500/10 text-primary font-medium'
                      : 'border-border-subtle bg-surface-0/70 hover:bg-surface-2 text-secondary',
                  )}
                >
                  <span className="text-[10px] font-mono text-muted w-4 shrink-0">#{idx + 1}</span>
                  {!msg.isRead && <span className="size-1.5 rounded-full bg-emerald-400 shrink-0" />}
                  <span className="truncate font-medium max-w-[140px] shrink-0">{sender}</span>
                  {msg.isSent && (
                    <span className="text-[9px] font-semibold px-1 py-px rounded bg-emerald-500/12 text-emerald-400 shrink-0">
                      Sent
                    </span>
                  )}
                  <span className="truncate text-muted flex-1">
                    {msg.bodyText?.trim().slice(0, 80) || msg.subject || '(no preview)'}
                  </span>
                  <span className="text-[10px] text-muted font-mono tabular-nums shrink-0">
                    {formatRelativeTime(msg.receivedAt)}
                  </span>
                </button>
              )
            })}
          </div>
        </div>
      )}

      {/* ── Deceptive link warning banner ────────────────────── */}
      {processedHTML && processedHTML.mismatchCount > 0 && (
        <div className="shrink-0 flex items-center justify-between gap-2 px-5 py-2 border-b border-red-500/25 bg-red-500/10 text-xs text-red-300">
          <span className="flex items-center gap-1.5">
            <AlertTriangle className="size-3.5 text-red-400 shrink-0" />
            Blocked {processedHTML.mismatchCount} deceptive link{processedHTML.mismatchCount !== 1 ? 's' : ''} whose displayed domain differs from its real destination.
          </span>
          <button
            type="button"
            onClick={() => setShowLinksDrawer(true)}
            className="inline-flex items-center gap-1 px-2 py-1 rounded border border-red-500/30 hover:bg-red-500/20 text-[11px] font-medium shrink-0 transition-colors"
          >
            Inspect links
          </button>
        </div>
      )}

      {/* ── Remote images blocked banner ─────────────────────── */}
      {showBlockedBanner && tab === 'html' && (
        <div className="shrink-0 flex items-center justify-between gap-2 px-5 py-2 border-b border-border bg-amber-500/10 text-xs text-amber-300">
          <span>Remote images and tracking pixels were blocked for privacy.</span>
          <button
            onClick={() => setAllowImagesOnceForId(email.id)}
            className="inline-flex items-center gap-1 px-2 py-1 rounded border border-amber-500/30 hover:bg-amber-500/20 text-[11px] font-medium transition-colors"
          >
            <Eye className="size-3" /> Load images
          </button>
        </div>
      )}

      {/* ── Attachments ──────────────────────────────────────── */}
      {visibleAttachments.length > 0 && (
        <div className="shrink-0 border-b border-border bg-surface-1/30 px-5 py-2.5 no-print">
          <div className="flex items-center gap-1.5 text-[10px] font-semibold text-muted uppercase tracking-widest mb-2">
            <Paperclip className="size-3" />
            <span>{visibleAttachments.length} attachment{visibleAttachments.length !== 1 ? 's' : ''}</span>
          </div>
          <div className="flex flex-wrap gap-1.5">
            {visibleAttachments.map((att) => {
              const canPreview = classifyAttachment(att) !== 'unsupported'
              const isPreviewing = previewAtt?.id === att.id
              if (!canPreview) {
                return (
                  <button
                    key={att.id}
                    type="button"
                    onClick={() => handleDownloadAttachment(att.id, att.filename)}
                    title={`Download ${att.filename} (${formatBytes(att.size)})`}
                    className={cn(
                      'flex items-center gap-2 px-2.5 py-1.5 rounded-lg border transition-all duration-150',
                      'border-border bg-surface-2 hover:bg-surface-3 hover:border-emerald-700/40',
                      'text-[11px] text-secondary hover:text-primary',
                      'focus-visible:ring-1 focus-visible:ring-emerald-600/40',
                    )}
                  >
                    <AttachmentIcon contentType={att.contentType} filename={att.filename} />
                    <span className="max-w-[140px] truncate">{att.filename}</span>
                    <span className="text-muted font-mono text-[10px]">{formatBytes(att.size)}</span>
                    <Download className="size-2.5 text-muted ml-0.5" />
                  </button>
                )
              }
              return (
                <div
                  key={att.id}
                  className={cn(
                    'flex items-center rounded-lg border transition-all duration-150 overflow-hidden',
                    isPreviewing
                      ? 'border-emerald-500/50 bg-emerald-500/15 text-primary'
                      : 'border-border bg-surface-2 hover:border-emerald-700/40 text-secondary',
                  )}
                >
                  <button
                    type="button"
                    onClick={() => setPreviewAtt(cur => (cur?.id === att.id ? null : att))}
                    title={isPreviewing ? `Hide preview (${att.filename})` : `Preview ${att.filename} (${formatBytes(att.size)})`}
                    className="flex items-center gap-1.5 pl-2.5 pr-2 py-1.5 text-[11px] hover:text-primary transition-colors"
                  >
                    <AttachmentIcon contentType={att.contentType} filename={att.filename} />
                    <span className="max-w-[140px] truncate">{att.filename}</span>
                    <span className="text-muted font-mono text-[10px]">{formatBytes(att.size)}</span>
                    <Eye className={cn('size-2.5 ml-0.5', isPreviewing ? 'text-emerald-400' : 'text-muted')} />
                  </button>
                  <button
                    type="button"
                    onClick={() => handleDownloadAttachment(att.id, att.filename)}
                    title={`Download ${att.filename}`}
                    aria-label={`Download ${att.filename}`}
                    className="px-2 py-1.5 border-l border-border-subtle text-muted hover:text-primary hover:bg-surface-3 transition-colors"
                  >
                    <Download className="size-2.5" />
                  </button>
                </div>
              )
            })}
          </div>
        </div>
      )}

      {/* ── Inline Attachment Preview ─────────────────────────── */}
      {previewAtt && (
        <AttachmentPreviewPanel
          attachment={previewAtt}
          mailboxAddress={mailboxAddress}
          emailId={email.id}
          onClose={() => setPreviewAtt(null)}
        />
      )}

      {/* ── View tabs ────────────────────────────────────────── */}
      <div className="shrink-0 flex items-center border-b border-border bg-surface-1/50 pr-3 no-print">
        <ViewTab active={tab === 'html'} icon={<Code2 className="size-3" />} onClick={() => setTab('html')}>
          HTML
        </ViewTab>
        <ViewTab active={tab === 'text'} icon={<AlignLeft className="size-3" />} onClick={() => setTab('text')}>
          Plain text
        </ViewTab>
        <ViewTab active={tab === 'headers'} icon={<List className="size-3" />} onClick={() => setTab('headers')}>
          Headers
        </ViewTab>

        <div className="ml-auto flex items-center gap-2">
          {totalStripped > 0 && (
            <span
              title="Tracking parameters removed automatically (utm_*, fbclid, gclid, etc.)"
              className="hidden sm:inline-flex items-center gap-1 text-[10px] font-medium px-2 py-0.5 rounded bg-emerald-500/10 text-emerald-400 border border-emerald-500/20"
            >
              <ShieldCheck className="size-2.5" />
              {totalStripped} tracker{totalStripped !== 1 ? 's' : ''} stripped
            </span>
          )}
          {allLinks.length > 0 && (
            <button
              type="button"
              onClick={() => setShowLinksDrawer(v => !v)}
              aria-expanded={showLinksDrawer}
              className={cn(
                'inline-flex items-center gap-1 px-2 py-1 rounded border text-[10px] font-medium transition-colors',
                showLinksDrawer
                  ? 'border-emerald-500/40 bg-emerald-500/15 text-emerald-300'
                  : 'border-border text-secondary hover:text-primary hover:bg-surface-2',
              )}
            >
              <Link2 className="size-3" />
              Links ({allLinks.length})
            </button>
          )}
        </div>
      </div>

      {/* ── Link Safety & Preview Drawer ─────────────────────── */}
      {showLinksDrawer && allLinks.length > 0 && (
        <div className="shrink-0 max-h-48 overflow-y-auto scroll-pane border-b border-border bg-surface-1/60 px-4 sm:px-6 py-2.5 space-y-1.5">
          {allLinks.map(link => (
            <div
              key={link.id}
              className={cn(
                'flex items-center justify-between gap-2 px-2.5 py-1.5 rounded-lg border text-[11px]',
                link.mismatch
                  ? 'border-red-500/30 bg-red-500/10'
                  : 'border-border bg-surface-0',
              )}
            >
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-1.5">
                  {link.mismatch && <AlertTriangle className="size-3 text-red-400 shrink-0" />}
                  <span className="font-mono font-semibold text-primary truncate">{link.actualHost}</span>
                  {link.mismatch && (
                    <span className="text-[10px] text-red-300 truncate">
                      (shown as {link.visibleHost})
                    </span>
                  )}
                  {link.stripped.length > 0 && (
                    <span className="text-[9px] text-emerald-400 shrink-0">
                      -{link.stripped.length} param{link.stripped.length !== 1 ? 's' : ''}
                    </span>
                  )}
                </div>
                <p className="text-[10px] font-mono text-muted truncate">{link.cleanHref}</p>
              </div>
              <button
                type="button"
                onClick={() => setPreviewLink(link)}
                className="inline-flex items-center gap-1 px-2 py-1 rounded border border-border text-[10px] font-medium text-secondary hover:text-primary hover:bg-surface-2 shrink-0"
              >
                <ExternalLink className="size-2.5" /> Preview
              </button>
            </div>
          ))}
        </div>
      )}

      {/* ── Body ─────────────────────────────────────────────── */}
      <div className="flex-1 min-h-0 overflow-hidden">
        {tab === 'html' && processedHTML && (
          <iframe
            key={`${email.id}-html-${effectiveBlockRemote ? 'blocked' : 'open'}`}
            srcDoc={processedHTML.html}
            sandbox="allow-popups allow-popups-to-escape-sandbox"
            className="w-full h-full border-0 bg-white"
            title="Email HTML content"
          />
        )}

        {tab === 'text' && (
          <div className="h-full overflow-y-auto scroll-pane p-4 sm:p-6">
            {email.bodyText ? (
              <pre className="font-mono text-[12px] sm:text-[12.5px] text-secondary whitespace-pre-wrap leading-relaxed break-words">
                {plainChunks.map((part, idx) =>
                  part.type === 'text' ? (
                    <span key={idx}>{part.value}</span>
                  ) : (
                    <button
                      key={part.link.id}
                      type="button"
                      onClick={() => setPreviewLink(part.link)}
                      className="text-emerald-400 hover:underline break-all text-left inline"
                      title={`Preview destination: ${part.link.actualHost}`}
                    >
                      {part.link.cleanHref}
                    </button>
                  ),
                )}
              </pre>
            ) : (
              <p className="text-[11px] text-muted italic">No plain text content for this email.</p>
            )}
          </div>
        )}

        {tab === 'headers' && (
          <div className="h-full overflow-y-auto p-5">
            {Object.entries(email.headers).length > 0 ? (
              <div className="space-y-1.5">
                {Object.entries(email.headers).map(([k, v]) => (
                  <div key={k} className="grid grid-cols-[150px_1fr] gap-3 text-[11px] py-1 border-b border-border-subtle">
                    <span className="font-mono text-emerald-400 font-medium truncate self-start pt-px" title={k}>{k}</span>
                    <span className="font-mono text-secondary break-all leading-relaxed">{v}</span>
                  </div>
                ))}
              </div>
            ) : (
              <p className="text-[11px] text-muted italic">No headers captured for this email.</p>
            )}
          </div>
        )}
      </div>

      <LinkPreviewDialog link={previewLink} onClose={() => setPreviewLink(null)} />
    </motion.div>
  )
}

function MetaLabel({ icon, children }: { icon: React.ReactNode; children: React.ReactNode }) {
  return (
    <span className="flex items-center gap-1 text-muted font-medium self-start pt-px shrink-0">
      {icon}
      {children}
    </span>
  )
}

function ViewTab({
  active, icon, onClick, children,
}: {
  active: boolean
  icon: React.ReactNode
  onClick: () => void
  children: React.ReactNode
}) {
  return (
    <button
      onClick={onClick}
      className={cn(
        'flex items-center gap-1.5 px-3.5 py-2 text-[11px] font-semibold tracking-wide transition-all duration-150',
        'border-b-2',
        active
          ? 'border-emerald-500 text-emerald-400 bg-emerald-950/20'
          : 'border-transparent text-muted hover:text-secondary hover:bg-surface-2/50',
      )}
    >
      {icon}
      {children}
    </button>
  )
}

function AttachmentIcon({ contentType, filename = '' }: { contentType: string; filename?: string }) {
  const kind = classifyAttachment({ contentType, filename })
  if (kind === 'image') return <Image className="size-3 text-blue-400 shrink-0" />
  if (kind === 'ics') return <Calendar className="size-3 text-emerald-400 shrink-0" />
  if (kind === 'json') return <FileCode className="size-3 text-amber-400 shrink-0" />
  if (kind === 'pdf' || kind === 'text') return <FileText className="size-3 text-muted shrink-0" />
  const ct = contentType.toLowerCase()
  if (ct.includes('zip') || ct.includes('tar') || ct.includes('gz')) return <Archive className="size-3 text-amber-400 shrink-0" />
  return <File className="size-3 text-muted shrink-0" />
}
