import { attachmentUrl } from '@/api/client'
import type { Email } from '@/types'

const TRACKING_PARAMS = new Set([
  'fbclid', 'gclid', 'gclsrc', 'dclid', 'gbraid', 'wbraid',
  'msclkid', 'yclid', 'igshid', 'si', 'mc_cid', 'mc_eid',
  'mkt_tok', '_hsenc', '_hsmi', 'hsctatracking', 'ref_src',
  'ref_url', 'vero_id', 'oly_anon_id', 'oly_enc_id', 's_kwcid',
])

const FILE_EXT_SKIP = /\.(?:pdf|png|jpe?g|gif|svg|webp|zip|tar|gz|docx?|xlsx?|pptx?|txt|csv|json|xml|html?|ics)$/i

export interface ExtractedLink {
  id: string
  text: string
  originalHref: string
  cleanHref: string
  actualHost: string
  visibleHost: string | null
  mismatch: boolean
  stripped: string[]
}

export interface ProcessedEmailHTML {
  html: string
  links: ExtractedLink[]
  totalStripped: number
  mismatchCount: number
}

export interface UnsubscribeMetadata {
  httpUrl?: string
  mailto?: string
  oneClickPost: boolean
}

/** Strips known marketing/tracking query parameters from http(s) URLs. */
export function stripTrackingParams(rawUrl: string): { cleanUrl: string; stripped: string[] } {
  let u: URL
  try {
    u = new URL(rawUrl.trim())
  } catch {
    return { cleanUrl: rawUrl, stripped: [] }
  }
  if (u.protocol !== 'http:' && u.protocol !== 'https:') {
    return { cleanUrl: rawUrl, stripped: [] }
  }

  const stripped: string[] = []
  const keys = Array.from(u.searchParams.keys())
  for (const key of keys) {
    const low = key.toLowerCase()
    if (low.startsWith('utm_') || TRACKING_PARAMS.has(low)) {
      u.searchParams.delete(key)
      stripped.push(key)
    }
  }
  return { cleanUrl: u.toString(), stripped }
}

/**
 * Extracts a claimed hostname if anchor text looks like an explicit domain or URL
 * (e.g. "https://paypal.com/verify" or "account.apple.com").
 */
