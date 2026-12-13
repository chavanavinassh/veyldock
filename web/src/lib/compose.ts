import type { ContactSuggestion, Draft, Email } from '@/types'

const EMAIL_RE = /^[^\s@<>]+@[^\s@<>]+\.[^\s@<>]{2,}$/

const ALLOWED_TAGS = new Set([
  'p', 'br', 'div', 'span', 'b', 'strong', 'i', 'em', 'u', 's', 'strike',
  'ul', 'ol', 'li', 'blockquote', 'pre', 'code', 'h1', 'h2', 'h3', 'a', 'hr',
])

const LOCAL_DRAFTS_KEY = 'veyldock_local_drafts_v1'

export function isValidEmailAddress(raw: string): boolean {
  const clean = extractBareAddress(raw)
  return EMAIL_RE.test(clean)
}

/** Extracts lowercase `user@host` from `"Name <user@host>"` or plain email text. */
export function extractBareAddress(raw: string): string {
  const trimmed = raw.trim()
  const bracketed = trimmed.match(/<([^>]+)>/)
  return (bracketed ? bracketed[1] : trimmed).trim().toLowerCase()
}

/** Splits comma/semicolon-separated address inputs into normalized email strings. */
export function parseEmailAddressTokens(raw: string): string[] {
  if (!raw.trim()) return []
  const seen = new Set<string>()
  const out: string[] = []
  for (const part of raw.split(/[,;\n]+/)) {
    const clean = extractBareAddress(part)
    if (clean && EMAIL_RE.test(clean) && !seen.has(clean)) {
      seen.add(clean)
      out.push(clean)
    }
  }
  return out
}

export function escapeHTML(s: string): string {
  return s
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

/** Converts plain text into simple HTML paragraphs/line breaks. */
export function plainTextToHTML(text: string): string {
  if (!text) return ''
  return text
    .split(/\r?\n\r?\n/)
    .map(para => `<p>${escapeHTML(para).replace(/\r?\n/g, '<br>')}</p>`)
    .join('')
}

/** Converts HTML content into readable plain text for `text/plain` email parts and snippets. */
export function htmlToPlainText(html: string): string {
  if (!html) return ''
  if (typeof DOMParser === 'undefined') {
    return html.replace(/<br\s*\/?>/gi, '\n').replace(/<[^>]+>/g, '').trim()
  }
  const doc = new DOMParser().parseFromString(html, 'text/html')
  const walk = (node: Node): string => {
    if (node.nodeType === Node.TEXT_NODE) {
      return node.textContent ?? ''
    }
    if (node.nodeType !== Node.ELEMENT_NODE) return ''
    const el = node as Element
    const tag = el.tagName.toLowerCase()
    if (tag === 'script' || tag === 'style') return ''
    if (tag === 'br') return '\n'
    const inner = Array.from(el.childNodes).map(walk).join('')
    if (tag === 'li') return `• ${inner}\n`
    if (tag === 'blockquote') {
      return (
        inner
          .split('\n')
          .map(line => (line ? `> ${line}` : '>'))
          .join('\n') + '\n'
      )
    }
    if (tag === 'p' || tag === 'div' || tag === 'h1' || tag === 'h2' || tag === 'h3' || tag === 'pre' || tag === 'ul' || tag === 'ol') {
      return inner.endsWith('\n') ? inner + '\n' : `${inner}\n\n`
    }
    return inner
  }
  return walk(doc.body)
    .replace(/\n{3,}/g, '\n\n')
    .trim()
}

/**
 * Strictly sanitizes rich-text HTML authored or pasted in the composer:
 * strips scripts/styles/handlers/unsafe schemes and keeps safe formatting markup.
 */
export function sanitizeComposerHTML(rawHtml: string): string {
  if (!rawHtml.trim()) return ''
  if (typeof DOMParser === 'undefined') {
    return rawHtml.replace(/<script[\s\S]*?<\/script>/gi, '').trim()
  }

  const doc = new DOMParser().parseFromString(rawHtml, 'text/html')

  const cleanNode = (node: Node) => {
    if (node.nodeType === Node.TEXT_NODE) return
    if (node.nodeType !== Node.ELEMENT_NODE) {
      node.parentNode?.removeChild(node)
      return
    }
    const el = node as Element
    const tag = el.tagName.toLowerCase()

    if (tag === 'script' || tag === 'style' || tag === 'iframe' || tag === 'object' || tag === 'embed' || tag === 'form') {
      el.remove()
      return
    }

    for (const child of Array.from(el.childNodes)) {
      cleanNode(child)
    }

    if (!ALLOWED_TAGS.has(tag)) {
      const parent = el.parentNode
      if (parent) {
        while (el.firstChild) {
          parent.insertBefore(el.firstChild, el)
        }
        el.remove()
      }
      return
    }

    for (const attr of Array.from(el.attributes)) {
      const name = attr.name.toLowerCase()
      if (tag === 'a' && name === 'href') {
        const href = attr.value.trim()
        const low = href.toLowerCase()
        if (!low.startsWith('http://') && !low.startsWith('https://') && !low.startsWith('mailto:')) {
          el.removeAttribute(attr.name)
        } else {
          el.setAttribute('target', '_blank')
          el.setAttribute('rel', 'noopener noreferrer')
        }
        continue
      }
      if (tag === 'a' && (name === 'target' || name === 'rel')) {
        continue
      }
      el.removeAttribute(attr.name)
    }
  }

  for (const child of Array.from(doc.body.childNodes)) {
    cleanNode(child)
  }

  return doc.body.innerHTML.trim()
}

/** Wraps plain text + optional signature cleanly before any quoted reply/forward block. */
export function buildComposeBodyWithSignature(
  introText: string,
  signature: string | undefined,
  quotedSuffix: string,
): { bodyText: string; bodyHtml: string } {
  const sigClean = (signature ?? '').trim()
  const sigTextBlock = sigClean ? `-- \n${sigClean}` : ''
  const sigHtmlBlock = sigClean
    ? `<div data-signature="true"><p>-- <br>${escapeHTML(sigClean).replace(/\r?\n/g, '<br>')}</p></div>`
    : ''

  const textParts = [introText.trimEnd(), sigTextBlock, quotedSuffix.trimStart()].filter(Boolean)
  const bodyText = textParts.join('\n\n')

  const htmlParts: string[] = []
  if (introText.trim()) {
    htmlParts.push(plainTextToHTML(introText))
  } else {
    htmlParts.push('<p><br></p>')
  }
  if (sigHtmlBlock) {
    htmlParts.push(sigHtmlBlock)
  }
  if (quotedSuffix.trim()) {
    htmlParts.push(`<blockquote>${plainTextToHTML(quotedSuffix.trim())}</blockquote>`)
  }
  return {
    bodyText,
    bodyHtml: htmlParts.join(''),
  }
}

/** Extracts sorted, deduplicated recent contact suggestions from loaded emails. */
export function extractLocalContacts(emails: Email[]): ContactSuggestion[] {
  const byEmail = new Map<string, ContactSuggestion>()

  const pushRaw = (raw: string | undefined, ts: string | undefined, skipEmail?: string) => {
    if (!raw) return
    for (const part of raw.split(',')) {
      const trimmed = part.trim()
      if (!trimmed) continue
      const bare = extractBareAddress(trimmed)
      if (!bare || !EMAIL_RE.test(bare) || (skipEmail && bare === skipEmail.toLowerCase())) continue
      const matchName = trimmed.match(/^"?([^"<]+)"?\s*</)
      const name = matchName ? matchName[1].trim() : ''

      const existing = byEmail.get(bare)
      if (!existing) {
        byEmail.set(bare, { email: bare, ...(name ? { name } : {}), lastUsedAt: ts })
      } else {
        if (!existing.name && name) existing.name = name
        if (ts && (!existing.lastUsedAt || new Date(ts).getTime() > new Date(existing.lastUsedAt).getTime())) {
          existing.lastUsedAt = ts
        }
      }
    }
  }

  for (const em of emails) {
    if (em.isTrashed) continue
    if (em.isSent) {
      pushRaw(em.to, em.receivedAt)
      pushRaw(em.headers?.['Cc'] ?? em.headers?.['cc'], em.receivedAt)
      pushRaw(em.headers?.['Bcc'] ?? em.headers?.['bcc'], em.receivedAt)
    } else {
      pushRaw(em.from, em.receivedAt, em.to)
      pushRaw(em.headers?.['Reply-To'] ?? em.headers?.['reply-to'], em.receivedAt, em.to)
      pushRaw(em.headers?.['Cc'] ?? em.headers?.['cc'], em.receivedAt, em.to)
    }
  }

  return Array.from(byEmail.values()).sort((a, b) => {
    const ta = a.lastUsedAt ? new Date(a.lastUsedAt).getTime() : 0
    const tb = b.lastUsedAt ? new Date(b.lastUsedAt).getTime() : 0
    return tb - ta
  })
}

