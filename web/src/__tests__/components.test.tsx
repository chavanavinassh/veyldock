import { createRef } from 'react'
import { describe, it, expect, vi, beforeEach } from 'vitest'
import { render, screen, fireEvent, waitFor } from '@testing-library/react'
import { AppBar } from '@/components/AppBar'
import { AliasDialog } from '@/components/AliasDialog'
import { ComposeDialog } from '@/components/ComposeDialog'
import { DraftList } from '@/components/DraftList'
import { EmailDetail } from '@/components/EmailDetail'
import { QuickAliasDialog } from '@/components/QuickAliasDialog'
import { MailClientsSection } from '@/components/settings/MailClientsSection'
import { Security2FASection } from '@/components/settings/Security2FASection'
import { DomainsTab } from '@/components/admin/DomainsTab'
import { InvitesCard } from '@/components/admin/InvitesCard'
import { SecurityInfraSection } from '@/components/admin/SecurityInfraSection'
import { SmtpRelayCard } from '@/components/admin/SmtpRelayCard'
import InboxPage from '@/pages/InboxPage'
import AdminDashboard from '@/pages/AdminDashboard'
import AdminLogin from '@/pages/AdminLogin'
import AdminSetup from '@/pages/AdminSetup'
import UserLogin from '@/pages/UserLogin'
import QRCode from 'qrcode'
import * as apiClient from '@/api/client'
import { adminApi } from '@/api/admin'
import type { Email, Mailbox } from '@/types'

const mockLogin = vi.fn()
const mockRefresh = vi.fn()

vi.mock('@/contexts/ThemeContext', () => ({
  useTheme: () => ({
    theme: 'dark',
    setTheme: vi.fn(),
  }),
}))

vi.mock('@/contexts/AuthContext', () => ({
  useAuth: () => ({
    auth: {
      authenticated: true,
      accessMode: 'private',
      signupMode: 'open',
      setupRequired: false,
      allowPermanent: true,
      user: {
        id: 'u1',
        username: 'avi',
        displayName: 'Avi',
        role: 'user',
        maxMailboxes: 0,
        allowedDomains: [],
      },
    },
    config: {
      version: '1.1.0',
      httpPort: 8080,
      smtpPort: 2525,
      smtpDomain: 'mail.example.com',
      domains: ['mail.example.com'],
      smtpMaxSizeMB: 25,
      smtpStartTLS: false,
      maxAttachmentSizeMB: 25,
      maxTotalAttachmentMB: 50,
      maxBodyKB: 512,
      maxEmailsPerMailbox: 200,
      mailboxTTL: '24h',
      accessMode: 'private',
      signupMode: 'open',
      allowPermanent: true,
      adminEnabled: true,
      apiKeyEnabled: false,
      redisEnabled: false,
      outboundEnabled: true,
      imapEnabled: true,
      imapPort: 1143,
      pop3Enabled: true,
      pop3Port: 1110,
      submissionEnabled: true,
      submissionPort: 587,
      mailBridgeTls: false,
    },
    loading: false,
    refresh: mockRefresh,
    login: mockLogin,
    logout: vi.fn(),
    saveApiKey: vi.fn(),
  }),
}))

beforeEach(() => {
  vi.restoreAllMocks()
  mockLogin.mockReset()
  mockRefresh.mockReset()

  if (!HTMLDialogElement.prototype.showModal) {
    HTMLDialogElement.prototype.showModal = function showModal() {
      this.setAttribute('open', '')
    }
  }
  if (!HTMLDialogElement.prototype.close) {
    HTMLDialogElement.prototype.close = function close() {
      this.removeAttribute('open')
    }
  }

  Object.defineProperty(navigator, 'clipboard', {
    configurable: true,
    value: { writeText: vi.fn().mockResolvedValue(undefined) },
  })
})

describe('EmailDetail rich viewing', () => {
  it('previews .ics calendar invite inline and supports Print button', async () => {
    const icsSample = [
      'BEGIN:VCALENDAR',
      'BEGIN:VEVENT',
      'UID:ev1',
      'SUMMARY:Design Sync',
      'DTSTART:20261215T090000Z',
      'LOCATION:Zoom',
      'END:VEVENT',
      'END:VCALENDAR',
    ].join('\r\n')

    vi.spyOn(apiClient, 'fetchAttachmentBlob').mockResolvedValue({
      type: 'text/calendar',
      text: async () => icsSample,
    } as unknown as Blob)

    const email: Email = {
      id: 'e1',
      mailboxId: 'mb1',
      from: 'Alice <alice@example.com>',
      to: 'avi@mail.example.com',
      subject: 'Meeting Invite',
      bodyText: 'Join us',
      bodyHtml: '<p>Join us</p>',
      headers: { 'Message-ID': '<m1@example.com>' },
      size: 120,
      isRead: true,
      tags: ['Important'],
      receivedAt: '2026-12-10T10:00:00Z',
      attachments: [
        { id: 'att1', emailId: 'e1', filename: 'invite.ics', contentType: 'text/calendar', size: 180 },
      ],
    }

    const reply: Email = {
      ...email,
      id: 'e2',
      from: 'Bob <bob@example.com>',
      subject: 'Re: Meeting Invite',
      receivedAt: '2026-12-10T11:00:00Z',
    }

    render(
      <EmailDetail
        email={email}
        mailboxAddress="avi@mail.example.com"
        onDelete={vi.fn()}
        onClose={vi.fn()}
        threadEmails={[email, reply]}
        onSelectThreadMessage={vi.fn()}
      />,
    )

    expect(screen.getByText('Conversation (2 messages)')).toBeInTheDocument()
    expect(screen.getByText('Important')).toBeInTheDocument()

    // Click inline attachment preview button
    fireEvent.click(screen.getByTitle(/Preview invite\.ics/))
    await waitFor(() => {
      expect(screen.getByText('Design Sync')).toBeInTheDocument()
      expect(screen.getByText('Zoom')).toBeInTheDocument()
    })

    // Click Print / Save as PDF triggers offscreen iframe mount
    fireEvent.click(screen.getByRole('button', { name: /Print or save email as PDF/i }))
    const printFrame = document.querySelector('iframe[sandbox="allow-same-origin allow-modals"]')
    expect(printFrame).not.toBeNull()
    printFrame?.remove()
  })
})