export function extractDomainFromText(rawText: string): string | null {
  const trimmed = rawText.trim()
  if (!trimmed) return null

  const embeddedUrl = trimmed.match(/https?:\/\/([a-z0-9.-]+\.[a-z]{2,24})(?::\d+)?(?:[/?#]|$)/i)
  if (embeddedUrl) {
    return embeddedUrl[1].toLowerCase()
  }

  const candidate = trimmed.replace(/^[<( "'`[]+|[>)"'`\].,;!?]+$/g, '')
  if (!candidate || candidate.includes(' ') || candidate.includes('@') || FILE_EXT_SKIP.test(candidate)) {
    return null
  }
  const bareMatch = candidate.match(/^([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*\.[a-z]{2,24})(?:\/.*)?$/i)
  if (!bareMatch) return null
  return bareMatch[1].toLowerCase()
}

/** Returns true when actualHost belongs to the domain claimed by visibleHost. */
export function domainsMatch(visibleHost: string, actualHost: string): boolean {
  const norm = (h: string) => h.toLowerCase().replace(/^www\./, '').replace(/\.$/, '')
  const v = norm(visibleHost)
  const a = norm(actualHost)
  if (!v || !a) return true
  return a === v || a.endsWith('.' + v)
}

/** Extracts List-Unsubscribe targets from captured email headers. */
export function parseListUnsubscribe(headers?: Record<string, string>): UnsubscribeMetadata {
  if (!headers) return { oneClickPost: false }
  const getHeader = (name: string) => {
    for (const [k, v] of Object.entries(headers)) {
      if (k.toLowerCase() === name) return v.trim()
    }
    return ''
  }

  const raw = getHeader('list-unsubscribe')
  if (!raw) return { oneClickPost: false }
  const postHdr = getHeader('list-unsubscribe-post').toLowerCase()
  let httpUrl: string | undefined
  let mailto: string | undefined

  const angleMatches = Array.from(raw.matchAll(/<([^>]+)>/g)).map(m => m[1].trim())
  const parts = angleMatches.length > 0 ? angleMatches : raw.split(',').map(s => s.trim())

  for (const part of parts) {
    const low = part.toLowerCase()
    if (low.startsWith('https://') && !httpUrl) {
      httpUrl = part
    } else if (low.startsWith('mailto:') && !mailto) {
      mailto = part.slice('mailto:'.length).split('?')[0]
    }
  }

  return {
    httpUrl,
    mailto,
    oneClickPost: Boolean(httpUrl) && postHdr.includes('list-unsubscribe=one-click'),
  }
}

/**
 * Resolves cid: inline attachments, strips scripts/handlers/unsafe schemes,
 * removes tracking parameters from links, neutralizes mismatched links in HTML,
 * and injects strict CSP inside the sandboxed iframe document.
 */
export function sanitizeAndProcessEmailHTML(
  html: string,
  email: Email,
  mailboxAddress: string,
  blockRemote: boolean,
): ProcessedEmailHTML {
  let processed = html

  const inlineAtts = (email.attachments ?? []).filter(a => a.contentId)
  for (const att of inlineAtts) {
    if (!att.contentId) continue
    const url = attachmentUrl(mailboxAddress, email.id, att.id, true)
    const escapedCid = att.contentId.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
    processed = processed.replace(new RegExp(`cid:${escapedCid}`, 'gi'), url)
  }

  const links: ExtractedLink[] = []
  let totalStripped = 0
  let mismatchCount = 0

  if (typeof DOMParser !== 'undefined') {
    const doc = new DOMParser().parseFromString(processed, 'text/html')

    // Strip active tags and inline event handlers
    doc.querySelectorAll('script, iframe, object, embed, base, form').forEach(el => el.remove())
    doc.querySelectorAll('meta[http-equiv]').forEach(el => {
      if ((el.getAttribute('http-equiv') ?? '').toLowerCase() === 'refresh') {
        el.remove()
      }
    })
    doc.querySelectorAll('*').forEach(el => {
      for (const attr of Array.from(el.attributes)) {
        if (attr.name.toLowerCase().startsWith('on')) {
          el.removeAttribute(attr.name)
        }
      }
    })

    const anchors = Array.from(doc.querySelectorAll('a[href]'))
    anchors.forEach((a, idx) => {
      const rawHref = (a.getAttribute('href') ?? '').trim()
      if (!rawHref) return
      const lower = rawHref.toLowerCase()

      if (lower.startsWith('javascript:') || lower.startsWith('vbscript:') || lower.startsWith('data:')) {
        a.removeAttribute('href')
        return
      }
      if (!lower.startsWith('http://') && !lower.startsWith('https://')) {
        return
      }

      const { cleanUrl, stripped } = stripTrackingParams(rawHref)
      totalStripped += stripped.length
      a.setAttribute('href', cleanUrl)
      a.setAttribute('target', '_blank')
      a.setAttribute('rel', 'noopener noreferrer')

      let actualHost = ''
      try {
        actualHost = new URL(cleanUrl).hostname.toLowerCase()
      } catch {
        return
      }

      const text = (a.textContent ?? '').trim()
      const visibleHost = extractDomainFromText(text)
      const mismatch = Boolean(visibleHost && actualHost && !domainsMatch(visibleHost, actualHost))

      if (mismatch) {
        mismatchCount++
        // Neutralize mismatched anchor inside iframe so reckless clicks require preview confirmation
        a.removeAttribute('href')
        a.setAttribute('style', 'color:#dc2626;text-decoration:underline wavy #dc2626;cursor:not-allowed;')
        a.setAttribute('title', `Deceptive link blocked — inspect "${actualHost}" in Link Safety above`)
        const warn = doc.createElement('span')
        warn.textContent = ` [⚠ points to ${actualHost}]`
        warn.setAttribute('style', 'color:#b91c1c;font-size:11px;font-weight:600;')
        a.appendChild(warn)
      }

      links.push({
        id: `link-${idx}`,
        text: text || cleanUrl,
        originalHref: rawHref,
        cleanHref: cleanUrl,
        actualHost,
        visibleHost,
        mismatch,
        stripped,
      })
    })

    processed = `<!DOCTYPE html>${doc.documentElement.outerHTML}`
  }

  const csp = blockRemote
    ? `default-src 'none'; style-src 'unsafe-inline'; img-src 'self' data: blob:; font-src data:; connect-src 'none'; frame-src 'none';`
    : `default-src 'none'; style-src 'unsafe-inline' https: http:; img-src * data: blob:; font-src * data:; connect-src 'none'; frame-src 'none';`

  const metaTag = `<meta http-equiv="Content-Security-Policy" content="${csp}">`
  if (/<head[\s>]/i.test(processed)) {
    processed = processed.replace(/<head([\s>])/i, `<head$1${metaTag}`)
  } else {
    processed = `<!DOCTYPE html><html><head>${metaTag}</head><body>${processed}</body></html>`
  }

  return { html: processed, links, totalStripped, mismatchCount }
}

/** Splits plain text into text chunks and stripped clickable http(s) URL links. */
export function parsePlainTextLinks(bodyText: string): Array<
  | { type: 'text'; value: string }
  | { type: 'link'; link: ExtractedLink }
> {
  if (!bodyText) return []
  const re = /(https?:\/\/[^\s<>"')\]}]+)/gi
  const out: Array<{ type: 'text'; value: string } | { type: 'link'; link: ExtractedLink }> = []
  let lastIdx = 0
  let match: RegExpExecArray | null
  let idx = 0

  while ((match = re.exec(bodyText)) !== null) {
    if (match.index > lastIdx) {
      out.push({ type: 'text', value: bodyText.slice(lastIdx, match.index) })
    }
    const raw = match[1]
    const { cleanUrl, stripped } = stripTrackingParams(raw)
    let actualHost = ''
    try {
      actualHost = new URL(cleanUrl).hostname.toLowerCase()
    } catch { /* ignore */ }
    out.push({
      type: 'link',
      link: {
        id: `txt-link-${idx++}`,
        text: raw,
        originalHref: raw,
        cleanHref: cleanUrl,
        actualHost,
        visibleHost: actualHost || null,
        mismatch: false,
        stripped,
      },
    })
    lastIdx = re.lastIndex
  }
  if (lastIdx < bodyText.length) {
    out.push({ type: 'text', value: bodyText.slice(lastIdx) })
  }
  return out
}