export function loadLocalDrafts(): Draft[] {
  try {
    const raw = localStorage.getItem(LOCAL_DRAFTS_KEY)
    if (!raw) return []
    const parsed = JSON.parse(raw) as Draft[]
    return Array.isArray(parsed)
      ? [...parsed].sort((a, b) => new Date(b.updatedAt).getTime() - new Date(a.updatedAt).getTime())
      : []
  } catch {
    return []
  }
}

export function saveLocalDraft(draft: Draft): Draft[] {
  const existing = loadLocalDrafts().filter(d => d.id !== draft.id)
  const next = [{ ...draft, updatedAt: new Date().toISOString() }, ...existing].slice(0, 50)
  try {
    localStorage.setItem(LOCAL_DRAFTS_KEY, JSON.stringify(next))
  } catch { /* ignore quota */ }
  return next
}

export function deleteLocalDraft(id: string): Draft[] {
  const next = loadLocalDrafts().filter(d => d.id !== id)
  try {
    localStorage.setItem(LOCAL_DRAFTS_KEY, JSON.stringify(next))
  } catch { /* ignore */ }
  return next
}

/** Reads a browser File object into a base64 string (without data URL prefix). */
export function readFileAsBase64(file: File): Promise<string> {
  return new Promise((resolve, reject) => {
    const reader = new FileReader()
    reader.onload = () => {
      const result = typeof reader.result === 'string' ? reader.result : ''
      const comma = result.indexOf(',')
      resolve(comma !== -1 ? result.slice(comma + 1) : result)
    }
    reader.onerror = () => reject(reader.error ?? new Error('Failed to read file'))
    reader.readAsDataURL(file)
  })
}
