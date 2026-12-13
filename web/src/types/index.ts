export interface Mailbox {
  id: string
  userId?: string
  address: string
  localPart: string
  domain: string
  label?: string
  notes?: string
  signature?: string
  isPaused?: boolean
  isPermanent?: boolean
  accessRole?: 'owner' | 'editor' | 'viewer'
  ownerUsername?: string
  sharedCount?: number
  expiresAt: string
  createdAt: string
}

export interface MailboxMember {
  mailboxId: string
  userId: string
  username: string
  displayName?: string
  role: 'editor' | 'viewer'
  addedAt: string
}

export interface Attachment {
  id: string
  emailId: string
  filename: string
  contentType: string
  size: number
  contentId?: string
  isInline?: boolean
}

export interface Email {
  id: string
  mailboxId: string
  mailboxLabel?: string
  from: string
  to: string
  subject: string
  bodyText: string
  bodyHtml: string
  headers: Record<string, string>
  size: number
  isRead: boolean
  isStarred?: boolean
  isArchived?: boolean
  isTrashed?: boolean
  isSent?: boolean
  tags?: string[]
  messageId?: string
  threadId?: string
  trashedAt?: string
  autoDeleteAt?: string
  receivedAt: string
  attachments?: Attachment[]
}

export interface EmailFlagsPatch {
  isRead?: boolean
  isStarred?: boolean
  isArchived?: boolean
  isTrashed?: boolean
  isSent?: boolean
  tags?: string[]
  addTag?: string
  removeTag?: string
}

export type BulkEmailAction =
  | 'read'
  | 'unread'
  | 'star'
  | 'unstar'
  | 'archive'
  | 'unarchive'
  | 'trash'
  | 'untrash'
  | 'tag'
  | 'untag'
  | 'delete'

export interface EmailListItem extends Email {}

export interface DraftAttachment {
  id: string
  filename: string
  contentType: string
  size: number
  dataBase64: string
}

export interface Draft {
  id: string
  userId?: string
  mailboxId?: string
  fromAddress: string
  mode: 'compose' | 'reply' | 'forward'
  to: string[]
  cc: string[]
  bcc: string[]
  subject: string
  bodyText: string
  bodyHtml: string
  replyToEmailId?: string
  forwardEmailId?: string
  includeAttachments: boolean
  attachments?: DraftAttachment[]
  createdAt?: string
  updatedAt: string
}

export interface ContactSuggestion {
  email: string
  name?: string
  lastUsedAt?: string
}

export interface AuthUser {
  id: string
  username: string
  displayName: string
  email?: string
  role: 'admin' | 'user'
  maxMailboxes: number
  allowedDomains: string[]
  isEnvAdmin?: boolean
}

export type SignupMode = 'disabled' | 'invite' | 'open'

export interface PasskeyCredential {
  id: string
  userId: string
  name: string
  credentialId: string
  algorithm: number
  signCount: number
  transports?: string[]
  createdAt: string
  lastUsedAt?: string
}

export interface SecurityOverview {
  totpEnabled: boolean
  recoveryCount: number
  passkeys: PasskeyCredential[]
}

export interface InviteCheckResult {
  valid: boolean
  email?: string
  role: 'admin' | 'user'
  maxMailboxes: number
  allowedDomains: string[]
  expiresAt: string
}

export interface LoginResult {
  status: 'ok' | 'mfa_required'
  user?: AuthUser
  mfaToken?: string
  methods?: {
    totp: boolean
    passkey: boolean
  }
}

export interface AuthState {
  authenticated: boolean
  accessMode: 'public' | 'private'
  signupMode?: SignupMode
  setupRequired: boolean
  allowPermanent: boolean
  user?: AuthUser
}

export interface PublicConfig {
  version: string
  httpPort: number
  smtpPort: number
  smtpDomain: string
  domains: string[]
  smtpMaxSizeMB: number
  smtpStartTLS: boolean
  maxAttachmentSizeMB: number
  maxTotalAttachmentMB: number
  maxBodyKB: number
  maxEmailsPerMailbox: number
  dbDriver?: string
  databasePath?: string
  mailboxTTL: string
  accessMode: 'public' | 'private'
  signupMode?: SignupMode
  allowPermanent: boolean
  adminEnabled: boolean
  apiKeyEnabled: boolean
  redisEnabled: boolean
  s3Enabled?: boolean
  backupEnabled?: boolean
  outboundEnabled?: boolean
  imapEnabled?: boolean
  imapPort?: number
  pop3Enabled?: boolean
  pop3Port?: number
  submissionEnabled?: boolean
  submissionPort?: number
  submissionsEnabled?: boolean
  submissionsPort?: number
  mailBridgeTls?: boolean
}

export interface AppPassword {
  id: string
  name: string
  tokenPrefix: string
  createdAt: string
  lastUsedAt?: string
}

export interface SMTPRelayConfig {
  id: string
  host: string
  port: number
  username: string
  hasPassword: boolean
  encryption: 'starttls' | 'tls' | 'none'
  deliveryMode?: 'relay' | 'direct_mx'
  fromAddress: string
  fromName: string
  enabled: boolean
  allowUsers: boolean
  updatedAt?: string
}

export interface ForwardingRule {
  id: string
  userId: string
  mailboxId?: string
  name: string
  matchFrom: string
  matchSubject: string
  targetAddress: string
  enabled: boolean
  createdAt: string
}

export type NotificationChannelType = 'ntfy' | 'telegram' | 'discord' | 'webhook'

export interface NotificationChannel {
  id: string
  mailboxId?: string
  type: NotificationChannelType
  name: string
  otpOnly: boolean
  enabled: boolean
  serverUrl?: string
  topic?: string
  chatId?: string
  targetHint?: string
  hasSecret: boolean
  createdAt: string
}

export interface BlockedSender {
  id: string
  userId: string
  mailboxId?: string
  pattern: string
  createdAt: string
}

export type EmailRuleAction = 'archive' | 'delete_after' | 'star' | 'keep' | 'tag'

export interface EmailRule {
  id: string
  userId: string
  mailboxId?: string
  name: string
  matchFrom: string
  matchSubject: string
  matchOtp: boolean
  matchNewsletter: boolean
  action: EmailRuleAction
  tagName?: string
  deleteAfterMins: number
  enabled: boolean
  createdAt: string
}

export type WSEventType =
  | 'new_email'
  | 'email_read'
  | 'email_update'
  | 'email_delete'
  | 'heartbeat'
  | 'subscribed'
  | 'error'

export interface WSMessage {
  type: WSEventType
  email?: Email
  emailId?: string
  emailIds?: string[]
  flags?: EmailFlagsPatch
  mailbox?: string
  error?: string
}
