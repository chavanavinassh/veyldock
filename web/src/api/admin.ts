const BASE = '/admin/api'

const AUTH_EXEMPT_PATHS = ['/setup-status', '/setup', '/login', '/logout']

async function req<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'include',
    ...init,
    headers: { 'Content-Type': 'application/json', ...init?.headers },
  })
  if (!res.ok) {
    const body = await res.json().catch(() => ({ error: res.statusText })) as { error?: string; code?: string }
    const isExempt = AUTH_EXEMPT_PATHS.some(p => url.startsWith(`${BASE}${p}`))
    if (!isExempt && typeof window !== 'undefined') {
      if (res.status === 503 && body.code === 'needs_setup') {
        window.location.href = '/admin/setup'
      } else if (res.status === 401) {
        window.location.href = '/admin/login'
      }
    }
    throw new Error(body.error ?? res.statusText)
  }
  return res.json() as Promise<T>
}

export interface AdminStats {
  mailboxes: number
  activeMailboxes: number
  expiredMailboxes: number
  emails: number
  users: number
  domains: string[]
  domainCount: number
  dbDriver?: string
  dbSizeBytes: number
  accessMode: 'public' | 'private'
  version: string
  domain: string
}

export interface AdminMailbox {
  id: string
  userId?: string
  ownerUsername?: string
  address: string
  localPart: string
  domain: string
  label?: string
  notes?: string
  isPaused?: boolean
  isPermanent?: boolean
  expiresAt: string
  createdAt: string
  emailCount: number
}

export interface AdminMailboxList {
  mailboxes: AdminMailbox[]
  total: number
  page: number
  limit: number
}

export interface AdminEmail {
  id: string
  mailboxId: string
  from: string
  to: string
  subject: string
  bodyText: string
  bodyHtml: string
  isRead: boolean
  receivedAt: string
  size: number
}

export interface AdminEmailList {
  emails: AdminEmail[]
  total: number
  page: number
  limit: number
}

export interface LogEntry {
  time: string
  level: string
  msg: string
  attrs?: Record<string, unknown>
}

export interface AdminLogs {
  logs: LogEntry[]
  count: number
}

export interface AdminConfig {
  domain: string
  domains: string[]
  httpPort: number
  smtpPort: number
  mailboxTTL: string
  smtpMaxSizeMB: number
  maxEmailsPerMailbox: number
  starttls: boolean
  redisEnabled: boolean
  logLevel: string
  version: string
  dbDriver?: string
  dbPath: string
  dbSizeBytes: number
  adminEnabled: boolean
  envOverride: boolean
  apiKeySet: boolean
  accessMode: 'public' | 'private'
  signupMode?: 'disabled' | 'invite' | 'open'
  allowPermanent: boolean
  publicBaseUrl?: string
  s3Enabled?: boolean
  backupEnabled?: boolean
  trustedProxies: string[]
  smtpHeloHost?: string
  imapEnabled?: boolean
  imapPort?: number
  pop3Enabled?: boolean
  pop3Port?: number
  submissionEnabled?: boolean
  submissionPort?: number
  submissionsEnabled?: boolean
  submissionsPort?: number
  rateLimit: string
}

export interface SetupStatus {
  needsSetup: boolean
  authenticated?: boolean
  envOverride: boolean
  requiresSetupToken: boolean
  accessMode?: 'public' | 'private'
  signupMode?: 'disabled' | 'invite' | 'open'
  defaultDomain?: string
}

export interface AdminUser {
  id: string
  username: string
  displayName: string
  email?: string
  role: 'admin' | 'user'
  isActive: boolean
  maxMailboxes: number
  allowedDomains: string[]
  createdAt: string
  updatedAt: string
  lastLoginAt?: string
  activeMailboxes: number
  totalMailboxes: number
}

export interface AdminUserList {
  users: AdminUser[]
  total: number
  page: number
  limit: number
}

