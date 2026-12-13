import { useCallback, useEffect, useId, useState } from 'react'
import QRCode from 'qrcode'
import {
  Check, Copy, Fingerprint, KeyRound, Loader2, ShieldAlert,
  ShieldCheck, Smartphone, Trash2,
} from 'lucide-react'
import { toast } from 'sonner'
import {
  beginTotpSetup, deletePasskey, disableTotp, enableTotp,
  getSecurityOverview, registerPasskey,
} from '@/api/client'
import type { SecurityOverview } from '@/types'
import { cn } from '@/lib/utils'

export function Security2FASection() {
  const [overview, setOverview] = useState<SecurityOverview | null>(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  // TOTP enrollment state
  const [totpSecret, setTotpSecret] = useState('')
  const [qrDataUrl, setQrDataUrl] = useState('')
  const [totpCode, setTotpCode] = useState('')
  const [totpBusy, setTotpBusy] = useState(false)
  const [recoveryCodes, setRecoveryCodes] = useState<string[]>([])
  const [copiedCodes, setCopiedCodes] = useState(false)

  // TOTP disable state
  const [disablePrompt, setDisablePrompt] = useState(false)
  const [disablePw, setDisablePw] = useState('')

  // Passkey registration state
  const [passkeyName, setPasskeyName] = useState('')
  const [passkeyBusy, setPasskeyBusy] = useState(false)

  const totpCodeId = useId()
  const disablePwId = useId()
  const passkeyNameId = useId()

  const load = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const data = await getSecurityOverview()
      setOverview(data)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load 2FA settings')
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void load()
  }, [load])

  async function handleBeginTotp() {
    setTotpBusy(true)
    setError('')
    try {
      const res = await beginTotpSetup()
      const qr = await QRCode.toDataURL(res.otpauthUrl, {
        width: 184,
        margin: 1,
        color: { dark: '#09090b', light: '#ffffff' },
      })
      setTotpSecret(res.secret)
      setQrDataUrl(qr)
      setTotpCode('')
      setRecoveryCodes([])
    } catch (e) {
      toast.error(e instanceof Error ? e.message : 'Failed to start authenticator setup')
    } finally {
      setTotpBusy(false)
    }
  }

  async function handleEnableTotp(e: React.FormEvent) {
    e.preventDefault()
    if (!totpCode.trim()) return
    setTotpBusy(true)
    try {
      const res = await enableTotp(totpCode.trim())
      setRecoveryCodes(res.recoveryCodes ?? [])
      setTotpSecret('')
      setQrDataUrl('')
      setTotpCode('')
      toast.success('Two-factor authentication enabled')
      await load()
    } catch (e) {
      toast.error(e instanceof Error ? e.message : 'Invalid verification code')
    } finally {
      setTotpBusy(false)
    }
  }

  async function handleDisableTotp(e: React.FormEvent) {
    e.preventDefault()
    if (!disablePw) return
    setTotpBusy(true)
    try {
      await disableTotp(disablePw)
      setDisablePw('')
      setDisablePrompt(false)
      setRecoveryCodes([])
      toast.success('Authenticator 2FA disabled')
      await load()
    } catch (e) {
      toast.error(e instanceof Error ? e.message : 'Failed to disable 2FA')
    } finally {
      setTotpBusy(false)
    }
  }

  async function handleRegisterPasskey(e: React.FormEvent) {
    e.preventDefault()
    setPasskeyBusy(true)
    try {
      const created = await registerPasskey(passkeyName.trim() || 'Passkey')
      setPasskeyName('')
      toast.success(`Passkey "${created.name}" added`)
      await load()
    } catch (e) {
      toast.error(e instanceof Error ? e.message : 'Failed to register passkey')
    } finally {
      setPasskeyBusy(false)
    }
  }

  async function handleDeletePasskey(id: string, name: string) {
    try {
      await deletePasskey(id)
      toast.success(`Removed passkey "${name}"`)
      await load()
    } catch (e) {
      toast.error(e instanceof Error ? e.message : 'Failed to delete passkey')
    }
  }

  if (loading && !overview) {
    return (
      <div className="flex items-center gap-2 text-xs text-muted py-2">
        <Loader2 className="size-3.5 animate-spin" /> Loading 2FA &amp; Passkeys…
      </div>
    )
  }

  return (
    <div className="space-y-5">
      {error && (
        <div role="alert" className="rounded-lg px-3 py-2 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
          {error}
        </div>
      )}

      {/* ── Authenticator App (TOTP) ─────────────────────────────── */}
      <div className="rounded-xl border border-border bg-surface-0/70 p-4 space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-start gap-2.5">
            <Smartphone className="size-4 text-emerald-400 shrink-0 mt-0.5" />
            <div>
              <h3 className="text-xs font-semibold text-primary">Authenticator App (TOTP)</h3>
              <p className="text-[11px] text-muted mt-0.5">
                Require a 6-digit code from 1Password, Bitwarden, Google Authenticator, or Aegis on sign-in.
              </p>
            </div>
          </div>
          {overview?.totpEnabled ? (
            <span className="inline-flex items-center gap-1 px-2 py-0.5 rounded-md bg-emerald-500/15 text-emerald-400 border border-emerald-500/30 text-[10px] font-semibold">
              <ShieldCheck className="size-3" /> Active · {overview.recoveryCount} codes left
            </span>
          ) : (
            <span className="px-2 py-0.5 rounded-md bg-surface-2 border border-border text-[10px] font-semibold text-muted">
              Off
            </span>
          )}
        </div>

        {recoveryCodes.length > 0 && (
          <div role="status" className="rounded-xl border border-amber-500/30 bg-amber-500/10 p-3.5 space-y-2.5">
            <div className="flex items-start justify-between gap-2">
              <div className="flex items-center gap-1.5 text-xs font-semibold text-amber-400">
                <ShieldAlert className="size-4 shrink-0" />
                Save these one-time recovery codes now
              </div>
              <button
                type="button"
                onClick={() => {
                  void navigator.clipboard.writeText(recoveryCodes.join('\n')).then(() => {
                    setCopiedCodes(true)
                    setTimeout(() => setCopiedCodes(false), 1800)
                  })
                }}
                className="inline-flex items-center gap-1 px-2 py-1 rounded border border-amber-500/30 bg-surface-0/60 text-[11px] font-medium text-amber-300 hover:bg-surface-0 transition-colors"
              >
                {copiedCodes ? <Check className="size-3" /> : <Copy className="size-3" />}
                {copiedCodes ? 'Copied' : 'Copy all'}
              </button>
            </div>
            <p className="text-[11px] text-secondary">
              Each code works once if you lose access to your authenticator device.
            </p>
            <div className="grid grid-cols-2 sm:grid-cols-4 gap-1.5 font-mono text-xs text-primary">
              {recoveryCodes.map(c => (
                <div key={c} className="px-2 py-1 rounded bg-surface-0 border border-border text-center select-all">
                  {c}
                </div>
              ))}
            </div>
            <button
              type="button"
              onClick={() => setRecoveryCodes([])}
              className="text-[11px] font-medium text-secondary hover:text-primary underline"
            >
              I saved my recovery codes
            </button>
          </div>
        )}

        {!overview?.totpEnabled && !totpSecret && (
          <button
            type="button"
            disabled={totpBusy}
            onClick={() => void handleBeginTotp()}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold disabled:opacity-40 transition-colors"
          >
            {totpBusy ? <Loader2 className="size-3.5 animate-spin" /> : <KeyRound className="size-3.5" />}
            Set up Authenticator
          </button>
        )}

        {totpSecret && (
          <form onSubmit={e => void handleEnableTotp(e)} className="pt-2 border-t border-border space-y-3">
            <div className="flex flex-col sm:flex-row gap-4 items-start">
              {qrDataUrl && (
                <div className="p-2 bg-white rounded-xl border border-border shrink-0">
                  <img src={qrDataUrl} alt="Authenticator TOTP QR code" width={160} height={160} />
                </div>
              )}
              <div className="space-y-2.5 flex-1 min-w-0">
                <p className="text-xs text-secondary leading-relaxed">
                  Scan the QR code in your authenticator app, or enter this secret manually:
                </p>
                <div className="flex items-center gap-1.5">
                  <code className="px-2 py-1 rounded bg-surface-1 border border-border font-mono text-[11px] text-primary break-all select-all">
                    {totpSecret}
                  </code>
                </div>
                <div className="flex flex-wrap items-end gap-2">
                  <div>
                    <label htmlFor={totpCodeId} className="block text-[11px] font-medium text-secondary mb-1">
                      6-digit verification code
                    </label>
                    <input
                      id={totpCodeId}
                      type="text"
                      inputMode="numeric"
                      autoComplete="one-time-code"
                      maxLength={8}
                      required
                      value={totpCode}
                      onChange={e => setTotpCode(e.target.value)}
                      placeholder="123456"
                      className="w-36 bg-surface-1 border border-border rounded-lg px-3 py-1.5 font-mono text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                    />
                  </div>
                  <button
                    type="submit"
                    disabled={totpBusy}
                    className="px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold disabled:opacity-40 transition-colors"
                  >
                    {totpBusy ? 'Verifying…' : 'Verify & Enable'}
                  </button>
                  <button
                    type="button"
                    onClick={() => { setTotpSecret(''); setQrDataUrl('') }}
                    className="px-2.5 py-1.5 rounded-lg border border-border text-xs text-secondary hover:text-primary transition-colors"
                  >
                    Cancel
                  </button>
                </div>
              </div>
            </div>
          </form>
        )}

        {overview?.totpEnabled && (
          <div className="pt-2 border-t border-border">
            {!disablePrompt ? (
              <button
                type="button"
                onClick={() => setDisablePrompt(true)}
                className="text-xs font-medium text-red-400 hover:text-red-300 transition-colors"
              >
                Disable Authenticator 2FA…
              </button>
            ) : (
              <form onSubmit={e => void handleDisableTotp(e)} className="flex flex-wrap items-end gap-2">
                <div>
                  <label htmlFor={disablePwId} className="block text-[11px] font-medium text-secondary mb-1">
                    Confirm account password to disable TOTP
                  </label>
                  <input
                    id={disablePwId}
                    type="password"
                    autoComplete="current-password"
                    required
                    value={disablePw}
                    onChange={e => setDisablePw(e.target.value)}
                    placeholder="Current password"
                    className="w-48 bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-red-500/50"
                  />
                </div>
                <button
                  type="submit"
                  disabled={totpBusy}
                  className="px-3 py-1.5 rounded-lg bg-red-600 hover:bg-red-500 text-white text-xs font-semibold disabled:opacity-40 transition-colors"
                >
                  Confirm Disable
                </button>
                <button
                  type="button"
                  onClick={() => { setDisablePrompt(false); setDisablePw('') }}
                  className="px-2.5 py-1.5 rounded-lg border border-border text-xs text-secondary hover:text-primary transition-colors"
                >
                  Cancel
                </button>
              </form>
            )}
          </div>
        )}
      </div>

      {/* ── FIDO2 / WebAuthn Passkeys ─────────────────────────────── */}
      <div className="rounded-xl border border-border bg-surface-0/70 p-4 space-y-3">
        <div className="flex items-start gap-2.5">
          <Fingerprint className="size-4 text-emerald-400 shrink-0 mt-0.5" />
          <div>
            <h3 className="text-xs font-semibold text-primary">Passkeys &amp; Security Keys</h3>
            <p className="text-[11px] text-muted mt-0.5">
              Sign in passwordlessly or satisfy 2FA with Touch ID, Face ID, Windows Hello, or a hardware YubiKey.
            </p>
          </div>
        </div>

        <form onSubmit={e => void handleRegisterPasskey(e)} className="flex flex-wrap items-end gap-2">
          <div className="flex-1 min-w-[180px]">
            <label htmlFor={passkeyNameId} className="block text-[11px] font-medium text-secondary mb-1">
              Passkey nickname
            </label>
            <input
              id={passkeyNameId}
              type="text"
              spellCheck={false}
              maxLength={60}
              value={passkeyName}
              onChange={e => setPasskeyName(e.target.value)}
              placeholder="e.g. MacBook Touch ID, Pixel 9, YubiKey"
              className="w-full bg-surface-1 border border-border rounded-lg px-2.5 py-1.5 text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
            />
          </div>
          <button
            type="submit"
            disabled={passkeyBusy}
            className="inline-flex items-center gap-1.5 px-3 py-1.5 rounded-lg border border-border bg-surface-1 hover:bg-surface-2 text-primary text-xs font-semibold disabled:opacity-40 transition-colors"
          >
            {passkeyBusy ? <Loader2 className="size-3.5 animate-spin" /> : <Fingerprint className="size-3.5 text-emerald-400" />}
            Register Passkey
          </button>
        </form>

        {overview?.passkeys && overview.passkeys.length > 0 && (
          <ul className="divide-y divide-border rounded-lg border border-border bg-surface-1">
            {overview.passkeys.map(pk => (
              <li key={pk.id} className="flex items-center justify-between gap-2 px-3 py-2 text-xs">
                <div className="min-w-0">
                  <div className="font-medium text-primary truncate">{pk.name}</div>
                  <div className="text-[11px] text-muted">
                    Added {new Date(pk.createdAt).toLocaleDateString()}
                    {pk.lastUsedAt ? ` · Last used ${new Date(pk.lastUsedAt).toLocaleDateString()}` : ''}
                    <span className={cn('ml-1.5 font-mono text-[10px] px-1 py-0.5 rounded bg-surface-2')}>
                      {pk.algorithm === -7 ? 'ES256' : pk.algorithm === -257 ? 'RS256' : `alg ${pk.algorithm}`}
                    </span>
                  </div>
                </div>
                <button
                  type="button"
                  onClick={() => void handleDeletePasskey(pk.id, pk.name)}
                  aria-label={`Remove passkey ${pk.name}`}
                  title="Remove passkey"
                  className="p-1.5 rounded text-muted hover:text-red-400 hover:bg-red-950/20 transition-colors shrink-0"
                >
                  <Trash2 className="size-3.5" />
                </button>
              </li>
            ))}
          </ul>
        )}
      </div>
    </div>
  )
}
