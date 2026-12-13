import { sanitizeAndProcessEmailHTML } from '@/lib/links'
import type { Email } from '@/types'

function escapeHTML(str: string): string {
  return str
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

/** Generates a clean light-mode HTML document for printing or saving an email as PDF. */
export function buildPrintableEmailHTML(
  email: Email,
  mailboxAddress: string,
  blockRemoteImages = false,
): string {
  const title = email.subject || '(no subject)'
  const dateStr = new Date(email.receivedAt).toLocaleString(undefined, {
    dateStyle: 'full',
    timeStyle: 'short',
  })
  const visibleAttachments = (email.attachments ?? []).filter(a => !a.isInline)

  let bodyMarkup = ''
  if (email.bodyHtml && email.bodyHtml.trim()) {
    bodyMarkup = sanitizeAndProcessEmailHTML(email.bodyHtml, email, mailboxAddress, blockRemoteImages).html
  } else if (email.bodyText && email.bodyText.trim()) {
    bodyMarkup = `<pre class="plain-body">${escapeHTML(email.bodyText)}</pre>`
  } else {
    bodyMarkup = '<p class="empty-note">No message content.</p>'
  }

  const tagsRow = (email.tags?.length ?? 0) > 0
    ? `<tr><th>Tags</th><td>${email.tags!.map(escapeHTML).join(', ')}</td></tr>`
    : ''
  const attRow = visibleAttachments.length > 0
    ? `<tr><th>Attachments</th><td>${visibleAttachments.map(a => escapeHTML(a.filename)).join(', ')}</td></tr>`
    : ''

  return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8" />
<title>${escapeHTML(title)}</title>
<style>
  @page { margin: 16mm; }
  * { box-sizing: border-box; }
  body {
    margin: 0;
    padding: 0;
    color: #111827;
    background: #ffffff;
    font-family: system-ui, -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, sans-serif;
    font-size: 13px;
    line-height: 1.55;
  }
  .print-header {
    border-bottom: 2px solid #e5e7eb;
    padding-bottom: 12px;
    margin-bottom: 16px;
  }
  .print-brand {
    font-size: 10px;
    text-transform: uppercase;
    letter-spacing: 0.08em;
    color: #059669;
    font-weight: 700;
    margin-bottom: 6px;
  }
  .print-subject {
    margin: 0 0 10px 0;
    font-size: 18px;
    line-height: 1.3;
    color: #111827;
  }
  .meta-table {
    width: 100%;
    border-collapse: collapse;
    font-size: 12px;
  }
  .meta-table th {
    text-align: left;
    color: #6b7280;
    font-weight: 600;
    padding: 2px 12px 2px 0;
    width: 88px;
    vertical-align: top;
  }
  .meta-table td {
    color: #1f2937;
    padding: 2px 0;
    word-break: break-word;
  }
  .plain-body {
    white-space: pre-wrap;
    word-break: break-word;
    font-family: ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace;
    font-size: 12px;
    line-height: 1.6;
    margin: 0;
  }
  .empty-note {
    color: #6b7280;
    font-style: italic;
  }
  .email-content {
    overflow-wrap: break-word;
  }
  .email-content img {
    max-width: 100%;
    height: auto;
  }
</style>
</head>
<body>
  <header class="print-header">
    <div class="print-brand">VeylDock · ${escapeHTML(mailboxAddress || email.to || '')}</div>
    <h1 class="print-subject">${escapeHTML(title)}</h1>
    <table class="meta-table">
      <tr><th>From</th><td>${escapeHTML(email.from || '')}</td></tr>
      <tr><th>To</th><td>${escapeHTML(email.to || mailboxAddress || '')}</td></tr>
      <tr><th>Date</th><td>${escapeHTML(dateStr)}</td></tr>
      ${tagsRow}
      ${attRow}
    </table>
  </header>
  <main class="email-content">
    ${bodyMarkup}
  </main>
</body>
</html>`
}

/** Prints or saves the email as PDF via a script-free isolated iframe. */
export function printEmail(
  email: Email,
  mailboxAddress: string,
  blockRemoteImages = false,
): boolean {
  if (typeof document === 'undefined') return false
  const html = buildPrintableEmailHTML(email, mailboxAddress, blockRemoteImages)

  const iframe = document.createElement('iframe')
  iframe.setAttribute('sandbox', 'allow-same-origin allow-modals')
  iframe.setAttribute('aria-hidden', 'true')
  iframe.style.position = 'fixed'
  iframe.style.width = '0'
  iframe.style.height = '0'
  iframe.style.border = '0'
  iframe.style.opacity = '0'
  iframe.style.pointerEvents = 'none'

  let cleaned = false
  const cleanup = () => {
    if (cleaned) return
    cleaned = true
    setTimeout(() => {
      iframe.remove()
    }, 500)
  }

  iframe.onload = () => {
    try {
      const win = iframe.contentWindow
      if (!win) {
        cleanup()
        return
      }
      win.addEventListener('afterprint', cleanup, { once: true })
      win.focus()
      win.print()
      setTimeout(cleanup, 60_000)
    } catch {
      cleanup()
      window.print()
    }
  }

  iframe.srcdoc = html
  document.body.appendChild(iframe)
  return true
}