export interface AdminDomain {
  id: string
  domain: string
  isEnabled: boolean
  isDefault: boolean
  catchAll: boolean
  catchAllUserId?: string
  catchAllUsername?: string
  source: 'env' | 'db'
  notes?: string
  createdAt: string
  mailboxCount: number
  dkimEnabled?: boolean
  dkimSelector?: string
  dkimPublicKey?: string
  dkimTxtRecord?: string
  dkimHasKey?: boolean
  dkimCreatedAt?: string
}

export interface TXTDiagnostic {
  found: boolean
  valid: boolean
  recordName: string
  record?: string
  recommended: string
  warnings?: string[]
}

export interface DKIMDiagnostic {
  configured: boolean
  enabled: boolean
  selector: string
  recordName: string
  found: boolean
  matchesKey: boolean
  foundRecord?: string
  recommended?: string
  warnings?: string[]
}

export interface DNSCheckResult {
  domain: string
  ready: boolean
  outboundReady?: boolean
  mxRecords: { host: string; pref: number; addresses: string[] }[]
  aRecords: string[]
  spf?: TXTDiagnostic
  dkim?: DKIMDiagnostic
  dmarc?: TXTDiagnostic
  warnings: string[]
  checkedAt: string
}

export interface AdminSmtpRelay {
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

export interface OutboundQueueJob {
  id: string
  kind: 'email' | 'submission' | 'forward' | 'alert'
  userId?: string
  mailboxId?: string
  fromAddress: string
  envelopeFrom: string
  recipients: string[]
  subject: string
  deliveryMode: 'relay' | 'direct_mx'
  status: 'pending' | 'processing' | 'sent' | 'failed'
  attempts: number
  maxAttempts: number
  lastError?: string
  nextRunAt: string
  createdAt: string
  updatedAt: string
}

export interface OutboundQueueStats {
  pending: number
  processing: number
  sent: number
  failed: number
}

export interface OutboundQueueResponse {
  jobs: OutboundQueueJob[]
  total: number
  stats: OutboundQueueStats
}

export interface AdminSettings {
  accessMode: 'public' | 'private'
  signupMode?: 'disabled' | 'invite' | 'open'
  allowPermanent: boolean
}

export interface AdminInvite {
  id: string
  tokenPrefix: string
  email?: string
  role: 'admin' | 'user'
  maxMailboxes: number
  allowedDomains: string[]
  maxUses: number
  usesCount: number
  createdBy?: string
  expiresAt: string
  createdAt: string
  lastUsedAt?: string
}

export interface AdminSpamSettings {
  rateLimitPerMin: number
  rblMode: 'off' | 'tag' | 'reject'
  rblServers: string[]
  rspamdUrl: string
  hasRspamdPassword?: boolean
  rspamdRejectScore: number
}

export interface AdminS3Config {
  enabled: boolean
  endpoint: string
  region: string
  bucket: string
  accessKey: string
  hasSecret: boolean
  prefix: string
  pathStyle: boolean
}

export interface AdminBackupSettings {
  schedule: 'off' | 'hourly' | 'daily' | 'weekly'
  keepLast: number
  uploadS3: boolean
  lastRunAt?: string
}

export interface AdminBackupInfo {
  filename: string
  sizeBytes: number
  createdAt: string
  driver?: string
  s3Key?: string
}

export interface AdminBackupsResponse {
  settings: AdminBackupSettings
  backups: AdminBackupInfo[]
  s3Available: boolean
}

export const adminApi = {
  setupStatus: () =>
    req<SetupStatus>(`${BASE}/setup-status`),

  setup: (payload: {
    setupToken?: string
    username?: string
    password: string
    confirmPassword: string
    accessMode?: 'public' | 'private'
    signupMode?: 'disabled' | 'invite' | 'open'
    initialDomain?: string
  }) =>
    req<{ status: string; username?: string }>(`${BASE}/setup`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  login: (password: string, username?: string) =>
    req<{ status: string; username?: string }>(`${BASE}/login`, {
      method: 'POST',
      body: JSON.stringify({ username: username || '', password }),
    }),

  logout: () =>
    req<{ status: string }>(`${BASE}/logout`, { method: 'POST' }),

  stats: () =>
    req<AdminStats>(`${BASE}/stats`),

  mailboxes: (page = 1, limit = 50) =>
    req<AdminMailboxList>(`${BASE}/mailboxes?page=${page}&limit=${limit}`),

  mailboxEmails: (mailboxId: string, page = 1, limit = 20) =>
    req<AdminEmailList>(`${BASE}/mailboxes/${mailboxId}/emails?page=${page}&limit=${limit}`),

  purgeMailbox: (id: string) =>
    req<{ status: string }>(`${BASE}/mailboxes/${id}`, { method: 'DELETE' }),

  purgeExpired: () =>
    req<{ purged: number }>(`${BASE}/purge-expired`, { method: 'POST' }),

  vacuum: () =>
    req<{ status: string; dbSizeBytes: number }>(`${BASE}/vacuum`, { method: 'POST' }),

  logs: (n = 200) =>
    req<AdminLogs>(`${BASE}/logs?n=${n}`),

  config: () =>
    req<AdminConfig>(`${BASE}/config`),

  changePassword: (currentPassword: string, newPassword: string, confirmPassword: string) =>
    req<{ status: string }>(`${BASE}/change-password`, {
      method: 'POST',
      body: JSON.stringify({ currentPassword, newPassword, confirmPassword }),
    }),

  // Users
  users: (q = '', role = 'all', page = 1, limit = 50) =>
    req<AdminUserList>(`${BASE}/users?q=${encodeURIComponent(q)}&role=${encodeURIComponent(role)}&page=${page}&limit=${limit}`),

  createUser: (payload: {
    username: string
    displayName?: string
    email?: string
    password: string
    role: 'admin' | 'user'
    isActive?: boolean
    maxMailboxes?: number
    allowedDomains?: string[]
  }) =>
    req<AdminUser>(`${BASE}/users`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  updateUser: (
    id: string,
    payload: {
      displayName?: string
      email?: string
      role?: 'admin' | 'user'
      isActive?: boolean
      maxMailboxes?: number
      allowedDomains?: string[]
      newPassword?: string
    },
  ) =>
    req<AdminUser>(`${BASE}/users/${id}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  deleteUser: (id: string) =>
    req<{ status: string }>(`${BASE}/users/${id}`, { method: 'DELETE' }),

  // Domains
  domains: () =>
    req<{ domains: AdminDomain[] }>(`${BASE}/domains`),

  createDomain: (payload: { domain: string; catchAll?: boolean; isDefault?: boolean; notes?: string }) =>
    req<AdminDomain>(`${BASE}/domains`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  updateDomain: (
    domain: string,
    payload: { isEnabled: boolean; catchAll: boolean; catchAllUserId?: string; isDefault: boolean; notes?: string },
  ) =>
    req<{ status: string }>(`${BASE}/domains/${encodeURIComponent(domain)}`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  deleteDomain: (domain: string) =>
    req<{ status: string }>(`${BASE}/domains/${encodeURIComponent(domain)}`, { method: 'DELETE' }),

  verifyDomain: (domain: string) =>
    req<DNSCheckResult>(`${BASE}/domains/${encodeURIComponent(domain)}/verify`, { method: 'POST' }),

  generateDomainDkim: (domain: string, selector = 'veyldock', enabled = true) =>
    req<{ domain: AdminDomain }>(`${BASE}/domains/${encodeURIComponent(domain)}/dkim`, {
      method: 'POST',
      body: JSON.stringify({ selector, enabled }),
    }),

  toggleDomainDkim: (domain: string, enabled: boolean) =>
    req<{ domain: AdminDomain }>(`${BASE}/domains/${encodeURIComponent(domain)}/dkim`, {
      method: 'PATCH',
      body: JSON.stringify({ enabled }),
    }),

  // Settings
  settings: () =>
    req<AdminSettings>(`${BASE}/settings`),

  updateSettings: (payload: Partial<AdminSettings>) =>
    req<AdminSettings>(`${BASE}/settings`, {
      method: 'PATCH',
      body: JSON.stringify(payload),
    }),

  smtpRelay: () =>
    req<{ relay: AdminSmtpRelay }>(`${BASE}/smtp-relay`),

  upsertSmtpRelay: (payload: {
    host: string
    port: number
    username: string
    password?: string
    clearPassword?: boolean
    encryption: 'starttls' | 'tls' | 'none'
    deliveryMode?: 'relay' | 'direct_mx'
    fromAddress?: string
    fromName?: string
    enabled: boolean
    allowUsers: boolean
  }) =>
    req<{ relay: AdminSmtpRelay }>(`${BASE}/smtp-relay`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),

  testSmtpRelay: (to: string) =>
    req<{ status: string; mode?: string; messageId: string }>(`${BASE}/smtp-relay/test`, {
      method: 'POST',
      body: JSON.stringify({ to }),
    }),

  outboundQueue: (status = 'all', page = 1, limit = 25) =>
    req<OutboundQueueResponse>(`${BASE}/outbound-queue?status=${encodeURIComponent(status)}&page=${page}&limit=${limit}`),

  retryOutboundJob: (id: string) =>
    req<{ status: string }>(`${BASE}/outbound-queue/${encodeURIComponent(id)}/retry`, {
      method: 'POST',
    }),

  deleteOutboundJob: (id: string) =>
    req<{ status: string }>(`${BASE}/outbound-queue/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  // Invite Links
  invites: () =>
    req<{ invites: AdminInvite[] }>(`${BASE}/invites`),

  createInvite: (payload: {
    email?: string
    role?: 'admin' | 'user'
    maxMailboxes?: number
    allowedDomains?: string[]
    maxUses?: number
    expiresInHours?: number
  }) =>
    req<{ invite: AdminInvite; token: string; inviteUrl: string }>(`${BASE}/invites`, {
      method: 'POST',
      body: JSON.stringify(payload),
    }),

  deleteInvite: (id: string) =>
    req<{ status: string }>(`${BASE}/invites/${encodeURIComponent(id)}`, {
      method: 'DELETE',
    }),

  // Spam Filtering & Rate Limiting
  spamSettings: () =>
    req<{ settings: AdminSpamSettings }>(`${BASE}/spam`),

  updateSpamSettings: (payload: {
    rateLimitPerMin: number
    rblMode: 'off' | 'tag' | 'reject'
    rblServers: string[]
    rspamdUrl: string
    rspamdPassword?: string
    keepRspamdPassword?: boolean
    rspamdRejectScore: number
  }) =>
    req<{ settings: AdminSpamSettings }>(`${BASE}/spam`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),

  // S3 Object Storage
  s3Status: () =>
    req<{ s3: AdminS3Config }>(`${BASE}/storage/s3`),

  testS3Connection: () =>
    req<{ status: string }>(`${BASE}/storage/s3/test`, { method: 'POST' }),

  // Scheduled Backups
  backups: () =>
    req<AdminBackupsResponse>(`${BASE}/backups`),

  updateBackupSettings: (payload: {
    schedule: 'off' | 'hourly' | 'daily' | 'weekly'
    keepLast: number
    uploadS3: boolean
  }) =>
    req<{ settings: AdminBackupSettings }>(`${BASE}/backups/settings`, {
      method: 'PUT',
      body: JSON.stringify(payload),
    }),

  createBackupNow: () =>
    req<{ backup: AdminBackupInfo }>(`${BASE}/backups`, { method: 'POST' }),

  downloadBackupUrl: (filename: string) =>
    `${BASE}/backups/${encodeURIComponent(filename)}/download`,

  deleteBackup: (filename: string) =>
    req<{ status: string }>(`${BASE}/backups/${encodeURIComponent(filename)}`, {
      method: 'DELETE',
    }),
}
