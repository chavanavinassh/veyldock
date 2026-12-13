import { useCallback, useEffect, useId, useMemo, useRef, useState } from 'react'
import {
  Send, X, AlertCircle, Paperclip, Bold, Italic, Underline,
  List, Quote, Code2, Link2, Trash2, Upload, FileSignature, Check,
} from 'lucide-react'
import { toast } from 'sonner'
import {
  createDraft, deleteDraft, listContacts, sendEmail, updateDraft,
} from '@/api/client'
import { RecipientField } from '@/components/RecipientField'
import {
  buildComposeBodyWithSignature, deleteLocalDraft, extractBareAddress,
  htmlToPlainText, parseEmailAddressTokens, plainTextToHTML,
  readFileAsBase64, sanitizeComposerHTML, saveLocalDraft,
} from '@/lib/compose'
import { getAliasDisplayLabel } from '@/lib/inbox'
import { cn, formatBytes } from '@/lib/utils'
import type { MailboxTab } from '@/hooks/useMailboxTabs'
import type { ContactSuggestion, Draft, DraftAttachment, Email } from '@/types'

export type ComposeMode = 'compose' | 'reply' | 'forward'

interface Props {
  open: boolean
  mode: ComposeMode
  tabs: MailboxTab[]
  defaultFromAddress: string
  referenceEmail?: Email | null
  initialDraft?: Draft | null
  outboundEnabled: boolean
  isSignedInAccount?: boolean
  localContacts?: ContactSuggestion[]
  maxAttachmentSizeMB?: number
  maxTotalAttachmentMB?: number
  onOpenSettings: () => void
  onClose: () => void
  onSent?: (sentEmail?: Email) => void
  onDraftSaved?: (draft: Draft) => void
  onDraftDeleted?: (draftId: string) => void
}

function buildInitialSubject(mode: ComposeMode, email?: Email | null): string {
  const subj = (email?.subject ?? '').trim()
  if (mode === 'reply') {
    if (!subj) return 'Re: (no subject)'
    return /^re:/i.test(subj) ? subj : `Re: ${subj}`
  }
  if (mode === 'forward') {
    if (!subj) return 'Fwd: (no subject)'
    return /^fwd?:/i.test(subj) ? subj : `Fwd: ${subj}`
  }
  return ''
}

function buildQuotedSuffix(mode: ComposeMode, email?: Email | null): string {
  if (!email || mode === 'compose') return ''
  const dateStr = new Date(email.receivedAt).toLocaleString()
  const rawBody = email.bodyText?.trim() || htmlToPlainText(email.bodyHtml ?? '') || '(no body)'
  if (mode === 'reply') {
    const quoted = rawBody
      .split('\n')
      .map(line => `> ${line}`)
      .join('\n')
    return `On ${dateStr}, ${email.from} wrote:\n${quoted}`
  }
  return `---------- Forwarded message ----------\nFrom: ${email.from}\nTo: ${email.to}\nDate: ${dateStr}\nSubject: ${email.subject || '(no subject)'}\n\n${rawBody}`
}

function extractAddress(raw: string | undefined): string {
  if (!raw) return ''
  return extractBareAddress(raw)
}

function mergeContacts(a: ContactSuggestion[], b: ContactSuggestion[]): ContactSuggestion[] {
  const map = new Map<string, ContactSuggestion>()
  for (const item of [...a, ...b]) {
    const key = item.email.trim().toLowerCase()
    if (!key) continue
    const prev = map.get(key)
    if (!prev) {
      map.set(key, { ...item, email: key })
    } else if (!prev.name && item.name) {
      map.set(key, { ...prev, name: item.name })
    }
  }
  return Array.from(map.values())
}

