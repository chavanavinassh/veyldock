import { useEffect, useMemo, useRef, useState } from 'react'
import { Bookmark, Check, Copy, Download, ExternalLink, Zap } from 'lucide-react'
import { toast } from 'sonner'
import { buildBookmarkletHref, downloadBrowserExtensionZip } from '@/lib/quickAlias'

interface Props {
  onOpenQuickWidget: (site?: string) => void
}

/** Settings panel section providing one-click site alias generation, bookmarklet install, and MV3 extension export. */
export function QuickAliasSection({ onOpenQuickWidget }: Props) {
  const [site, setSite] = useState('')
  const [copiedBookmarklet, setCopiedBookmarklet] = useState(false)
  const [downloadingExt, setDownloadingExt] = useState(false)
  const bookmarkletAnchorRef = useRef<HTMLAnchorElement>(null)

  const origin = typeof window !== 'undefined' ? window.location.origin : 'https://mail.example.com'
  const bookmarkletHref = useMemo(() => buildBookmarkletHref(origin), [origin])
  const sampleQuickUrl = `${origin}/?quick=${encodeURIComponent(site.trim() || 'github.com')}`

  useEffect(() => {
    if (bookmarkletAnchorRef.current) {
      bookmarkletAnchorRef.current.setAttribute('href', bookmarkletHref)
    }
  }, [bookmarkletHref])

  const handleCopyBookmarklet = () => {
    void navigator.clipboard.writeText(bookmarkletHref).then(() => {
      setCopiedBookmarklet(true)
      setTimeout(() => setCopiedBookmarklet(false), 1800)
      toast.success('Bookmarklet URL copied — paste as a new browser bookmark URL')
    })
  }

  const handleDownloadExtension = async () => {
    setDownloadingExt(true)
    try {
      await downloadBrowserExtensionZip(origin)
      toast.success('Extension ZIP downloaded')
    } catch {
      toast.error('Failed to build browser extension package')
    } finally {
      setDownloadingExt(false)
    }
  }

  return (
    <div className="space-y-4">
      <p className="text-xs text-secondary leading-relaxed">
        Open <code className="font-mono text-primary">{origin}/?quick=github.com</code> on any signup flow, drag the bookmarklet to your bookmarks bar, or load the unpacked browser extension to create <code className="font-mono text-primary">site.&lt;rand&gt;@domain</code> in one click.
      </p>

      <form
        onSubmit={e => {
          e.preventDefault()
          onOpenQuickWidget(site.trim() || 'github.com')
        }}
        className="flex flex-wrap items-center gap-2"
      >
        <input
          value={site}
          onChange={e => setSite(e.target.value)}
          placeholder="Site or domain (e.g. github.com)"
          aria-label="Quick alias target website"
          className="flex-1 min-w-[180px] bg-surface-0 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
        />
        <button
          type="submit"
          className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold transition-colors"
        >
          <Zap className="size-3.5" />
          Generate Alias
        </button>
      </form>

      <div className="rounded-lg border border-border bg-surface-0 p-2.5 flex items-center justify-between gap-2 text-[11px]">
        <code className="font-mono text-muted truncate">{sampleQuickUrl}</code>
        <button
          type="button"
          onClick={() => onOpenQuickWidget(site.trim() || 'github.com')}
          className="inline-flex items-center gap-1 text-emerald-400 hover:text-emerald-300 font-medium shrink-0"
        >
          <ExternalLink className="size-3" /> Test
        </button>
      </div>

      <div className="grid grid-cols-1 sm:grid-cols-2 gap-3 pt-1">
        <div className="rounded-xl border border-border bg-surface-0 p-3 space-y-2">
          <div className="flex items-center gap-1.5 text-xs font-semibold text-primary">
            <Bookmark className="size-3.5 text-emerald-400" />
            <span>One-Click Bookmarklet</span>
          </div>
          <p className="text-[11px] text-secondary">
            Drag this pill to your browser bookmarks bar (no install needed):
          </p>
          <div className="flex items-center gap-2">
            <a
              ref={bookmarkletAnchorRef}
              onClick={e => {
                e.preventDefault()
                handleCopyBookmarklet()
              }}
              className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg bg-emerald-600/20 border border-emerald-500/40 text-emerald-300 text-xs font-semibold cursor-grab active:cursor-grabbing"
              title="Drag to your bookmarks bar or click to copy URL"
            >
              <Zap className="size-3" /> + VeylDock Alias
            </a>
            <button
              type="button"
              onClick={handleCopyBookmarklet}
              className="inline-flex items-center gap-1 px-2 py-1 rounded border border-border text-[11px] text-secondary hover:text-primary"
            >
              {copiedBookmarklet ? <Check className="size-3 text-emerald-400" /> : <Copy className="size-3" />}
              Copy
            </button>
          </div>
        </div>

        <div className="rounded-xl border border-border bg-surface-0 p-3 space-y-2">
          <div className="flex items-center gap-1.5 text-xs font-semibold text-primary">
            <Download className="size-3.5 text-blue-400" />
            <span>Browser Extension (MV3)</span>
          </div>
          <p className="text-[11px] text-secondary">
            Unzip and load unpacked in Chrome, Edge, or Brave (<code className="font-mono">chrome://extensions</code>).
          </p>
          <button
            type="button"
            disabled={downloadingExt}
            onClick={() => void handleDownloadExtension()}
            className="inline-flex items-center gap-1.5 px-2.5 py-1 rounded-lg border border-border bg-surface-1 hover:bg-surface-2 text-xs font-medium text-primary transition-colors disabled:opacity-50"
          >
            <Download className="size-3.5" />
            {downloadingExt ? 'Building ZIP…' : 'Download Extension .zip'}
          </button>
        </div>
      </div>
    </div>
  )
}