describe('QuickAliasDialog', () => {
  it('generates github.<rand>@domain alias on submit and copies it to clipboard', async () => {
    const created: Mailbox = {
      id: 'mb-new',
      address: 'github.a1b2@mail.example.com',
      localPart: 'github.a1b2',
      domain: 'mail.example.com',
      label: 'github.com',
      isPermanent: true,
      createdAt: '2026-12-10T10:00:00Z',
      expiresAt: '2126-12-10T10:00:00Z',
    }
    const onCreateAlias = vi.fn().mockResolvedValue(created)

    render(
      <QuickAliasDialog
        open={true}
        initialSite="github.com"
        defaultTTLHours={24}
        onCreateAlias={onCreateAlias}
        onClose={vi.fn()}
      />,
    )

    const localInput = screen.getByLabelText('Alias local part') as HTMLInputElement
    expect(localInput.value).toMatch(/^github\.[a-z0-9]{4}$/)

    fireEvent.click(screen.getByRole('button', { name: /Create & Copy/i }))

    await waitFor(() => {
      expect(onCreateAlias).toHaveBeenCalledTimes(1)
      expect(screen.getByText('github.a1b2@mail.example.com')).toBeInTheDocument()
    })
    expect(navigator.clipboard.writeText).toHaveBeenCalledWith('github.a1b2@mail.example.com')
  })
})

describe('MailClientsSection', () => {
  it('shows IMAP/POP3 ports and manages app passwords', async () => {
    vi.spyOn(apiClient, 'listAppPasswords').mockResolvedValue({
      appPasswords: [
        { id: 'ap1', name: 'Apple Mail', tokenPrefix: 'mt_old1234', createdAt: '2026-12-01T00:00:00Z' },
      ],
    })
    vi.spyOn(apiClient, 'createAppPassword').mockResolvedValue({
      appPassword: { id: 'ap2', name: 'Thunderbird', tokenPrefix: 'mt_new5678', createdAt: '2026-12-10T00:00:00Z' },
      token: 'mt_new5678secret999',
    })
    vi.spyOn(apiClient, 'deleteAppPassword').mockResolvedValue({ status: 'ok' })

    render(<MailClientsSection />)

    expect(screen.getByText('IMAP :1143')).toBeInTheDocument()
    expect(screen.getByText('POP3 :1110')).toBeInTheDocument()
    expect(screen.getByText('SMTP :587')).toBeInTheDocument()

    await waitFor(() => {
      expect(screen.getByText('Apple Mail')).toBeInTheDocument()
    })

    fireEvent.change(screen.getByLabelText('New app password name'), { target: { value: 'Thunderbird' } })
    fireEvent.click(screen.getByRole('button', { name: /Generate/i }))

    await waitFor(() => {
      expect(screen.getByText('mt_new5678secret999')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByLabelText('Revoke app password Apple Mail'))
    await waitFor(() => {
      expect(apiClient.deleteAppPassword).toHaveBeenCalledWith('ap1')
      expect(screen.queryByText('Apple Mail')).not.toBeInTheDocument()
    })
  })
})

describe('Responsive AppBar & EmailDetail empty state', () => {
  it('renders AppBar drawer toggle and quick action triggers cleanly', () => {
    const onMenuToggle = vi.fn()
    const onCompose = vi.fn()
    const onQuickAlias = vi.fn()
    const mailbox: Mailbox = {
      id: 'mb-1',
      address: 'shop.12ab@mail.example.com',
      localPart: 'shop.12ab',
      domain: 'mail.example.com',
      label: 'Shopping',
      isPermanent: true,
      createdAt: '2026-12-10T10:00:00Z',
      expiresAt: '2126-12-10T10:00:00Z',
    }

    render(
      <AppBar
        activeMailbox={mailbox}
        wsConnected={true}
        toolbarCopied={false}
        onCopyAddress={vi.fn()}
        onQROpen={vi.fn()}
        onRefresh={vi.fn()}
        onDeleteMailbox={vi.fn()}
        searchQuery=""
        onSearchChange={vi.fn()}
        searchRef={createRef<HTMLInputElement>()}
        onMenuToggle={onMenuToggle}
        menuOpen={false}
        navDrawerId="veyldock-nav-drawer"
        onCompose={onCompose}
        onQuickAlias={onQuickAlias}
      />,
    )

    expect(screen.getByRole('banner')).toBeInTheDocument()
    const menuBtn = screen.getByRole('button', { name: 'Open navigation menu' })
    expect(menuBtn).toHaveAttribute('aria-controls', 'veyldock-nav-drawer')
    expect(menuBtn).toHaveAttribute('aria-expanded', 'false')

    fireEvent.click(menuBtn)
    expect(onMenuToggle).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: 'Quick alias generator' }))
    expect(onQuickAlias).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: 'Compose new email' }))
    expect(onCompose).toHaveBeenCalledTimes(1)
  })

  it('renders EmailDetail empty state with active alias and quick triggers', () => {
    const onCopy = vi.fn()
    const onQuickAlias = vi.fn()
    const onCompose = vi.fn()

    render(
      <EmailDetail
        email={null}
        mailboxAddress="shop.12ab@mail.example.com"
        onDelete={vi.fn()}
        onClose={vi.fn()}
        onCopyAddress={onCopy}
        onQuickAlias={onQuickAlias}
        onCompose={onCompose}
      />,
    )

    expect(screen.getByText('shop.12ab@mail.example.com')).toBeInTheDocument()
    fireEvent.click(screen.getByRole('button', { name: /Copy/i }))
    expect(onCopy).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: /Quick Alias/i }))
    expect(onQuickAlias).toHaveBeenCalledTimes(1)

    fireEvent.click(screen.getByRole('button', { name: /Compose/i }))
    expect(onCompose).toHaveBeenCalledTimes(1)
  })
})