export function ComposeDialog({
  open,
  mode,
  tabs,
  defaultFromAddress,
  referenceEmail,
  initialDraft,
  outboundEnabled,
  isSignedInAccount = false,
  localContacts = [],
  maxAttachmentSizeMB = 25,
  maxTotalAttachmentMB = 50,
  onOpenSettings,
  onClose,
  onSent,
  onDraftSaved,
  onDraftDeleted,
}: Props) {
  const dialogRef = useRef<HTMLDialogElement>(null)
  const toInputRef = useRef<HTMLInputElement>(null)
  const fileInputRef = useRef<HTMLInputElement>(null)
  const editorRef = useRef<HTMLDivElement>(null)
  const titleId = useId()
  const fromId = useId()
  const subjId = useId()
  const bodyId = useId()
  const fileInputId = useId()

  const mailboxes = useMemo(
    () => tabs.map(t => t.mailbox).filter((m): m is NonNullable<typeof m> => m !== null),
    [tabs],
  )

  const [draftId, setDraftId] = useState<string>('')
  const [fromAddr, setFromAddr] = useState(defaultFromAddress)
  const [toList, setToList] = useState<string[]>([])
  const [ccList, setCcList] = useState<string[]>([])
  const [bccList, setBccList] = useState<string[]>([])
  const [pendingTo, setPendingTo] = useState('')
  const [pendingCc, setPendingCc] = useState('')
  const [pendingBcc, setPendingBcc] = useState('')
  const [showCc, setShowCc] = useState(false)
  const [showBcc, setShowBcc] = useState(false)
  const [subject, setSubject] = useState('')
  const [editorMode, setEditorMode] = useState<'rich' | 'plain'>('rich')
  const [bodyText, setBodyText] = useState('')
  const [bodyHtml, setBodyHtml] = useState('')
  const [attachments, setAttachments] = useState<DraftAttachment[]>([])
  const [includeAttachments, setIncludeAttachments] = useState(true)
  const [sending, setSending] = useState(false)
  const [discarding, setDiscarding] = useState(false)
  const [isDragging, setIsDragging] = useState(false)
  const [saveState, setSaveState] = useState<'idle' | 'saving' | 'saved' | 'error'>('idle')
  const [lastSavedTime, setLastSavedTime] = useState('')
  const [linkPromptOpen, setLinkPromptOpen] = useState(false)
  const [linkUrlInput, setLinkUrlInput] = useState('https://')
  const [serverContacts, setServerContacts] = useState<ContactSuggestion[]>([])
  const [contactQuery, setContactQuery] = useState('')

  const dirtyRef = useRef(false)
  const activeSigRef = useRef('')
  const dragDepthRef = useRef(0)

  const syncEditorDom = useCallback((html: string) => {
    if (editorRef.current) {
      editorRef.current.innerHTML = sanitizeComposerHTML(html) || '<p><br></p>'
    }
  }, [])

  // Initialize form state whenever opened with fresh compose / reply / forward / draft.
  useEffect(() => {
    if (!open) return
    dirtyRef.current = false
    setSaveState(initialDraft ? 'saved' : 'idle')
    setLastSavedTime(initialDraft ? new Date(initialDraft.updatedAt).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }) : '')
    setPendingTo('')
    setPendingCc('')
    setPendingBcc('')
    setLinkPromptOpen(false)
    dragDepthRef.current = 0
    setIsDragging(false)

    if (initialDraft) {
      const preferredFrom =
        initialDraft.fromAddress ||
        defaultFromAddress ||
        mailboxes[0]?.address ||
        ''
      const initHtml = initialDraft.bodyHtml || plainTextToHTML(initialDraft.bodyText)
      setDraftId(initialDraft.id)
      setFromAddr(preferredFrom)
      setToList(initialDraft.to ?? [])
      setCcList(initialDraft.cc ?? [])
      setBccList(initialDraft.bcc ?? [])
      setShowCc((initialDraft.cc?.length ?? 0) > 0)
      setShowBcc((initialDraft.bcc?.length ?? 0) > 0)
      setSubject(initialDraft.subject ?? '')
      setBodyText(initialDraft.bodyText ?? '')
      setBodyHtml(initHtml)
      setAttachments(initialDraft.attachments ?? [])
      setIncludeAttachments(initialDraft.includeAttachments ?? true)
      setEditorMode(initialDraft.bodyHtml ? 'rich' : 'plain')
      activeSigRef.current = ''
      requestAnimationFrame(() => syncEditorDom(initHtml))
      return
    }

    const preferredFrom =
      (referenceEmail && mailboxes.find(m => m.id === referenceEmail.mailboxId)?.address) ||
      defaultFromAddress ||
      mailboxes[0]?.address ||
      ''
    const mb = mailboxes.find(m => m.address === preferredFrom)
    const sig = mb?.signature?.trim() ?? ''
    activeSigRef.current = sig

    const quoted = buildQuotedSuffix(mode, referenceEmail)
    const { bodyText: initText, bodyHtml: initHtml } = buildComposeBodyWithSignature('', sig, quoted)

    setDraftId('')
    setFromAddr(preferredFrom)
    const initialTo = mode === 'reply' ? extractAddress(referenceEmail?.from) : ''
    setToList(initialTo ? [initialTo] : [])
    setCcList([])
    setBccList([])
    setShowCc(false)
    setShowBcc(false)
    setSubject(buildInitialSubject(mode, referenceEmail))
    setBodyText(initText)
    setBodyHtml(initHtml)
    setAttachments([])
    setIncludeAttachments(true)
    setEditorMode('rich')
    requestAnimationFrame(() => syncEditorDom(initHtml))
  }, [open, mode, referenceEmail, initialDraft, defaultFromAddress, mailboxes, syncEditorDom])

  // Native <dialog> open/close synchronization
  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg) return
    if (open && !dlg.open) {
      dlg.showModal()
      toInputRef.current?.focus()
    } else if (!open && dlg.open) {
      dlg.close()
    }
  }, [open])

  // Fetch contact suggestions when signed in
  useEffect(() => {
    if (!open || !isSignedInAccount) {
      setServerContacts([])
      return
    }
    let cancelled = false
    const timer = setTimeout(() => {
      listContacts(contactQuery, 15)
        .then(res => {
          if (!cancelled) setServerContacts(res.contacts ?? [])
        })
        .catch(() => {})
    }, 120)
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [open, isSignedInAccount, contactQuery])

  const allContacts = useMemo(
    () => mergeContacts(serverContacts, localContacts),
    [serverContacts, localContacts],
  )

  // Light-dismiss fallback for browsers without closedBy
  useEffect(() => {
    const dlg = dialogRef.current
    if (!dlg || 'closedBy' in HTMLDialogElement.prototype) return
    const outside = (e: PointerEvent) => {
      const r = dlg.getBoundingClientRect()
      return e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom
    }
    let pressedOutside = false
    const onDown = (e: PointerEvent) => { pressedOutside = outside(e) }
    const onUp = (e: PointerEvent) => { if (pressedOutside && outside(e)) onClose() }
    dlg.addEventListener('pointerdown', onDown)
    dlg.addEventListener('pointerup', onUp)
    return () => {
      dlg.removeEventListener('pointerdown', onDown)
      dlg.removeEventListener('pointerup', onUp)
    }
  }, [onClose])

  // Auto-save draft (~800ms debounce) whenever the user modifies compose fields
  useEffect(() => {
    if (!open || sending || discarding || !dirtyRef.current) return

    const effTo = mergeUniqueAddresses(toList, parseEmailAddressTokens(pendingTo))
    const effCc = mergeUniqueAddresses(ccList, parseEmailAddressTokens(pendingCc))
    const effBcc = mergeUniqueAddresses(bccList, parseEmailAddressTokens(pendingBcc))
    const hasContent = Boolean(
      effTo.length || effCc.length || effBcc.length ||
      subject.trim() || bodyText.trim() || attachments.length || draftId,
    )
    if (!hasContent) return

    const timer = setTimeout(async () => {
      setSaveState('saving')
      const ownerMb = mailboxes.find(m => m.address === fromAddr)
      const effectiveMode: ComposeMode = initialDraft?.mode ?? mode
      const replyId = initialDraft?.replyToEmailId ?? (mode === 'reply' ? referenceEmail?.id : undefined)
      const fwdId = initialDraft?.forwardEmailId ?? (mode === 'forward' ? referenceEmail?.id : undefined)

      try {
        if (isSignedInAccount) {
          const payload = {
            id: draftId || undefined,
            mailboxId: ownerMb?.id,
            fromAddress: fromAddr,
            mode: effectiveMode,
            to: effTo,
            cc: effCc,
            bcc: effBcc,
            subject,
            bodyText,
            bodyHtml: editorMode === 'rich' ? sanitizeComposerHTML(bodyHtml) : '',
            replyToEmailId: replyId,
            forwardEmailId: fwdId,
            includeAttachments,
            attachments,
          }
          const saved = draftId
            ? await updateDraft(draftId, payload)
            : await createDraft(payload)
          setDraftId(saved.id)
          onDraftSaved?.(saved)
        } else {
          const localId = draftId || crypto.randomUUID()
          const localDraft: Draft = {
            id: localId,
            mailboxId: ownerMb?.id,
            fromAddress: fromAddr,
            mode: effectiveMode,
            to: effTo,
            cc: effCc,
            bcc: effBcc,
            subject,
            bodyText,
            bodyHtml: editorMode === 'rich' ? sanitizeComposerHTML(bodyHtml) : '',
            replyToEmailId: replyId,
            forwardEmailId: fwdId,
            includeAttachments,
            attachments,
            updatedAt: new Date().toISOString(),
          }
          saveLocalDraft(localDraft)
          setDraftId(localId)
          onDraftSaved?.(localDraft)
        }
        setSaveState('saved')
        setLastSavedTime(new Date().toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }))
      } catch {
        setSaveState('error')
      }
    }, 800)

    return () => clearTimeout(timer)
  }, [
    open, sending, discarding, draftId, fromAddr, toList, ccList, bccList,
    pendingTo, pendingCc, pendingBcc, subject, bodyText, bodyHtml, editorMode,
    attachments, includeAttachments, mode, referenceEmail, initialDraft,
    mailboxes, isSignedInAccount, onDraftSaved,
  ])

  const markDirty = () => {
    dirtyRef.current = true
  }

  const handleFromAliasChange = (nextAddr: string) => {
    const nextMb = mailboxes.find(m => m.address === nextAddr)
    const nextSig = nextMb?.signature?.trim() ?? ''
    const prevSig = activeSigRef.current

    if (prevSig !== nextSig) {
      let nextText = bodyText
      const prevBlock = prevSig ? `-- \n${prevSig}` : ''
      const nextBlock = nextSig ? `-- \n${nextSig}` : ''
      if (prevBlock && nextText.includes(prevBlock)) {
        nextText = nextText.replace(prevBlock, nextBlock).replace(/\n{3,}/g, '\n\n').trim()
      } else if (!prevBlock && nextBlock) {
        nextText = nextText ? `${nextBlock}\n\n${nextText}` : nextBlock
      }
      const nextHtml = plainTextToHTML(nextText)
      setBodyText(nextText)
      setBodyHtml(nextHtml)
      if (editorMode === 'rich') syncEditorDom(nextHtml)
      activeSigRef.current = nextSig
    }
    markDirty()
    setFromAddr(nextAddr)
  }

  const handleInsertSignature = () => {
    const mb = mailboxes.find(m => m.address === fromAddr)
    const sig = mb?.signature?.trim()
    if (!sig) {
      toast('No signature configured for this alias yet — add one in Edit Alias.')
      return
    }
    const block = `-- \n${sig}`
    if (editorMode === 'plain') {
      const next = bodyText ? `${bodyText.trimEnd()}\n\n${block}` : block
      setBodyText(next)
      setBodyHtml(plainTextToHTML(next))
    } else if (editorRef.current) {
      const nextHtml = `${sanitizeComposerHTML(editorRef.current.innerHTML)}<p>-- <br>${plainTextToHTML(sig).replace(/^<p>|<\/p>$/g, '')}</p>`
      syncEditorDom(nextHtml)
      const cleaned = sanitizeComposerHTML(nextHtml)
      setBodyHtml(cleaned)
      setBodyText(htmlToPlainText(cleaned))
    }
    markDirty()
  }

  const handleRichInput = () => {
    if (!editorRef.current) return
    const cleaned = sanitizeComposerHTML(editorRef.current.innerHTML)
    setBodyHtml(cleaned)
    setBodyText(htmlToPlainText(cleaned))
    markDirty()
  }

  const handleRichPaste = (e: React.ClipboardEvent<HTMLDivElement>) => {
    const htmlData = e.clipboardData?.getData('text/html')
    if (!htmlData) return
    e.preventDefault()
    const clean = sanitizeComposerHTML(htmlData)
    if (typeof document.execCommand === 'function') {
      document.execCommand('insertHTML', false, clean)
    } else if (editorRef.current) {
      editorRef.current.innerHTML += clean
    }
    handleRichInput()
  }

  const applyFormat = (command: 'bold' | 'italic' | 'underline' | 'insertUnorderedList' | 'blockquote' | 'code' | 'link') => {
    if (editorMode !== 'rich' || !editorRef.current) return
    if (command === 'link') {
      setLinkUrlInput('https://')
      setLinkPromptOpen(v => !v)
      return
    }
    editorRef.current.focus()
    if (typeof document.execCommand === 'function') {
      if (command === 'blockquote') {
        document.execCommand('formatBlock', false, 'blockquote')
      } else if (command === 'code') {
        const sel = window.getSelection()?.toString()
        if (sel) {
          document.execCommand('insertHTML', false, `<code>${sel.replace(/</g, '&lt;').replace(/>/g, '&gt;')}</code>`)
        } else {
          document.execCommand('formatBlock', false, 'pre')
        }
      } else {
        document.execCommand(command, false)
      }
    }
    handleRichInput()
  }

  const handleConfirmInsertLink = () => {
    const url = linkUrlInput.trim()
    if (!/^https?:\/\/|^mailto:/i.test(url)) {
      toast.error('Enter an http://, https://, or mailto: link')
      return
    }
    if (editorRef.current) {
      editorRef.current.focus()
      if (typeof document.execCommand === 'function') {
        const sel = window.getSelection()?.toString()
        if (sel) {
          document.execCommand('createLink', false, url)
        } else {
          document.execCommand('insertHTML', false, `<a href="${url.replace(/"/g, '&quot;')}">${url}</a>`)
        }
      }
      handleRichInput()
    }
    setLinkPromptOpen(false)
  }

  const switchEditorMode = (nextMode: 'rich' | 'plain') => {
    if (nextMode === editorMode) return
    if (nextMode === 'plain') {
      const rawHtml = editorRef.current ? sanitizeComposerHTML(editorRef.current.innerHTML) : bodyHtml
      setBodyHtml(rawHtml)
      setBodyText(htmlToPlainText(rawHtml))
    } else {
      const converted = plainTextToHTML(bodyText)
      setBodyHtml(converted)
      requestAnimationFrame(() => syncEditorDom(converted))
    }
    setEditorMode(nextMode)
  }

  const addFiles = async (fileList: FileList | File[]) => {
    const incoming = Array.from(fileList)
    if (incoming.length === 0) return

    const maxPerBytes = (maxAttachmentSizeMB > 0 ? maxAttachmentSizeMB : 25) * 1024 * 1024
    const maxTotalBytes = maxTotalAttachmentMB > 0 ? maxTotalAttachmentMB * 1024 * 1024 : 0
    let runningBytes = attachments.reduce((sum, a) => sum + a.size, 0)
    const next: DraftAttachment[] = [...attachments]

    for (const file of incoming) {
      if (file.size > maxPerBytes) {
        toast.error(`${file.name} exceeds ${maxAttachmentSizeMB} MB limit`)
        continue
      }
      if (maxTotalBytes > 0 && runningBytes + file.size > maxTotalBytes) {
        toast.error(`Total attachments exceed ${maxTotalAttachmentMB} MB limit`)
        break
      }
      try {
        const b64 = await readFileAsBase64(file)
        next.push({
          id: crypto.randomUUID(),
          filename: file.name,
          contentType: file.type || 'application/octet-stream',
          size: file.size,
          dataBase64: b64,
        })
        runningBytes += file.size
      } catch {
        toast.error(`Could not read ${file.name}`)
      }
    }

    if (next.length !== attachments.length) {
      setAttachments(next)
      markDirty()
    }
  }

  const handleDiscardDraft = async () => {
    setDiscarding(true)
    const targetId = draftId
    try {
      if (targetId) {
        if (isSignedInAccount) {
          await deleteDraft(targetId).catch(() => {})
        } else {
          deleteLocalDraft(targetId)
        }
        onDraftDeleted?.(targetId)
      }
      dirtyRef.current = false
      toast.success('Draft discarded')
      onClose()
    } finally {
      setDiscarding(false)
    }
  }

  const effectiveMode: ComposeMode = initialDraft?.mode ?? mode
  const replyId = initialDraft?.replyToEmailId ?? (mode === 'reply' ? referenceEmail?.id : undefined)
  const fwdId = initialDraft?.forwardEmailId ?? (mode === 'forward' ? referenceEmail?.id : undefined)
  const forwardableAttCount =
    effectiveMode === 'forward' ? (referenceEmail?.attachments?.filter(a => !a.isInline).length ?? 0) : 0

  const handleSubmit = async (e: React.FormEvent) => {
    e.preventDefault()
    const finalTo = mergeUniqueAddresses(toList, parseEmailAddressTokens(pendingTo))
    const finalCc = mergeUniqueAddresses(ccList, parseEmailAddressTokens(pendingCc))
    const finalBcc = mergeUniqueAddresses(bccList, parseEmailAddressTokens(pendingBcc))

    if (!fromAddr || finalTo.length === 0) {
      toast.error('Enter at least one valid recipient email')
      toInputRef.current?.focus()
      return
    }

    const finalHtml =
      editorMode === 'rich'
        ? sanitizeComposerHTML(editorRef.current?.innerHTML ?? bodyHtml)
        : ''
    const finalText =
      editorMode === 'rich'
        ? (htmlToPlainText(finalHtml) || bodyText)
        : bodyText

    if (!subject.trim() && !finalText.trim() && !finalHtml.trim() && attachments.length === 0) {
      toast.error('Write a subject or message before sending')
      return
    }

    setSending(true)
    dirtyRef.current = false
    try {
      const res = await sendEmail(fromAddr, {
        to: finalTo,
        ...(finalCc.length > 0 ? { cc: finalCc } : {}),
        ...(finalBcc.length > 0 ? { bcc: finalBcc } : {}),
        subject: subject.trim(),
        bodyText: finalText,
        ...(finalHtml ? { bodyHtml: finalHtml } : {}),
        ...(replyId ? { replyToEmailId: replyId } : {}),
        ...(fwdId ? { forwardEmailId: fwdId, includeAttachments } : {}),
        ...(attachments.length > 0 ? {
          attachments: attachments.map(a => ({
            id: a.id,
            filename: a.filename,
            contentType: a.contentType,
            dataBase64: a.dataBase64,
          })),
        } : {}),
        ...(draftId ? { draftId } : {}),
      })
      if (draftId) {
        if (!isSignedInAccount) deleteLocalDraft(draftId)
        onDraftDeleted?.(draftId)
      }
      onSent?.(res.email)
      toast.success(`Email sent from ${fromAddr}`)
      onClose()
    } catch (err) {
      toast.error(err instanceof Error ? err.message : 'Failed to send email')
    } finally {
      setSending(false)
    }
  }

  const titleText = initialDraft
    ? 'Edit Draft'
    : mode === 'reply'
      ? 'Reply from Alias'
      : mode === 'forward'
        ? 'Forward Email'
        : 'Compose Email'

  const effectiveToCount = toList.length + parseEmailAddressTokens(pendingTo).length

  return (
    <dialog
      ref={dialogRef}
      aria-labelledby={titleId}
      onCancel={e => {
        e.preventDefault()
        onClose()
      }}
      {...({ closedby: 'any' } as Record<string, unknown>)}
      className="mt-dialog mt-dialog-preview"
    >
      <form
        onSubmit={e => void handleSubmit(e)}
        onDragEnter={e => {
          e.preventDefault()
          dragDepthRef.current++
          setIsDragging(true)
        }}
        onDragOver={e => e.preventDefault()}
        onDragLeave={e => {
          e.preventDefault()
          dragDepthRef.current = Math.max(0, dragDepthRef.current - 1)
          if (dragDepthRef.current === 0) setIsDragging(false)
        }}
        onDrop={e => {
          e.preventDefault()
          dragDepthRef.current = 0
          setIsDragging(false)
          if (e.dataTransfer?.files?.length) {
            void addFiles(e.dataTransfer.files)
          }
        }}
        className="relative bg-surface-1 border border-border rounded-2xl p-4 sm:p-5 shadow-2xl space-y-3"
      >
        {isDragging && (
          <div
            aria-hidden="true"
            className="absolute inset-0 z-40 rounded-2xl border-2 border-dashed border-emerald-400 bg-emerald-950/75 backdrop-blur-sm flex flex-col items-center justify-center gap-2 pointer-events-none"
          >
            <Upload className="size-8 text-emerald-400" />
            <p className="text-sm font-semibold text-emerald-200">Drop files to attach</p>
            <p className="text-xs text-emerald-300/80">Max {maxAttachmentSizeMB} MB per file</p>
          </div>
        )}

        {/* Header */}
        <div className="flex items-center justify-between gap-3">
          <div className="flex items-center gap-2.5 min-w-0">
            <div className="size-8 rounded-xl bg-emerald-500/15 text-emerald-400 flex items-center justify-center shrink-0">
              <Send className="size-4" />
            </div>
            <div className="min-w-0">
              <div className="flex items-center gap-2 flex-wrap">
                <h1 id={titleId} className="text-sm font-semibold text-primary leading-none">
                  {titleText}
                </h1>
                {saveState === 'saving' && (
                  <span className="text-[10px] font-medium text-amber-400">Saving draft…</span>
                )}
                {saveState === 'saved' && (
                  <span className="inline-flex items-center gap-1 text-[10px] font-medium text-emerald-400">
                    <Check className="size-2.5" />
                    {isSignedInAccount ? 'Saved' : 'Local draft'}{lastSavedTime ? ` · ${lastSavedTime}` : ''}
                  </span>
                )}
              </div>
              <p className="text-[11px] text-muted mt-1 truncate">
                Sends via your configured SMTP relay while keeping your alias as Reply-To.
              </p>
            </div>
          </div>

          <div className="flex items-center gap-1 shrink-0">
            {draftId && (
              <button
                type="button"
                disabled={discarding || sending}
                onClick={() => void handleDiscardDraft()}
                title="Discard draft"
                aria-label="Discard draft"
                className="inline-flex items-center gap-1 px-2 py-1 rounded-lg text-[11px] font-medium text-red-400 hover:bg-red-950/30 transition-colors"
              >
                <Trash2 className="size-3.5" />
                <span className="hidden sm:inline">Discard</span>
              </button>
            )}
            <button
              type="button"
              onClick={onClose}
              aria-label="Close compose dialog"
              className="icon-btn size-7 shrink-0"
            >
              <X className="size-3.5" />
            </button>
          </div>
        </div>

        {!outboundEnabled && (
          <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 px-3 py-2 flex items-center justify-between gap-3">
            <div className="flex items-center gap-2 min-w-0 text-xs text-amber-300">
              <AlertCircle className="size-4 shrink-0" />
              <span>Configure an outbound SMTP relay in Settings (or Admin) to send mail.</span>
            </div>
            <button
              type="button"
              onClick={() => {
                onClose()
                onOpenSettings()
              }}
              className="px-2.5 py-1 rounded-lg bg-amber-500/20 hover:bg-amber-500/30 text-amber-200 text-[11px] font-semibold shrink-0 transition-colors"
            >
              Open Settings
            </button>
          </div>
        )}

        <div className="space-y-2.5">
          {/* From Alias */}
          <div>
            <label htmlFor={fromId} className="block text-[11px] font-medium text-secondary mb-1">
              From Alias
            </label>
            <select
              id={fromId}
              value={fromAddr}
              onChange={e => handleFromAliasChange(e.target.value)}
              className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs font-mono text-primary outline-none focus:border-emerald-500/50"
            >
              {mailboxes.map(mb => {
                const lbl = getAliasDisplayLabel(mb)
                return (
                  <option key={mb.id} value={mb.address}>
                    {lbl && lbl !== mb.address ? `${lbl} (${mb.address})` : mb.address}
                  </option>
                )
              })}
            </select>
          </div>

          {/* To + CC/BCC toggles */}
          <RecipientField
            label="To"
            required
            inputRef={toInputRef}
            values={toList}
            onChange={next => { setToList(next); markDirty() }}
            onDraftInputChange={setPendingTo}
            contacts={allContacts}
            onQueryChange={setContactQuery}
            rightSlot={
              <div className="flex items-center gap-2 text-[11px]">
                <button
                  type="button"
                  aria-expanded={showCc}
                  onClick={() => setShowCc(v => !v)}
                  className={cn(
                    'font-medium transition-colors',
                    showCc ? 'text-emerald-400' : 'text-muted hover:text-primary',
                  )}
                >
                  Cc
                </button>
                <button
                  type="button"
                  aria-expanded={showBcc}
                  onClick={() => setShowBcc(v => !v)}
                  className={cn(
                    'font-medium transition-colors',
                    showBcc ? 'text-emerald-400' : 'text-muted hover:text-primary',
                  )}
                >
                  Bcc
                </button>
              </div>
            }
          />

          {showCc && (
            <RecipientField
              label="Cc"
              values={ccList}
              onChange={next => { setCcList(next); markDirty() }}
              onDraftInputChange={setPendingCc}
              contacts={allContacts}
              onQueryChange={setContactQuery}
              placeholder="cc@example.com"
            />
          )}

          {showBcc && (
            <RecipientField
              label="Bcc"
              values={bccList}
              onChange={next => { setBccList(next); markDirty() }}
              onDraftInputChange={setPendingBcc}
              contacts={allContacts}
              onQueryChange={setContactQuery}
              placeholder="bcc@example.com"
            />
          )}

          {/* Subject */}
          <div>
            <label htmlFor={subjId} className="block text-[11px] font-medium text-secondary mb-1">
              Subject
            </label>
            <input
              id={subjId}
              type="text"
              value={subject}
              onChange={e => { setSubject(e.target.value); markDirty() }}
              placeholder="Subject"
              className="w-full bg-surface-0 border border-border rounded-lg px-3 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
          </div>

          {/* Rich HTML / Plain Text Composer */}
          <div>
            <div className="flex flex-wrap items-center justify-between gap-2 mb-1">
              <label htmlFor={bodyId} className="text-[11px] font-medium text-secondary">
                Message
              </label>

              <div className="flex items-center gap-1 rounded-lg bg-surface-0 border border-border p-0.5 text-[10px]">
                <button
                  type="button"
                  onClick={() => switchEditorMode('rich')}
                  className={cn(
                    'px-2 py-0.5 rounded font-medium transition-colors',
                    editorMode === 'rich' ? 'bg-emerald-600/20 text-emerald-400' : 'text-muted hover:text-primary',
                  )}
                >
                  Rich HTML
                </button>
                <button
                  type="button"
                  onClick={() => switchEditorMode('plain')}
                  className={cn(
                    'px-2 py-0.5 rounded font-medium transition-colors',
                    editorMode === 'plain' ? 'bg-emerald-600/20 text-emerald-400' : 'text-muted hover:text-primary',
                  )}
                >
                  Plain Text
                </button>
              </div>
            </div>

            {editorMode === 'rich' && (
              <div className="mb-1.5 space-y-1.5">
                <div
                  role="toolbar"
                  aria-label="Text formatting toolbar"
                  className="flex flex-wrap items-center gap-0.5 px-2 py-1 rounded-t-lg border border-b-0 border-border bg-surface-2/60"
                >
                  <button type="button" onClick={() => applyFormat('bold')} title="Bold" aria-label="Bold" className="icon-btn size-7">
                    <Bold className="size-3.5" />
                  </button>
                  <button type="button" onClick={() => applyFormat('italic')} title="Italic" aria-label="Italic" className="icon-btn size-7">
                    <Italic className="size-3.5" />
                  </button>
                  <button type="button" onClick={() => applyFormat('underline')} title="Underline" aria-label="Underline" className="icon-btn size-7">
                    <Underline className="size-3.5" />
                  </button>
                  <button type="button" onClick={() => applyFormat('insertUnorderedList')} title="Bulleted list" aria-label="Bulleted list" className="icon-btn size-7">
                    <List className="size-3.5" />
                  </button>
                  <button type="button" onClick={() => applyFormat('blockquote')} title="Quote" aria-label="Block quote" className="icon-btn size-7">
                    <Quote className="size-3.5" />
                  </button>
                  <button type="button" onClick={() => applyFormat('code')} title="Inline code" aria-label="Inline code" className="icon-btn size-7">
                    <Code2 className="size-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={() => applyFormat('link')}
                    aria-expanded={linkPromptOpen}
                    title="Insert link"
                    aria-label="Insert link"
                    className={cn('icon-btn size-7', linkPromptOpen && 'text-emerald-400 bg-emerald-500/15')}
                  >
                    <Link2 className="size-3.5" />
                  </button>
                  <button
                    type="button"
                    onClick={handleInsertSignature}
                    title="Insert alias signature"
                    aria-label="Insert alias signature"
                    className="icon-btn px-2 h-7 gap-1 ml-auto text-[11px]"
                  >
                    <FileSignature className="size-3" />
                    <span className="hidden sm:inline">Signature</span>
                  </button>
                </div>

                {linkPromptOpen && (
                  <div className="flex items-center gap-1.5 px-2 py-1.5 rounded-lg border border-border bg-surface-0">
                    <input
                      type="url"
                      value={linkUrlInput}
                      onChange={e => setLinkUrlInput(e.target.value)}
                      onKeyDown={e => {
                        if (e.key === 'Enter') {
                          e.preventDefault()
                          handleConfirmInsertLink()
                        }
                      }}
                      placeholder="https://example.com"
                      aria-label="Link URL"
                      className="flex-1 min-w-0 bg-transparent text-xs text-primary placeholder-muted outline-none"
                    />
                    <button
                      type="button"
                      onClick={handleConfirmInsertLink}
                      className="px-2 py-1 rounded bg-emerald-600 text-white text-[11px] font-medium"
                    >
                      Add
                    </button>
                    <button
                      type="button"
                      onClick={() => setLinkPromptOpen(false)}
                      className="px-2 py-1 rounded border border-border text-[11px] text-secondary"
                    >
                      Cancel
                    </button>
                  </div>
                )}

                <div
                  ref={editorRef}
                  id={bodyId}
                  role="textbox"
                  aria-multiline="true"
                  aria-label="Message body"
                  contentEditable
                  suppressContentEditableWarning
                  onInput={handleRichInput}
                  onPaste={handleRichPaste}
                  className="min-h-[168px] max-h-[280px] overflow-y-auto scroll-pane bg-surface-0 border border-border rounded-b-lg px-3 py-2 text-xs text-primary outline-none focus:border-emerald-500/50 [&_blockquote]:border-l-2 [&_blockquote]:border-emerald-500/40 [&_blockquote]:pl-2.5 [&_blockquote]:text-muted [&_a]:text-emerald-400 [&_a]:underline [&_ul]:list-disc [&_ul]:pl-5 [&_code]:font-mono [&_code]:bg-surface-2 [&_code]:px-1 [&_code]:rounded"
                />
              </div>
            )}

            {editorMode === 'plain' && (
              <div className="space-y-1">
                <textarea
                  id={bodyId}
                  rows={8}
                  value={bodyText}
                  onChange={e => {
                    const v = e.target.value
                    setBodyText(v)
                    setBodyHtml(plainTextToHTML(v))
                    markDirty()
                  }}
                  placeholder="Write your reply or message…"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-xs font-mono text-primary placeholder-muted outline-none focus:border-emerald-500/50 resize-y"
                />
                <div className="flex justify-end">
                  <button
                    type="button"
                    onClick={handleInsertSignature}
                    className="inline-flex items-center gap-1 text-[11px] text-muted hover:text-primary"
                  >
                    <FileSignature className="size-3" />
                    Insert signature
                  </button>
                </div>
              </div>
            )}
          </div>

          {/* Attachments List + Upload Controls */}
          <div className="space-y-2">
            {attachments.length > 0 && (
              <ul aria-label="Attached files" className="flex flex-wrap gap-1.5">
                {attachments.map(att => (
                  <li
                    key={att.id}
                    className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-surface-0 border border-border text-[11px] text-secondary max-w-full"
                  >
                    <Paperclip className="size-3 text-emerald-400 shrink-0" />
                    <span className="truncate max-w-[180px] text-primary font-medium">{att.filename}</span>
                    <span className="text-[10px] text-muted shrink-0">({formatBytes(att.size)})</span>
                    <button
                      type="button"
                      onClick={() => {
                        setAttachments(prev => prev.filter(a => a.id !== att.id))
                        markDirty()
                      }}
                      aria-label={`Remove attachment ${att.filename}`}
                      className="text-muted hover:text-red-400 shrink-0"
                    >
                      <X className="size-3" />
                    </button>
                  </li>
                ))}
              </ul>
            )}

            {forwardableAttCount > 0 && (
              <label className="flex items-center gap-2 text-xs text-secondary cursor-pointer">
                <input
                  type="checkbox"
                  checked={includeAttachments}
                  onChange={e => { setIncludeAttachments(e.target.checked); markDirty() }}
                  className="accent-emerald-500"
                />
                <Paperclip className="size-3.5 text-muted" />
                <span>Include {forwardableAttCount} original attachment{forwardableAttCount !== 1 ? 's' : ''}</span>
              </label>
            )}
          </div>
        </div>

        {/* Footer actions */}
        <div className="flex flex-wrap items-center justify-between gap-2 pt-1 border-t border-border-subtle">
          <div>
            <input
              ref={fileInputRef}
              id={fileInputId}
              type="file"
              multiple
              className="visually-hidden"
              onChange={e => {
                if (e.target.files?.length) {
                  void addFiles(e.target.files)
                  e.target.value = ''
                }
              }}
            />
            <button
              type="button"
              onClick={() => fileInputRef.current?.click()}
              className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
            >
              <Paperclip className="size-3.5" />
              Attach files
            </button>
          </div>

          <div className="flex items-center gap-2 ml-auto">
            <button
              type="button"
              onClick={onClose}
              disabled={sending}
              className="px-3.5 py-2 rounded-lg border border-border text-xs font-medium text-secondary hover:text-primary hover:bg-surface-2 transition-colors"
            >
              Close
            </button>
            <button
              type="submit"
              disabled={sending || !outboundEnabled || effectiveToCount === 0 || !fromAddr}
              className="inline-flex items-center gap-1.5 px-4 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 disabled:opacity-50 text-white text-xs font-semibold transition-colors"
            >
              <Send className="size-3.5" />
              {sending ? 'Sending…' : 'Send Email'}
            </button>
          </div>
        </div>
      </form>
    </dialog>
  )
}

function mergeUniqueAddresses(a: string[], b: string[]): string[] {
  const seen = new Set<string>()
  const out: string[] = []
  for (const raw of [...a, ...b]) {
    const clean = raw.trim().toLowerCase()
    if (!clean || seen.has(clean)) continue
    seen.add(clean)
    out.push(clean)
  }
  return out
}
