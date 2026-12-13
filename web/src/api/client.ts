import type {
  AppPassword, AuthState, AuthUser, BlockedSender, BulkEmailAction, ContactSuggestion,
  Draft, DraftAttachment, Email, EmailFlagsPatch, EmailRule, EmailRuleAction,
  ForwardingRule, InviteCheckResult, LoginResult, Mailbox, MailboxMember,
  NotificationChannel, NotificationChannelType, PasskeyCredential, PublicConfig,
  SMTPRelayConfig, SecurityOverview,
} from '@/types'

const BASE = '/api/v1'
const API_KEY_STORAGE = 'veyldock_api_key'

export function getStoredApiKey(): string {
  try {
    return localStorage.getItem(API_KEY_STORAGE) ?? ''
  } catch {
    return ''
  }
}

export function setStoredApiKey(key: string): void {
  try {
    const trimmed = key.trim()
    if (trimmed) {
      localStorage.setItem(API_KEY_STORAGE, trimmed)
    } else {
      localStorage.removeItem(API_KEY_STORAGE)
    }
  } catch { /* ignore */ }
}

export class ApiError extends Error {
  status: number
  code?: string
  constructor(message: string, status: number, code?: string) {
    super(message)
    this.status = status
    this.code = code
  }
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const apiKey = getStoredApiKey()
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...(apiKey ? { 'X-API-Key': apiKey } : {}),
  }
  const res = await fetch(url, {
    credentials: 'include',
    ...init,
    headers: { ...headers, ...(init?.headers as Record<string, string> | undefined) },
  })
  if (!res.ok) {
    const body = await res.json().catch(() => ({ error: res.statusText })) as { error?: string; code?: string }
    throw new ApiError(body.error ?? res.statusText, res.status, body.code)
  }
  if (res.status === 204) return undefined as T
  return res.json() as Promise<T>
}

// ─── Auth & Config ────────────────────────────────────────────────────────────

export function authMe(): Promise<AuthState> {
  return request(`${BASE}/auth/me`)
}

export function authLogin(username: string, password: string): Promise<LoginResult> {
  return request(`${BASE}/auth/login`, {
    method: 'POST',
    body: JSON.stringify({ username, password }),
  })
}

export function authVerifyMfa(mfaToken: string, code: string): Promise<{ status: string; user: AuthUser }> {
  return request(`${BASE}/auth/login/mfa`, {
    method: 'POST',
    body: JSON.stringify({ mfaToken, code }),
  })
}

export function updateProfile(payload: { displayName?: string; email?: string }): Promise<{ user: AuthUser }> {
  return request(`${BASE}/auth/profile`, {
    method: 'PATCH',
    body: JSON.stringify(payload),
  })
}

export function checkInvite(token: string): Promise<InviteCheckResult> {
  return request(`${BASE}/auth/invite/${enc(token)}`)
}