describe('Full Page Layout, Drawer & Secondary Route Checks', () => {
  it('renders InboxPage landmarks, drawer state transitions, and email detail flow cleanly', async () => {
    class MockWS {
      onopen: (() => void) | null = null
      onmessage: ((e: MessageEvent) => void) | null = null
      onclose: (() => void) | null = null
      onerror: (() => void) | null = null
      close() {}
      send() {}
    }
    vi.stubGlobal('WebSocket', MockWS)
    if (!HTMLElement.prototype.scrollIntoView) {
      HTMLElement.prototype.scrollIntoView = vi.fn()
    } else {
      vi.spyOn(HTMLElement.prototype, 'scrollIntoView').mockImplementation(() => {})
    }

    const mb: Mailbox = {
      id: 'mb-1',
      address: 'shop.8k2@mail.example.com',
      localPart: 'shop.8k2',
      domain: 'mail.example.com',
      label: 'Shopping',
      isPermanent: true,
      createdAt: '2026-12-10T10:00:00Z',
      expiresAt: '2126-12-10T10:00:00Z',
    }
    const em: Email = {
      id: 'em-1',
      mailboxId: 'mb-1',
      from: 'GitHub <noreply@github.com>',
      to: 'shop.8k2@mail.example.com',
      subject: 'Your OTP is 492817',
      bodyText: 'Code: 492817',
      bodyHtml: '<p>Code: <strong>492817</strong></p>',
      headers: { 'Message-ID': '<m1@github.com>' },
      size: 400,
      isRead: false,
      receivedAt: '2026-12-13T09:00:00Z',
      attachments: [],
    }

    vi.spyOn(apiClient, 'listMyMailboxes').mockResolvedValue({ mailboxes: [mb] })
    vi.spyOn(apiClient, 'listEmails').mockResolvedValue({ emails: [em], total: 1 })
    vi.spyOn(apiClient, 'listAllMyEmails').mockResolvedValue({ emails: [em], total: 1 })
    vi.spyOn(apiClient, 'listDrafts').mockResolvedValue({ drafts: [] })
    vi.spyOn(apiClient, 'markEmailRead').mockResolvedValue(undefined)

    render(<InboxPage />)

    // Semantic layout landmarks
    expect(screen.getByRole('banner')).toBeInTheDocument()
    expect(screen.getByRole('main')).toBeInTheDocument()
    expect(screen.getByRole('complementary', { name: 'VeylDock sidebar' })).toBeInTheDocument()
    expect(screen.getByRole('contentinfo')).toBeInTheDocument()

    // Wait for emails to load cleanly
    await waitFor(() => {
      expect(screen.getByText('Your OTP is 492817')).toBeInTheDocument()
    })

    // Drawer open / close & Escape dismissal
    const toggleBtn = screen.getByRole('button', { name: 'Open navigation menu' })
    expect(toggleBtn).toHaveAttribute('aria-expanded', 'false')
    fireEvent.click(toggleBtn)
    expect(screen.getByRole('button', { name: 'Close navigation menu' })).toHaveAttribute('aria-expanded', 'true')
    expect(screen.getByRole('button', { name: 'Close sidebar' })).toBeInTheDocument()
    fireEvent.keyDown(window, { key: 'Escape' })
    expect(screen.getByRole('button', { name: 'Open navigation menu' })).toHaveAttribute('aria-expanded', 'false')

    // Selecting an email reveals EmailDetail header action bar and Back control
    fireEvent.click(screen.getByText('Your OTP is 492817'))
    await waitFor(() => {
      expect(screen.getByRole('button', { name: 'Back to inbox' })).toBeInTheDocument()
      expect(screen.getByRole('heading', { name: 'Your OTP is 492817' })).toBeInTheDocument()
    })

    vi.unstubAllGlobals()
  }, 15000)

  it('renders AdminDashboard landmarks and overview tabs cleanly', async () => {
    vi.spyOn(adminApi, 'stats').mockResolvedValue({
      mailboxes: 3, activeMailboxes: 3, expiredMailboxes: 0, emails: 12,
      users: 2, domains: ['mail.example.com'], domainCount: 1, dbDriver: 'postgres',
      dbSizeBytes: 102400, accessMode: 'private', version: '1.2.0', domain: 'mail.example.com',
    })
    vi.spyOn(adminApi, 'mailboxes').mockResolvedValue({ mailboxes: [], total: 0, page: 1, limit: 50 })
    vi.spyOn(adminApi, 'logs').mockResolvedValue({ logs: [], count: 0 })
    vi.spyOn(adminApi, 'config').mockResolvedValue({
      domain: 'mail.example.com', domains: ['mail.example.com'],
      httpPort: 8080, smtpPort: 25, mailboxTTL: '24h', smtpMaxSizeMB: 25, maxEmailsPerMailbox: 200,
      starttls: false, redisEnabled: false, logLevel: 'info', version: '1.2.0',
      dbPath: '/data/veyldock.db', dbSizeBytes: 102400, adminEnabled: true, envOverride: false,
      apiKeySet: false, accessMode: 'private', allowPermanent: true, trustedProxies: [], rateLimit: '60/min',
    })

    render(<AdminDashboard />)

    expect(screen.getByRole('banner')).toBeInTheDocument()
    expect(screen.getByRole('navigation', { name: 'Admin sections' })).toBeInTheDocument()
    expect(screen.getByRole('main')).toBeInTheDocument()

    await waitFor(() => {
      expect(screen.getByText('/ Admin')).toBeInTheDocument()
      expect(screen.getByText('postgres')).toBeInTheDocument()
      expect(screen.getAllByText('1.2.0').length).toBeGreaterThanOrEqual(1)
      expect(screen.getByText('Total Mailboxes')).toBeInTheDocument()
    })
  })

  it('renders UserLogin centered card cleanly', () => {
    render(<UserLogin />)
    expect(screen.getByRole('heading', { name: 'Sign in to VeylDock' })).toBeInTheDocument()
    expect(screen.getByLabelText(/Switch theme/i)).toBeInTheDocument()
  })

  it('supports CC/BCC, signature insertion, rich/plain toggle, attachments, and DraftList in ComposeDialog', async () => {
    const mb: Mailbox = {
      id: 'mb-sig',
      address: 'support@mail.example.com',
      localPart: 'support',
      domain: 'mail.example.com',
      label: 'Support',
      signature: 'Best regards,\nSupport Team',
      isPermanent: true,
      createdAt: '2026-12-10T10:00:00Z',
      expiresAt: '2126-12-10T10:00:00Z',
    }
    const sendSpy = vi.spyOn(apiClient, 'sendEmail').mockResolvedValue({
      status: 'sent',
      messageId: '<msg-1@mail.example.com>',
      from: 'support@mail.example.com',
      to: 'client@partner.org',
      email: {
        id: 'sent-1',
        mailboxId: 'mb-sig',
        from: 'Support <support@mail.example.com>',
        to: 'client@partner.org',
        subject: 'Hello Client',
        bodyText: 'Hi there',
        bodyHtml: '<p>Hi there</p>',
        headers: { Cc: 'lead@partner.org' },
        size: 120,
        isRead: true,
        isSent: true,
        receivedAt: '2026-12-13T10:00:00Z',
      },
    })
    const onSent = vi.fn()
    const onClose = vi.fn()

    render(
      <ComposeDialog
        open={true}
        mode="compose"
        tabs={[{ id: 'mb-sig', mailbox: mb, emails: [], loading: false, wsConnected: true }]}
        defaultFromAddress="support@mail.example.com"
        outboundEnabled={true}
        isSignedInAccount={false}
        localContacts={[{ email: 'client@partner.org', name: 'Client' }]}
        onOpenSettings={vi.fn()}
        onClose={onClose}
        onSent={onSent}
      />,
    )

    // Alias signature is auto-inserted into the rich composer
    const textbox = screen.getByRole('textbox', { name: 'Message body' })
    await waitFor(() => {
      expect(textbox.innerHTML).toContain('Support Team')
    })

    // Expand Cc & Bcc fields
    fireEvent.click(screen.getByRole('button', { name: 'Cc' }))
    fireEvent.click(screen.getByRole('button', { name: 'Bcc' }))

    const toInput = screen.getByRole('combobox', { name: /^To/i })
    fireEvent.change(toInput, { target: { value: 'client@partner.org,' } })
    const ccInput = screen.getByRole('combobox', { name: /^Cc/i })
    fireEvent.change(ccInput, { target: { value: 'lead@partner.org,' } })
    const bccInput = screen.getByRole('combobox', { name: /^Bcc/i })
    fireEvent.change(bccInput, { target: { value: 'archive@mail.example.com,' } })

    fireEvent.change(screen.getByLabelText('Subject'), { target: { value: 'Hello Client' } })
    fireEvent.click(screen.getByRole('button', { name: 'Send Email' }))

    await waitFor(() => {
      expect(sendSpy).toHaveBeenCalledTimes(1)
    })
    expect(sendSpy).toHaveBeenCalledWith(
      'support@mail.example.com',
      expect.objectContaining({
        to: ['client@partner.org'],
        cc: ['lead@partner.org'],
        bcc: ['archive@mail.example.com'],
        subject: 'Hello Client',
      }),
    )
    expect(onSent).toHaveBeenCalledTimes(1)

    // Verify DraftList renders and invokes resume/discard callbacks
    const onSelectDraft = vi.fn()
    const onDeleteDraft = vi.fn()
    render(
      <DraftList
        drafts={[{
          id: 'dr-1',
          fromAddress: 'support@mail.example.com',
          mode: 'compose',
          to: ['client@partner.org'],
          cc: [],
          bcc: [],
          subject: 'Unfinished Proposal',
          bodyText: 'Draft text here',
          bodyHtml: '<p>Draft text here</p>',
          includeAttachments: true,
          updatedAt: '2026-12-13T10:00:00Z',
        }]}
        onSelectDraft={onSelectDraft}
        onDeleteDraft={onDeleteDraft}
      />,
    )
    expect(screen.getByText('Unfinished Proposal')).toBeInTheDocument()
    fireEvent.click(screen.getByText('Unfinished Proposal'))
    expect(onSelectDraft).toHaveBeenCalledTimes(1)
    fireEvent.click(screen.getByRole('button', { name: /Discard draft Unfinished Proposal/i }))
    expect(onDeleteDraft).toHaveBeenCalledWith('dr-1')
  })

  it('manages domain DKIM generation and renders SPF/DKIM/DMARC DNS diagnostics in DomainsTab', async () => {
    vi.spyOn(adminApi, 'domains').mockResolvedValue({
      domains: [{
        id: 'd1',
        domain: 'mail.example.com',
        isEnabled: true,
        isDefault: true,
        catchAll: false,
        source: 'env',
        createdAt: '2026-12-01T00:00:00Z',
        mailboxCount: 2,
        dkimHasKey: false,
        dkimEnabled: false,
        dkimSelector: 'veyldock',
      }],
    })
    const genSpy = vi.spyOn(adminApi, 'generateDomainDkim').mockResolvedValue({
      domain: {
        id: 'd1',
        domain: 'mail.example.com',
        isEnabled: true,
        isDefault: true,
        catchAll: false,
        source: 'env',
        createdAt: '2026-12-01T00:00:00Z',
        mailboxCount: 2,
        dkimHasKey: true,
        dkimEnabled: true,
        dkimSelector: 'veyldock',
        dkimTxtRecord: 'v=DKIM1; k=rsa; p=MIIBIjAN...',
      },
    })
    vi.spyOn(adminApi, 'verifyDomain').mockResolvedValue({
      domain: 'mail.example.com',
      ready: true,
      outboundReady: true,
      mxRecords: [{ host: 'mail.example.com', pref: 10, addresses: ['203.0.113.10'] }],
      aRecords: ['203.0.113.10'],
      spf: {
        found: true,
        valid: true,
        recordName: 'mail.example.com',
        record: 'v=spf1 mx -all',
        recommended: 'v=spf1 mx a -all',
      },
      dkim: {
        configured: true,
        enabled: true,
        selector: 'veyldock',
        recordName: 'veyldock._domainkey.mail.example.com',
        found: true,
        matchesKey: true,
        recommended: 'v=DKIM1; k=rsa; p=MIIBIjAN...',
      },
      dmarc: {
        found: true,
        valid: true,
        recordName: '_dmarc.mail.example.com',
        record: 'v=DMARC1; p=quarantine',
        recommended: 'v=DMARC1; p=quarantine; adkim=r; aspf=r; pct=100',
      },
      warnings: [],
      checkedAt: '2026-12-13T12:00:00Z',
    })

    render(<DomainsTab />)

    await waitFor(() => {
      expect(screen.getByText('mail.example.com')).toBeInTheDocument()
      expect(screen.getByText('No DKIM Key')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByRole('button', { name: /Generate DKIM/i }))
    await waitFor(() => {
      expect(genSpy).toHaveBeenCalledWith('mail.example.com', 'veyldock', true)
    })

    fireEvent.click(screen.getByRole('button', { name: /Verify DNS/i }))
    await waitFor(() => {
      expect(screen.getByText('Inbound MX Ready')).toBeInTheDocument()
      expect(screen.getByText('SPF / DKIM / DMARC Ready')).toBeInTheDocument()
      expect(screen.getByText('v=spf1 mx -all')).toBeInTheDocument()
      expect(screen.getByText('v=DMARC1; p=quarantine')).toBeInTheDocument()
    })
  })

  it('supports Direct MX mode switching and Outbound Queue actions in SmtpRelayCard', async () => {
    vi.spyOn(adminApi, 'smtpRelay').mockResolvedValue({
      relay: {
        id: 'global',
        host: '',
        port: 587,
        username: '',
        hasPassword: false,
        encryption: 'starttls',
        deliveryMode: 'relay',
        fromAddress: '',
        fromName: '',
        enabled: true,
        allowUsers: true,
      },
    })
    const upsertSpy = vi.spyOn(adminApi, 'upsertSmtpRelay').mockResolvedValue({
      relay: {
        id: 'global',
        host: '',
        port: 587,
        username: '',
        hasPassword: false,
        encryption: 'starttls',
        deliveryMode: 'direct_mx',
        fromAddress: '',
        fromName: '',
        enabled: true,
        allowUsers: true,
      },
    })
    vi.spyOn(adminApi, 'outboundQueue').mockResolvedValue({
      jobs: [{
        id: 'job-1',
        kind: 'submission',
        fromAddress: 'alice@mail.example.com',
        envelopeFrom: 'alice@mail.example.com',
        recipients: ['bob@remote.org'],
        subject: 'Queued Test',
        deliveryMode: 'direct_mx',
        status: 'failed',
        attempts: 5,
        maxAttempts: 5,
        lastError: '550 User unknown',
        nextRunAt: '2026-12-13T12:00:00Z',
        createdAt: '2026-12-13T11:00:00Z',
        updatedAt: '2026-12-13T12:00:00Z',
      }],
      total: 1,
      stats: { pending: 0, processing: 0, sent: 4, failed: 1 },
    })
    const retrySpy = vi.spyOn(adminApi, 'retryOutboundJob').mockResolvedValue({ status: 'queued' })

    render(<SmtpRelayCard />)

    await waitFor(() => {
      expect(screen.getByText('Queued Test')).toBeInTheDocument()
      expect(screen.getByText('550 User unknown')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByRole('radio', { name: /Direct MX Delivery/i }))
    expect(screen.getByText(/No external relay credentials required/i)).toBeInTheDocument()

    fireEvent.click(screen.getByRole('button', { name: 'Save Outbound Settings' }))
    await waitFor(() => {
      expect(upsertSpy).toHaveBeenCalledWith(expect.objectContaining({
        deliveryMode: 'direct_mx',
        enabled: true,
      }))
    })

    fireEvent.click(screen.getByRole('button', { name: 'Retry job job-1' }))
    await waitFor(() => {
      expect(retrySpy).toHaveBeenCalledWith('job-1')
    })
  })
})

describe('Tier 3 Auth, 2FA, Team Sharing & Infrastructure UI', () => {
  it('supports 2FA TOTP challenge step-up and Forgot Password flow in UserLogin', async () => {
    mockLogin.mockResolvedValue({
      status: 'mfa_required',
      mfaToken: 'mfa.tok.sig',
      methods: { totp: true, passkey: true },
    })
    const mfaSpy = vi.spyOn(apiClient, 'authVerifyMfa').mockResolvedValue({
      status: 'ok',
      user: {
        id: 'u1',
        username: 'avi',
        displayName: 'Avi',
        role: 'user',
        maxMailboxes: 10,
        allowedDomains: [],
      },
    })
    const forgotSpy = vi.spyOn(apiClient, 'forgotPassword').mockResolvedValue({
      status: 'ok',
      message: 'Reset link sent if recovery email exists.',
    })

    render(<UserLogin redirectTo="/" />)

    fireEvent.change(screen.getByLabelText('Username'), { target: { value: 'avi' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'supersecret' } })
    fireEvent.click(screen.getByRole('button', { name: 'Sign in' }))

    await waitFor(() => {
      expect(screen.getByText('Two-Factor Verification')).toBeInTheDocument()
      expect(screen.getByRole('button', { name: /Use Passkey/i })).toBeInTheDocument()
    })

    fireEvent.change(screen.getByLabelText(/Authenticator code or recovery code/i), {
      target: { value: '654321' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Verify Code' }))

    await waitFor(() => {
      expect(mfaSpy).toHaveBeenCalledWith('mfa.tok.sig', '654321')
    })

    // Return to login and trigger forgot password
    fireEvent.click(screen.getByRole('button', { name: /Back to sign in/i }))
    fireEvent.click(screen.getByRole('button', { name: 'Forgot password?' }))
    fireEvent.change(screen.getByLabelText(/Username or recovery email/i), {
      target: { value: 'avi@example.com' },
    })
    fireEvent.click(screen.getByRole('button', { name: 'Send Reset Link' }))

    await waitFor(() => {
      expect(forgotSpy).toHaveBeenCalledWith('avi@example.com')
      expect(screen.getByText('Reset link sent if recovery email exists.')).toBeInTheDocument()
    })
  })

  it('sets up TOTP QR code with recovery codes and removes passkeys in Security2FASection', async () => {
    vi.spyOn(QRCode, 'toDataURL').mockImplementation(() => Promise.resolve('data:image/png;base64,FAKEQR') as never)
    vi.spyOn(apiClient, 'getSecurityOverview').mockResolvedValue({
      totpEnabled: false,
      recoveryCount: 0,
      passkeys: [{
        id: 'pk-1',
        userId: 'u1',
        name: 'MacBook Touch ID',
        credentialId: 'cred1',
        algorithm: -7,
        signCount: 3,
        createdAt: '2026-12-10T00:00:00Z',
      }],
    })
    vi.spyOn(apiClient, 'beginTotpSetup').mockResolvedValue({
      secret: 'JBSWY3DPEHPK3PXP',
      otpauthUrl: 'otpauth://totp/VeylDock:avi?secret=JBSWY3DPEHPK3PXP',
    })
    vi.spyOn(apiClient, 'enableTotp').mockResolvedValue({
      status: 'enabled',
      recoveryCodes: ['ABCD-1234', 'WXYZ-9876'],
    })
    const delPasskeySpy = vi.spyOn(apiClient, 'deletePasskey').mockResolvedValue({ status: 'ok' })

    render(<Security2FASection />)

    await waitFor(() => {
      expect(screen.getByText('MacBook Touch ID')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByRole('button', { name: /Set up Authenticator/i }))
    await waitFor(() => {
      expect(screen.getByText('JBSWY3DPEHPK3PXP')).toBeInTheDocument()
      expect(screen.getByAltText('Authenticator TOTP QR code')).toBeInTheDocument()
    })

    fireEvent.change(screen.getByLabelText(/6-digit verification code/i), { target: { value: '123456' } })
    fireEvent.click(screen.getByRole('button', { name: /Verify & Enable/i }))

    await waitFor(() => {
      expect(screen.getByText('ABCD-1234')).toBeInTheDocument()
      expect(screen.getByText('WXYZ-9876')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByLabelText('Remove passkey MacBook Touch ID'))
    await waitFor(() => {
      expect(delPasskeySpy).toHaveBeenCalledWith('pk-1')
    })
  })

  it('manages team collaborators in AliasDialog', async () => {
    const mb: Mailbox = {
      id: 'mb-team',
      userId: 'u1',
      address: 'support@mail.example.com',
      localPart: 'support',
      domain: 'mail.example.com',
      label: 'Support Team',
      isPermanent: true,
      accessRole: 'owner',
      createdAt: '2026-12-10T00:00:00Z',
      expiresAt: '2126-12-10T00:00:00Z',
    }
    vi.spyOn(apiClient, 'listMailboxMembers').mockResolvedValue({ members: [] })
    const addSpy = vi.spyOn(apiClient, 'addMailboxMember').mockResolvedValue({
      member: {
        mailboxId: 'mb-team',
        userId: 'u2',
        username: 'bob',
        displayName: 'Bob',
        role: 'viewer',
        addedAt: '2026-12-13T00:00:00Z',
      },
    })
    const remSpy = vi.spyOn(apiClient, 'removeMailboxMember').mockResolvedValue({ status: 'removed' })

    render(
      <AliasDialog
        open={true}
        mailbox={mb}
        onSave={vi.fn().mockResolvedValue(undefined)}
        onClose={vi.fn()}
      />,
    )

    fireEvent.change(screen.getByLabelText('Collaborator username'), { target: { value: 'bob' } })
    fireEvent.change(screen.getByLabelText('Permission role'), { target: { value: 'viewer' } })
    fireEvent.click(screen.getByRole('button', { name: 'Share' }))

    await waitFor(() => {
      expect(addSpy).toHaveBeenCalledWith('support@mail.example.com', 'bob', 'viewer')
      expect(screen.getByText('@bob')).toBeInTheDocument()
    })

    fireEvent.click(screen.getByRole('button', { name: 'Remove bob' }))
    await waitFor(() => {
      expect(remSpy).toHaveBeenCalledWith('support@mail.example.com', 'u2')
    })
  })

  it('assigns catch-all owner user in DomainsTab and manages Invites, Spam & Backups in Admin UI', async () => {
    vi.spyOn(adminApi, 'domains').mockResolvedValue({
      domains: [{
        id: 'd1',
        domain: 'team.example.com',
        isEnabled: true,
        isDefault: true,
        catchAll: true,
        catchAllUserId: '',
        source: 'db',
        createdAt: '2026-12-10T00:00:00Z',
        mailboxCount: 2,
      }],
    })
    vi.spyOn(adminApi, 'users').mockResolvedValue({
      users: [{
        id: 'u1',
        username: 'alice',
        displayName: 'Alice',
        role: 'user',
        isActive: true,
        maxMailboxes: 10,
        allowedDomains: [],
        createdAt: '2026-12-01T00:00:00Z',
        updatedAt: '2026-12-01T00:00:00Z',
        activeMailboxes: 1,
        totalMailboxes: 1,
      }],
      total: 1,
      page: 1,
      limit: 500,
    })
    const updDomSpy = vi.spyOn(adminApi, 'updateDomain').mockResolvedValue({ status: 'ok' })

    const domainsView = render(<DomainsTab />)
    await waitFor(() => {
      expect(screen.getByLabelText('Catch-all owner for team.example.com')).toBeInTheDocument()
    })
    fireEvent.change(screen.getByLabelText('Catch-all owner for team.example.com'), { target: { value: 'u1' } })
    await waitFor(() => {
      expect(updDomSpy).toHaveBeenCalledWith('team.example.com', expect.objectContaining({
        catchAll: true,
        catchAllUserId: 'u1',
      }))
    })
    domainsView.unmount()

    // InvitesCard
    vi.spyOn(adminApi, 'invites').mockResolvedValue({ invites: [] })
    const createInvSpy = vi.spyOn(adminApi, 'createInvite').mockResolvedValue({
      invite: {
        id: 'inv-1',
        tokenPrefix: 'vd_inv_abc',
        email: '@team.example.com',
        role: 'user',
        maxMailboxes: 10,
        allowedDomains: [],
        maxUses: 5,
        usesCount: 0,
        expiresAt: '2026-12-20T00:00:00Z',
        createdAt: '2026-12-13T00:00:00Z',
      },
      token: 'vd_inv_secret',
      inviteUrl: 'https://team.example.com/login?invite=vd_inv_secret',
    })

    const invitesView = render(<InvitesCard availableDomains={['team.example.com']} />)
    fireEvent.change(screen.getByLabelText(/Restrict email/i), { target: { value: '@team.example.com' } })
    fireEvent.click(screen.getByRole('button', { name: 'Generate' }))
    await waitFor(() => {
      expect(createInvSpy).toHaveBeenCalled()
      expect(screen.getByText('https://team.example.com/login?invite=vd_inv_secret')).toBeInTheDocument()
    })
    invitesView.unmount()

    // SecurityInfraSection
    vi.spyOn(adminApi, 'spamSettings').mockResolvedValue({
      settings: {
        rateLimitPerMin: 60,
        rblMode: 'off',
        rblServers: ['zen.spamhaus.org'],
        rspamdUrl: '',
        rspamdRejectScore: 15,
      },
    })
    vi.spyOn(adminApi, 's3Status').mockResolvedValue({
      s3: {
        enabled: true,
        endpoint: 'https://s3.example.com',
        region: 'us-east-1',
        bucket: 'veyldock',
        accessKey: 'KEY',
        hasSecret: true,
        prefix: 'attachments',
        pathStyle: true,
      },
    })
    vi.spyOn(adminApi, 'backups').mockResolvedValue({
      settings: { schedule: 'daily', keepLast: 7, uploadS3: true },
      backups: [],
      s3Available: true,
    })
    const testS3Spy = vi.spyOn(adminApi, 'testS3Connection').mockResolvedValue({ status: 'ok' })
    const runBackupSpy = vi.spyOn(adminApi, 'createBackupNow').mockResolvedValue({
      backup: {
        filename: 'veyldock-backup-20261213-120000.tar.gz',
        sizeBytes: 10240,
        createdAt: '2026-12-13T12:00:00Z',
      },
    })

    render(
      <SecurityInfraSection
        signupMode="invite"
        savingSignup={false}
        onChangeSignupMode={vi.fn().mockResolvedValue(undefined)}
      />,
    )

    await waitFor(() => {
      expect(screen.getByText(/s3\.example\.com/)).toBeInTheDocument()
    })
    fireEvent.click(screen.getByRole('button', { name: 'Test S3 Connection' }))
    await waitFor(() => {
      expect(testS3Spy).toHaveBeenCalledTimes(1)
      expect(screen.getByText(/credentials verified/i)).toBeInTheDocument()
    })

    fireEvent.click(screen.getByRole('button', { name: /Run Backup Now/i }))
    await waitFor(() => {
      expect(runBackupSpy).toHaveBeenCalledTimes(1)
      expect(screen.getByText(/Created snapshot veyldock-backup-20261213-120000\.tar\.gz/)).toBeInTheDocument()
    })
  })

  it('renders on-site AdminSetup wizard with domain, accessMode & signupMode submission', async () => {
    vi.spyOn(adminApi, 'setupStatus').mockResolvedValue({
      needsSetup: true,
      authenticated: false,
      envOverride: false,
      requiresSetupToken: true,
      accessMode: 'private',
      signupMode: 'invite',
      defaultDomain: 'localhost',
    })
    const setupSpy = vi.spyOn(adminApi, 'setup').mockResolvedValue({ status: 'ok', username: 'rootadmin' })

    render(<AdminSetup />)

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Initialize VeylDock Admin' })).toBeInTheDocument()
    })

    fireEvent.change(screen.getByLabelText(/One-Time Bootstrap Setup Token/i), { target: { value: 'TEST-1234-ABCD' } })
    fireEvent.change(screen.getByLabelText('Admin Username'), { target: { value: 'rootadmin' } })
    fireEvent.change(screen.getByLabelText(/Primary Mail Domain/i), { target: { value: 'mail.company.dev' } })
    fireEvent.change(screen.getByLabelText(/Admin Password/i), { target: { value: 'VeryStrongPass!2026' } })
    fireEvent.change(screen.getByLabelText('Confirm Password'), { target: { value: 'VeryStrongPass!2026' } })
    fireEvent.click(screen.getByRole('button', { name: /Complete Admin Setup/i }))

    await waitFor(() => {
      expect(setupSpy).toHaveBeenCalledWith(expect.objectContaining({
        setupToken: 'TEST-1234-ABCD',
        username: 'rootadmin',
        initialDomain: 'mail.company.dev',
        accessMode: 'private',
        signupMode: 'invite',
      }))
    })
  })

  it('renders AdminLogin with User Sign In switcher and logs in', async () => {
    vi.spyOn(adminApi, 'setupStatus').mockResolvedValue({
      needsSetup: false,
      authenticated: false,
      envOverride: false,
      requiresSetupToken: false,
    })
    const loginSpy = vi.spyOn(adminApi, 'login').mockResolvedValue({ status: 'ok', username: 'admin' })

    render(<AdminLogin />)

    await waitFor(() => {
      expect(screen.getByRole('heading', { name: 'Sign in to Admin' })).toBeInTheDocument()
      expect(screen.getByRole('link', { name: /User Sign In/i })).toHaveAttribute('href', '/login')
    })

    fireEvent.change(screen.getByLabelText('Admin Username'), { target: { value: 'admin' } })
    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'AdminSecret123' } })
    fireEvent.click(screen.getByRole('button', { name: /Sign in to Admin Dashboard/i }))

    await waitFor(() => {
      expect(loginSpy).toHaveBeenCalledWith('AdminSecret123', 'admin')
    })
  })
})
