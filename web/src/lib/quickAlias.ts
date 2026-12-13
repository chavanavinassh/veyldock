import { triggerDownloadUrlOrBlob } from '@/lib/quickAliasHelpers'

const STOP_SUBDOMAINS = new Set([
  'www', 'm', 'mobile', 'app', 'accounts', 'account', 'auth',
  'login', 'signin', 'signup', 'id', 'sso', 'portal', 'mail',
])

const MULTI_PART_TLDS = new Set(['co.uk', 'org.uk', 'com.au', 'co.jp', 'com.br', 'co.in'])

/**
 * Extracts a normalized domain label and clean alias prefix slug from a hostname or URL.
 * Example: "https://gist.github.com/login" -> { host: "gist.github.com", slug: "github", label: "github.com" }
 */
export function parseQuickHost(raw: string): { host: string; slug: string; label: string } {
  let cleaned = raw.trim().toLowerCase()
  cleaned = cleaned.replace(/^[a-z][a-z0-9+.-]*:\/\//i, '')
  cleaned = cleaned.split('/')[0].split('?')[0].split('#')[0]
  cleaned = cleaned.split('@').pop() ?? cleaned
  cleaned = cleaned.split(':')[0]

  const parts = cleaned.split('.').filter(Boolean)
  while (parts.length > 2 && STOP_SUBDOMAINS.has(parts[0])) {
    parts.shift()
  }

  let baseDomain = parts.join('.')
  let primaryName = parts[0] ?? ''

  if (parts.length >= 2) {
    const lastTwo = parts.slice(-2).join('.')
    if (MULTI_PART_TLDS.has(lastTwo) && parts.length >= 3) {
      baseDomain = parts.slice(-3).join('.')
      primaryName = parts[parts.length - 3]
    } else {
      baseDomain = lastTwo
      primaryName = parts[parts.length - 2]
    }
  }

  const slug = primaryName
    .replace(/[^a-z0-9-]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .replace(/-{2,}/g, '-')
    .slice(0, 20)

  const label = baseDomain || cleaned || slug
  return { host: cleaned, slug: slug || 'alias', label }
}

function randomSuffix(length = 4): string {
  const alphabet = 'abcdefghijklmnopqrstuvwxyz0123456789'
  const bytes = new Uint8Array(length)
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    crypto.getRandomValues(bytes)
  } else {
    for (let i = 0; i < length; i++) {
      bytes[i] = Math.floor(Math.random() * 256)
    }
  }
  let out = ''
  for (let i = 0; i < length; i++) {
    out += alphabet[bytes[i] % alphabet.length]
  }
  return out
}

/** Generates a valid VeylDock local-part like `github.k8m2` from a site name or hostname. */
export function generateQuickLocalPart(raw: string): string {
  const { slug } = parseQuickHost(raw)
  const suffix = randomSuffix(4)
  let prefix = slug.slice(0, 27).replace(/[.-]+$/g, '')
  if (!prefix) prefix = 'alias'
  const candidate = `${prefix}.${suffix}`
  return candidate.replace(/^[.-]+|[.-]+$/g, '').slice(0, 32)
}

/** Builds a safe bookmarklet URL that opens VeylDock's quick alias widget for the current tab's host. */
export function buildBookmarkletHref(appOrigin: string): string {
  const origin = appOrigin.replace(/\/+$/, '')
  const code =
    `(function(){var h=location.hostname||'';` +
    `if(!h){h=prompt('Site or domain for quick alias (e.g. github.com):','')||'';}` +
    `if(!h)return;` +
    `var u=${JSON.stringify(origin)}+'/?quick='+encodeURIComponent(h);` +
    `var w=window.open(u,'veyldock_quick','width=460,height=600,menubar=0,toolbar=0,status=0');` +
    `if(!w)location.href=u;` +
    `})();`
  return `javascript:${code}`
}

/** Generates and downloads a self-contained MV3 Chrome/Edge/Brave extension ZIP pointed at appOrigin. */
export async function downloadBrowserExtensionZip(appOrigin: string): Promise<void> {
  const origin = appOrigin.replace(/\/+$/, '')
  const JSZip = (await import('jszip')).default
  const zip = new JSZip()

  const manifest = {
    manifest_version: 3,
    name: 'VeylDock Quick Alias',
    version: '1.0.0',
    description: `Create VeylDock site aliases (${origin}) in one click while signing up.`,
    permissions: ['activeTab', 'clipboardWrite'],
    host_permissions: [`${origin}/*`],
    action: {
      default_popup: 'popup.html',
      default_title: 'Create VeylDock Alias',
    },
  }

  const popupHtml = `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="utf-8" />
<style>
  body {
    width: 310px;
    margin: 0;
    padding: 14px;
    font-family: system-ui, -apple-system, sans-serif;
    background: #0a0a10;
    color: #e2e1f7;
    font-size: 12px;
  }
  h1 { font-size: 13px; margin: 0 0 8px 0; color: #10b981; }
  label { display: block; font-size: 11px; color: #9494a9; margin-bottom: 4px; }
  input {
    width: 100%;
    box-sizing: border-box;
    padding: 7px 9px;
    border-radius: 7px;
    border: 1px solid #252545;
    background: #131320;
    color: #e2e1f7;
    font-family: ui-monospace, monospace;
    font-size: 12px;
    margin-bottom: 10px;
  }
  .row { display: flex; gap: 6px; }
  button {
    flex: 1;
    padding: 8px 10px;
    border-radius: 7px;
    border: 1px solid #252545;
    background: #10b981;
    color: #fff;
    font-weight: 600;
    font-size: 12px;
    cursor: pointer;
  }
  button.secondary { background: #181830; color: #e2e1f7; }
  #status { margin-top: 8px; font-size: 11px; color: #34d399; word-break: break-all; min-height: 16px; }
</style>
</head>
<body>
  <h1>VeylDock Quick Alias</h1>
  <label for="site">Site / prefix</label>
  <input id="site" type="text" placeholder="github.com" />
  <div class="row">
    <button id="createBtn" type="button">Create &amp; Copy</button>
    <button id="openBtn" type="button" class="secondary">Open Widget</button>
  </div>
  <div id="status"></div>
  <script src="popup.js"></script>
</body>
</html>
`

  const popupJs = `const ORIGIN = ${JSON.stringify(origin)};
const siteInput = document.getElementById('site');
const statusEl = document.getElementById('status');

function slugify(host) {
  const clean = (host || '').toLowerCase().replace(/^www\\./, '').split('.')[0] || 'alias';
  return clean.replace(/[^a-z0-9-]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 20) || 'alias';
}

function randSuffix() {
  const chars = 'abcdefghijklmnopqrstuvwxyz0123456789';
  const buf = new Uint8Array(4);
  crypto.getRandomValues(buf);
  return Array.from(buf, b => chars[b % chars.length]).join('');
}

chrome.tabs.query({ active: true, currentWindow: true }, (tabs) => {
  try {
    const rawUrl = tabs && tabs[0] && tabs[0].url;
    if (rawUrl && /^https?:/i.test(rawUrl)) {
      siteInput.value = new URL(rawUrl).hostname.replace(/^www\\./, '');
    }
  } catch {}
});

document.getElementById('openBtn').addEventListener('click', () => {
  const q = siteInput.value.trim() || 'site';
  chrome.tabs.create({ url: ORIGIN + '/?quick=' + encodeURIComponent(q) });
});

document.getElementById('createBtn').addEventListener('click', async () => {
  const host = siteInput.value.trim() || 'alias';
  const localPart = slugify(host) + '.' + randSuffix();
  statusEl.textContent = 'Creating alias...';
  try {
    const res = await fetch(ORIGIN + '/api/v1/mailbox', {
      method: 'POST',
      credentials: 'include',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ localPart, label: host }),
    });
    const data = await res.json();
    if (!res.ok) throw new Error(data.error || 'Request failed (' + res.status + ')');
    await navigator.clipboard.writeText(data.address);
    statusEl.textContent = 'Copied: ' + data.address;
  } catch (err) {
    statusEl.textContent = 'Open widget or log in first: ' + (err.message || err);
  }
});
`

  const readme = `VeylDock Quick Alias Browser Extension
======================================

Server URL: ${origin}

Install as an unpacked extension in Chrome / Edge / Brave:
1. Unzip this folder somewhere permanent.
2. Open chrome://extensions (or edge://extensions).
3. Enable "Developer mode" (top right).
4. Click "Load unpacked" and select the unzipped folder.
5. Click the extension icon on any sign-up page to generate <site>.<rand>@yourdomain!
`

  zip.file('manifest.json', JSON.stringify(manifest, null, 2))
  zip.file('popup.html', popupHtml)
  zip.file('popup.js', popupJs)
  zip.file('README.txt', readme)

  const blob = await zip.generateAsync({ type: 'blob' })
  triggerDownloadUrlOrBlob(blob, 'veyldock-quick-alias-extension.zip')
}