export function registerAccount(payload: {
  username: string
  displayName?: string
  email?: string
  password: string
  inviteToken?: string
}): Promise<{ status: string; user: AuthUser }> {
  return request(`${BASE}/auth/register`, {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function forgotPassword(identifier: string): Promise<{ status: string; message: string }> {
  return request(`${BASE}/auth/forgot-password`, {
    method: 'POST',
    body: JSON.stringify({ identifier }),
  })
}

export function resetPassword(token: string, newPassword: string): Promise<{ status: string }> {
  return request(`${BASE}/auth/reset-password`, {
    method: 'POST',
    body: JSON.stringify({ token, newPassword }),
  })
}

export function getSecurityOverview(): Promise<SecurityOverview> {
  return request(`${BASE}/auth/security`)
}

export function beginTotpSetup(): Promise<{ secret: string; otpauthUrl: string }> {
  return request(`${BASE}/auth/2fa/totp/begin`, { method: 'POST' })
}

export function enableTotp(code: string): Promise<{ status: string; recoveryCodes: string[] }> {
  return request(`${BASE}/auth/2fa/totp/enable`, {
    method: 'POST',
    body: JSON.stringify({ code }),
  })
}

export function disableTotp(password: string): Promise<{ status: string }> {
  return request(`${BASE}/auth/2fa/totp/disable`, {
    method: 'POST',
    body: JSON.stringify({ password }),
  })
}

export function deletePasskey(id: string): Promise<{ status: string }> {
  return request(`${BASE}/auth/2fa/passkey/${enc(id)}`, { method: 'DELETE' })
}

function b64uToUint8(b64u: string): Uint8Array {
  const norm = b64u.replace(/-/g, '+').replace(/_/g, '/')
  const padded = norm + '='.repeat((4 - (norm.length % 4)) % 4)
  const bin = atob(padded)
  const bytes = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i)
  return bytes
}

function uint8ToB64u(buf: ArrayBuffer | Uint8Array): string {
  const bytes = buf instanceof Uint8Array ? buf : new Uint8Array(buf)
  let bin = ''
  for (let i = 0; i < bytes.length; i++) bin += String.fromCharCode(bytes[i])
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '')
}

export async function registerPasskey(name: string): Promise<PasskeyCredential> {
  if (typeof navigator === 'undefined' || !navigator.credentials?.create) {
    throw new Error('Passkeys / WebAuthn are not supported in this browser or context (requires HTTPS or localhost).')
  }
  const opts = await request<{
    challengeId: string
    challenge: string
    rpId: string
    rpName: string
    userId: string
    username: string
    displayName: string
    excludeCredentials?: string[]
  }>(`${BASE}/auth/2fa/passkey/register/begin`, { method: 'POST' })

  const cred = (await navigator.credentials.create({
    publicKey: {
      rp: { id: opts.rpId, name: opts.rpName },
      user: {
        id: new TextEncoder().encode(opts.userId),
        name: opts.username,
        displayName: opts.displayName || opts.username,
      },
      challenge: b64uToUint8(opts.challenge) as BufferSource,
      pubKeyCredParams: [
        { type: 'public-key', alg: -7 },
        { type: 'public-key', alg: -257 },
      ],
      excludeCredentials: (opts.excludeCredentials ?? []).map(id => ({
        type: 'public-key' as const,
        id: b64uToUint8(id) as BufferSource,
      })),
      authenticatorSelection: {
        residentKey: 'preferred',
        userVerification: 'preferred',
      },
      timeout: 60000,
    },
  })) as PublicKeyCredential | null

  if (!cred) throw new Error('Passkey registration was cancelled.')
  const res = cred.response as AuthenticatorAttestationResponse
  const transports = typeof res.getTransports === 'function' ? res.getTransports() : []
  const saved = await request<{ passkey: PasskeyCredential }>(`${BASE}/auth/2fa/passkey/register/finish`, {
    method: 'POST',
    body: JSON.stringify({
      name: name.trim() || 'Passkey',
      challengeId: opts.challengeId,
      clientDataJSON: uint8ToB64u(res.clientDataJSON),
      attestationObject: uint8ToB64u(res.attestationObject),
      transports,
    }),
  })
  return saved.passkey
}

export async function loginWithPasskey(opts?: {
  username?: string
  mfaToken?: string
}): Promise<{ status: string; user: AuthUser }> {
  if (typeof navigator === 'undefined' || !navigator.credentials?.get) {
    throw new Error('Passkeys / WebAuthn are not supported in this browser or context.')
  }
  const init = await request<{
    challengeId: string
    challenge: string
    rpId: string
    allowCredentials?: string[]
  }>(`${BASE}/auth/passkey/login/begin`, {
    method: 'POST',
    body: JSON.stringify(opts ?? {}),
  })

  const assertion = (await navigator.credentials.get({
    publicKey: {
      rpId: init.rpId,
      challenge: b64uToUint8(init.challenge) as BufferSource,
      allowCredentials: (init.allowCredentials ?? []).map(id => ({
        type: 'public-key' as const,
        id: b64uToUint8(id) as BufferSource,
      })),
      userVerification: 'preferred',
      timeout: 60000,
    },
  })) as PublicKeyCredential | null

  if (!assertion) throw new Error('Passkey sign-in was cancelled.')
  const res = assertion.response as AuthenticatorAssertionResponse
  return request(`${BASE}/auth/passkey/login/finish`, {
    method: 'POST',
    body: JSON.stringify({
      challengeId: init.challengeId,
      credentialId: uint8ToB64u(assertion.rawId),
      clientDataJSON: uint8ToB64u(res.clientDataJSON),
      authenticatorData: uint8ToB64u(res.authenticatorData),
      signature: uint8ToB64u(res.signature),
    }),
  })
}

export function authLogout(): Promise<{ status: string }> {
  return request(`${BASE}/auth/logout`, { method: 'POST' })
}

export function changeOwnPassword(
  currentPassword: string,
  newPassword: string,
  confirmPassword: string,
): Promise<{ status: string }> {
  return request(`${BASE}/auth/password`, {
    method: 'POST',
    body: JSON.stringify({ currentPassword, newPassword, confirmPassword }),
  })
}

export function getPublicConfig(): Promise<PublicConfig> {
  return request(`${BASE}/config`)
}

export function listAppPasswords(): Promise<{ appPasswords: AppPassword[] }> {
  return request(`${BASE}/auth/app-passwords`)
}

export function createAppPassword(name: string): Promise<{ appPassword: AppPassword; token: string }> {
  return request(`${BASE}/auth/app-passwords`, {
    method: 'POST',
    body: JSON.stringify({ name }),
  })
}

export function deleteAppPassword(id: string): Promise<{ status: string }> {
  return request(`${BASE}/auth/app-passwords/${enc(id)}`, {
    method: 'DELETE',
  })
}

// ─── Mailbox ─────────────────────────────────────────────────────────────────

export interface CreateMailboxOpts {
  localPart?: string
  ttlHours?: number
  domain?: string
  permanent?: boolean
  label?: string
  notes?: string
  signature?: string
}

export function createMailbox(
  localPartOrOpts?: string | CreateMailboxOpts,
  ttlHours?: number,
): Promise<Mailbox> {
  const body: CreateMailboxOpts = {}
  if (typeof localPartOrOpts === 'object' && localPartOrOpts !== null) {
    if (localPartOrOpts.localPart) body.localPart = localPartOrOpts.localPart
    if (localPartOrOpts.ttlHours) body.ttlHours = localPartOrOpts.ttlHours
    if (localPartOrOpts.domain) body.domain = localPartOrOpts.domain
    if (localPartOrOpts.permanent) body.permanent = localPartOrOpts.permanent
    if (localPartOrOpts.label) body.label = localPartOrOpts.label
    if (localPartOrOpts.notes) body.notes = localPartOrOpts.notes
  } else {
    if (localPartOrOpts) body.localPart = localPartOrOpts
    if (ttlHours) body.ttlHours = ttlHours
  }
  const hasBody = Object.keys(body).length > 0
  return request<Mailbox>(`${BASE}/mailbox`, {
    method: 'POST',
    body: hasBody ? JSON.stringify(body) : undefined,
  })
}

export function listMyMailboxes(): Promise<{ mailboxes: Mailbox[] }> {
  return request(`${BASE}/mailboxes`)
}

export function getMailbox(
  address: string,
): Promise<{ mailbox: Mailbox; emailCount: number }> {
  return request(`${BASE}/mailbox/${enc(address)}`)
}

export function extendMailbox(
  address: string,
  ttlHours: number,
  permanent = false,
): Promise<Mailbox> {
  return request(`${BASE}/mailbox/${enc(address)}/extend`, {
    method: 'PATCH',
    body: JSON.stringify({ ttlHours, permanent }),
  })
}

export interface UpdateMailboxOpts {
  label?: string
  notes?: string
  signature?: string
  isPaused?: boolean
}

export function updateMailbox(
  address: string,
  patch: UpdateMailboxOpts,
): Promise<Mailbox> {
  return request(`${BASE}/mailbox/${enc(address)}`, {
    method: 'PATCH',
    body: JSON.stringify(patch),
  })
}

export function deleteMailbox(address: string): Promise<void> {
  return request(`${BASE}/mailbox/${enc(address)}`, { method: 'DELETE' })
}

export function listMailboxMembers(address: string): Promise<{ members: MailboxMember[] }> {
  return request(`${BASE}/mailbox/${enc(address)}/members`)
}

export function addMailboxMember(
  address: string,
  username: string,
  role: 'editor' | 'viewer' = 'editor',
): Promise<{ member: MailboxMember }> {
  return request(`${BASE}/mailbox/${enc(address)}/members`, {
    method: 'POST',
    body: JSON.stringify({ username, role }),
  })
}

export function removeMailboxMember(address: string, userId: string): Promise<{ status: string }> {
  return request(`${BASE}/mailbox/${enc(address)}/members/${enc(userId)}`, {
    method: 'DELETE',
  })
}

// ─── Emails ──────────────────────────────────────────────────────────────────

export interface GlobalEmailSearchOpts {
  q?: string
  archived?: 'all' | 'true' | 'false'
  trashed?: 'all' | 'true' | 'false'
  sent?: 'all' | 'true' | 'false'
  tag?: string
  starred?: boolean
  read?: boolean
  hasAttachments?: boolean
  mailbox?: string
  limit?: number
  offset?: number
}

export function listAllMyEmails(
  limitOrOpts: number | GlobalEmailSearchOpts = 100,
  offset = 0,
): Promise<{ emails: Email[]; total: number }> {
  const opts: GlobalEmailSearchOpts =
    typeof limitOrOpts === 'number'
      ? { limit: limitOrOpts, offset }
      : limitOrOpts
  const params = new URLSearchParams()
  if (opts.q?.trim()) params.set('q', opts.q.trim())
  if (opts.archived) params.set('archived', opts.archived)
  if (opts.trashed) params.set('trashed', opts.trashed)
  if (opts.sent) params.set('sent', opts.sent)
  if (opts.tag?.trim()) params.set('tag', opts.tag.trim())
  if (opts.starred !== undefined) params.set('starred', String(opts.starred))
  if (opts.read !== undefined) params.set('read', String(opts.read))
  if (opts.hasAttachments) params.set('hasAttachments', 'true')
  if (opts.mailbox?.trim()) params.set('mailbox', opts.mailbox.trim())
  params.set('limit', String(opts.limit ?? 100))
  params.set('offset', String(opts.offset ?? 0))
  return request(`${BASE}/emails?${params.toString()}`)
}

export function updateEmailFlags(
  address: string,
  id: string,
  patch: EmailFlagsPatch,
): Promise<Email> {
  return request(`${BASE}/mailbox/${enc(address)}/emails/${id}`, {
    method: 'PATCH',
    body: JSON.stringify(patch),
  })
}

export function bulkMailboxEmails(
  address: string,
  ids: string[],
  action: BulkEmailAction,
  tag?: string,
): Promise<{ updated: number }> {
  return request(`${BASE}/mailbox/${enc(address)}/emails/bulk`, {
    method: 'POST',
    body: JSON.stringify({ ids, action, ...(tag ? { tag } : {}) }),
  })
}

export function bulkMyEmails(
  ids: string[],
  action: BulkEmailAction,
  tag?: string,
): Promise<{ updated: number }> {
  return request(`${BASE}/emails/bulk`, {
    method: 'POST',
    body: JSON.stringify({ ids, action, ...(tag ? { tag } : {}) }),
  })
}

export function emptyTrash(): Promise<{ deleted: number }> {
  return request(`${BASE}/emails/trash`, { method: 'DELETE' })
}

export interface SendEmailPayload {
  to: string | string[]
  cc?: string[]
  bcc?: string[]
  subject: string
  bodyText: string
  bodyHtml?: string
  replyToEmailId?: string
  forwardEmailId?: string
  includeAttachments?: boolean
  attachments?: Pick<DraftAttachment, 'id' | 'filename' | 'contentType' | 'dataBase64'>[]
  draftId?: string
}

export function sendEmail(
  address: string,
  payload: SendEmailPayload,
): Promise<{ status: string; messageId: string; from: string; to: string; email?: Email }> {
  return request(`${BASE}/mailbox/${enc(address)}/send`, {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export interface UpsertDraftPayload {
  id?: string
  mailboxId?: string
  fromAddress?: string
  mode?: 'compose' | 'reply' | 'forward'
  to: string[]
  cc: string[]
  bcc: string[]
  subject: string
  bodyText: string
  bodyHtml: string
  replyToEmailId?: string
  forwardEmailId?: string
  includeAttachments?: boolean
  attachments?: DraftAttachment[]
}

export function listDrafts(): Promise<{ drafts: Draft[] }> {
  return request(`${BASE}/drafts`)
}

export function createDraft(payload: UpsertDraftPayload): Promise<Draft> {
  return request(`${BASE}/drafts`, {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateDraft(id: string, payload: UpsertDraftPayload): Promise<Draft> {
  return request(`${BASE}/drafts/${enc(id)}`, {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

export function deleteDraft(id: string): Promise<void> {
  return request(`${BASE}/drafts/${enc(id)}`, { method: 'DELETE' })
}

export function listContacts(q = '', limit = 15): Promise<{ contacts: ContactSuggestion[] }> {
  const params = new URLSearchParams()
  if (q.trim()) params.set('q', q.trim())
  params.set('limit', String(limit))
  return request(`${BASE}/contacts?${params.toString()}`)
}

// ─── Outbound SMTP, Forwarding & Mobile Alerts ────────────────────────────────

export interface PersonalSmtpState {
  relay: SMTPRelayConfig
  activeSource: 'personal' | 'server' | 'none'
  serverRelayAvailable: boolean
}

export function getPersonalSmtp(): Promise<PersonalSmtpState> {
  return request(`${BASE}/settings/smtp`)
}

export function savePersonalSmtp(payload: {
  host: string
  port: number
  username: string
  password?: string
  clearPassword?: boolean
  encryption: 'starttls' | 'tls' | 'none'
  fromAddress?: string
  fromName?: string
  enabled: boolean
}): Promise<{ relay: SMTPRelayConfig; activeSource: 'personal' | 'server' | 'none' }> {
  return request(`${BASE}/settings/smtp`, {
    method: 'PUT',
    body: JSON.stringify(payload),
  })
}

export function deletePersonalSmtp(): Promise<void> {
  return request(`${BASE}/settings/smtp`, { method: 'DELETE' })
}

export function testPersonalSmtp(to: string, fromAddress?: string): Promise<{ status: string; messageId: string; source: string }> {
  return request(`${BASE}/settings/smtp/test`, {
    method: 'POST',
    body: JSON.stringify({ to, fromAddress }),
  })
}

export function listForwardingRules(): Promise<{ rules: ForwardingRule[] }> {
  return request(`${BASE}/forwarding`)
}

export function createForwardingRule(payload: {
  mailboxId?: string
  name: string
  matchFrom?: string
  matchSubject?: string
  targetAddress: string
  enabled?: boolean
}): Promise<ForwardingRule> {
  return request(`${BASE}/forwarding`, {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateForwardingRule(
  id: string,
  patch: Partial<{ mailboxId: string; name: string; matchFrom: string; matchSubject: string; targetAddress: string; enabled: boolean }>,
): Promise<ForwardingRule> {
  return request(`${BASE}/forwarding/${id}`, {
    method: 'PATCH',
    body: JSON.stringify(patch),
  })
}

export function deleteForwardingRule(id: string): Promise<void> {
  return request(`${BASE}/forwarding/${id}`, { method: 'DELETE' })
}

export function listNotificationChannels(): Promise<{ channels: NotificationChannel[] }> {
  return request(`${BASE}/notifications/channels`)
}

export function createNotificationChannel(payload: {
  mailboxId?: string
  type: NotificationChannelType
  name?: string
  otpOnly?: boolean
  enabled?: boolean
  serverUrl?: string
  topic?: string
  token?: string
  botToken?: string
  chatId?: string
  webhookUrl?: string
}): Promise<NotificationChannel> {
  return request(`${BASE}/notifications/channels`, {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateNotificationChannel(
  id: string,
  patch: { name?: string; otpOnly?: boolean; enabled?: boolean },
): Promise<NotificationChannel> {
  return request(`${BASE}/notifications/channels/${id}`, {
    method: 'PATCH',
    body: JSON.stringify(patch),
  })
}

export function deleteNotificationChannel(id: string): Promise<void> {
  return request(`${BASE}/notifications/channels/${id}`, { method: 'DELETE' })
}

export function testNotificationChannel(id: string): Promise<{ status: string }> {
  return request(`${BASE}/notifications/channels/${id}/test`, { method: 'POST' })
}

// ─── Privacy Blocklist, Auto-Rules & Unsubscribe ──────────────────────────────

export function listBlockedSenders(): Promise<{ blocked: BlockedSender[] }> {
  return request(`${BASE}/privacy/blocked`)
}

export function addBlockedSender(payload: { pattern: string; mailboxId?: string }): Promise<BlockedSender> {
  return request(`${BASE}/privacy/blocked`, {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function deleteBlockedSender(id: string): Promise<void> {
  return request(`${BASE}/privacy/blocked/${id}`, { method: 'DELETE' })
}

export function listEmailRules(): Promise<{ rules: EmailRule[] }> {
  return request(`${BASE}/privacy/rules`)
}

export function createEmailRule(payload: {
  mailboxId?: string
  name?: string
  matchFrom?: string
  matchSubject?: string
  matchOtp?: boolean
  matchNewsletter?: boolean
  action: EmailRuleAction
  tagName?: string
  deleteAfterMins?: number
  enabled?: boolean
}): Promise<EmailRule> {
  return request(`${BASE}/privacy/rules`, {
    method: 'POST',
    body: JSON.stringify(payload),
  })
}

export function updateEmailRule(
  id: string,
  patch: { enabled?: boolean; name?: string },
): Promise<EmailRule> {
  return request(`${BASE}/privacy/rules/${id}`, {
    method: 'PATCH',
    body: JSON.stringify(patch),
  })
}

export function deleteEmailRule(id: string): Promise<void> {
  return request(`${BASE}/privacy/rules/${id}`, { method: 'DELETE' })
}

export function unsubscribeEmail(address: string, emailId: string): Promise<{
  status: string
  method: 'one_click_post' | 'mailto' | 'open_url'
  target?: string
  url?: string
}> {
  return request(`${BASE}/mailbox/${enc(address)}/emails/${emailId}/unsubscribe`, {
    method: 'POST',
  })
}

export function listEmails(
  address: string,
  limit = 50,
  offset = 0,
): Promise<{ emails: Email[]; total: number }> {
  return request(
    `${BASE}/mailbox/${enc(address)}/emails?limit=${limit}&offset=${offset}`,
  )
}

export function getEmail(address: string, id: string): Promise<Email> {
  return request(`${BASE}/mailbox/${enc(address)}/emails/${id}`)
}

export function deleteEmail(address: string, id: string): Promise<void> {
  return request(`${BASE}/mailbox/${enc(address)}/emails/${id}`, { method: 'DELETE' })
}

export function markEmailRead(address: string, id: string): Promise<void> {
  return request(`${BASE}/mailbox/${enc(address)}/emails/${id}/read`, { method: 'PATCH' })
}

// ─── Attachments ──────────────────────────────────────────────────────────────

export function attachmentUrl(
  address: string,
  emailId: string,
  attachmentId: string,
  inline = false,
): string {
  const apiKey = getStoredApiKey()
  const params = new URLSearchParams()
  if (inline) params.set('inline', '1')
  if (apiKey) params.set('api_key', apiKey)
  const qs = params.toString()
  return `${BASE}/mailbox/${enc(address)}/emails/${emailId}/attachments/${attachmentId}${qs ? `?${qs}` : ''}`
}

export async function fetchAttachmentBlob(
  address: string,
  emailId: string,
  attachmentId: string,
  inline = false,
): Promise<Blob> {
  const apiKey = getStoredApiKey()
  const url = `${BASE}/mailbox/${enc(address)}/emails/${emailId}/attachments/${attachmentId}${inline ? '?inline=1' : ''}`
  const res = await fetch(url, {
    credentials: 'include',
    headers: apiKey ? { 'X-API-Key': apiKey } : undefined,
  })
  if (!res.ok) throw new Error('Failed to load attachment')
  return res.blob()
}

export async function downloadAttachment(
  address: string,
  emailId: string,
  attachmentId: string,
  filename: string,
): Promise<void> {
  const blob = await fetchAttachmentBlob(address, emailId, attachmentId, false)
  triggerDownload(blob, filename)
}

// ─── Export helpers ───────────────────────────────────────────────────────────

export function exportEmailsJSON(emails: Email[], filename = 'inbox.json'): void {
  const blob = new Blob([JSON.stringify(emails, null, 2)], { type: 'application/json' })
  triggerDownload(blob, filename)
}

function emailToEml(email: Email): string {
  const hasHtml = Boolean(email.bodyHtml)
  const hasText = Boolean(email.bodyText)
  const boundary = `----veyldock_${email.id.replace(/[^a-zA-Z0-9]/g, '')}`
  const headerLines = [
    `Date: ${new Date(email.receivedAt).toUTCString()}`,
    `From: ${email.from ?? ''}`,
    `To: ${email.to ?? ''}`,
    `Subject: ${email.subject ?? '(no subject)'}`,
    `Message-ID: ${email.headers?.['Message-ID'] ?? `<${email.id}@veyldock>`}`,
    `MIME-Version: 1.0`,
  ]
  if (hasText && hasHtml) {
    headerLines.push(`Content-Type: multipart/alternative; boundary="${boundary}"`)
    return [
      headerLines.join('\r\n'),
      '',
      `--${boundary}`,
      'Content-Type: text/plain; charset=UTF-8',
      '',
      email.bodyText,
      `--${boundary}`,
      'Content-Type: text/html; charset=UTF-8',
      '',
      email.bodyHtml,
      `--${boundary}--`,
    ].join('\r\n')
  }
  if (hasHtml) {
    headerLines.push('Content-Type: text/html; charset=UTF-8')
    return `${headerLines.join('\r\n')}\r\n\r\n${email.bodyHtml}`
  }
  headerLines.push('Content-Type: text/plain; charset=UTF-8')
  return `${headerLines.join('\r\n')}\r\n\r\n${email.bodyText ?? ''}`
}

export function downloadEmailEML(email: Email, filename?: string): void {
  const eml = emailToEml(email)
  const blob = new Blob([eml], { type: 'message/rfc822' })
  const safe = (email.subject ?? 'email').replace(/[/\\?%*:|"<>]/g, '-').slice(0, 60)
  triggerDownload(blob, filename ?? `${safe}.eml`)
}

export async function exportEmailsZIP(emails: Email[], filename = 'inbox.zip'): Promise<void> {
  const JSZip = (await import('jszip')).default
  const zip = new JSZip()
  emails.forEach((email, i) => {
    const idx = String(i + 1).padStart(3, '0')
    const subject = (email.subject ?? 'no-subject').replace(/[/\\?%*:|"<>]/g, '-').slice(0, 60)
    zip.file(`${idx}_${subject}.eml`, emailToEml(email))
  })
  const blob = await zip.generateAsync({ type: 'blob' })
  triggerDownload(blob, filename)
}

export function health(): Promise<Record<string, unknown>> {
  return request(`${BASE}/health`)
}

function enc(s: string): string {
  return encodeURIComponent(s)
}

function triggerDownload(blob: Blob, filename: string): void {
  const url = URL.createObjectURL(blob)
  const a   = document.createElement('a')
  a.href     = url
  a.download = filename
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
  URL.revokeObjectURL(url)
}
