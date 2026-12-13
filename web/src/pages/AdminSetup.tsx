import { useState, useEffect, useId } from 'react'
import { adminApi } from '@/api/admin'
import { useTheme } from '@/contexts/ThemeContext'
import {
  Sun, Moon, Monitor, Eye, EyeOff, ShieldCheck, KeyRound,
  CheckCircle2, Globe, Lock, Users,
} from 'lucide-react'

export default function AdminSetup() {
  const { theme, setTheme } = useTheme()
  const [setupToken, setSetupToken]       = useState('')
  const [requiresToken, setRequiresToken] = useState(false)
  const [username, setUsername]           = useState('admin')
  const [password, setPassword]           = useState('')
  const [confirmPassword, setConfirm]     = useState('')
  const [initialDomain, setInitialDomain] = useState('')
  const [accessMode, setAccessMode]       = useState<'public' | 'private'>('private')
  const [signupMode, setSignupMode]       = useState<'disabled' | 'invite' | 'open'>('disabled')
  const [showPassword, setShowPassword]   = useState(false)
  const [checking, setChecking]           = useState(true)
  const [loading, setLoading]             = useState(false)
  const [error, setError]                 = useState('')
  const [field, setField]                 = useState<'token' | 'password' | 'confirm' | ''>('')

  const tokenId = useId()
  const userId = useId()
  const pwId = useId()
  const confId = useId()
  const domId = useId()

  useEffect(() => {
    adminApi.setupStatus()
      .then(st => {
        if (!st.needsSetup) {
          window.location.href = st.authenticated ? '/admin/dashboard' : '/admin/login'
          return
        }
        setRequiresToken(Boolean(st.requiresSetupToken))
        if (st.accessMode) setAccessMode(st.accessMode)
        if (st.signupMode) setSignupMode(st.signupMode)
        if (st.defaultDomain && st.defaultDomain !== 'localhost') {
          setInitialDomain(st.defaultDomain)
        }
        setChecking(false)
      })
      .catch(() => setChecking(false))
  }, [])

  const themeOptions: Array<{ value: typeof theme; icon: typeof Sun }> = [
    { value: 'dark',   icon: Moon },
    { value: 'light',  icon: Sun },
    { value: 'system', icon: Monitor },
  ]
  const next = themeOptions[(themeOptions.findIndex(t => t.value === theme) + 1) % 3]
  const ThemeIcon = themeOptions.find(t => t.value === theme)?.icon ?? Moon

  const strength = (() => {
    if (!password) return 0
    let s = 0
    if (password.length >= 8)  s++
    if (password.length >= 16) s++
    if (/[A-Z]/.test(password)) s++
    if (/[0-9]/.test(password)) s++
    if (/[^A-Za-z0-9]/.test(password)) s++
    return s
  })()

  const strengthLabel = ['', 'Weak', 'Fair', 'Good', 'Strong', 'Very strong'][strength] ?? ''
  const strengthColor = ['', 'bg-red-500', 'bg-orange-400', 'bg-yellow-400', 'bg-emerald-400', 'bg-emerald-500'][strength] ?? 'bg-emerald-500'

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    setField('')

    if (requiresToken && !setupToken.trim()) {
      setError('Enter the one-time setup token from your server or Docker logs.')
      setField('token')
      return
    }
    if (password.length < 8) {
      setError('Password must be at least 8 characters.')
      setField('password')
      return
    }
    if (password !== confirmPassword) {
      setError('Passwords do not match.')
      setField('confirm')
      return
    }

    setLoading(true)
    try {
      await adminApi.setup({
        setupToken: setupToken.trim(),
        username: username.trim() || 'admin',
        password,
        confirmPassword,
        accessMode,
        signupMode,
        initialDomain: initialDomain.trim() || undefined,
      })
      window.location.href = '/admin/dashboard'
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Setup failed. Please try again.')
    } finally {
      setLoading(false)
    }
  }

  if (checking) {
    return (
      <div className="min-h-dvh bg-surface-0 flex items-center justify-center">
        <div className="size-5 border-2 border-emerald-500 border-t-transparent rounded-full animate-spin" />
      </div>
    )
  }

  return (
    <div className="min-h-dvh bg-surface-0 bg-mesh flex items-center justify-center px-4 py-8 pt-safe pb-safe relative">
      <button
        type="button"
        onClick={() => setTheme(next.value)}
        className="absolute top-4 right-4 icon-btn size-9 border border-border bg-surface-1/80 backdrop-blur-sm shadow-sm"
        title={`Switch theme (current: ${theme})`}
        aria-label={`Switch theme (current: ${theme})`}
      >
        <ThemeIcon className="size-4" />
      </button>

      <div className="w-full max-w-lg">
        <div className="mb-6 text-center">
          <div className="inline-flex items-center gap-2.5 mb-2">
            <img src="/favicon-96x96.png" alt="VeylDock" className="w-9 h-9 rounded-xl object-cover shadow-md" />
            <span className="text-primary font-bold text-2xl tracking-tight">VeylDock</span>
          </div>
          <p className="text-muted text-xs">First-Run Administrator Setup Wizard</p>
        </div>

        <form onSubmit={handleSubmit} className="bg-surface-1/95 backdrop-blur-md border border-border rounded-2xl p-5 sm:p-7 shadow-2xl space-y-5">
          <div className="flex items-start justify-between gap-3">
            <div className="flex items-center gap-2.5">
              <div className="size-9 rounded-xl bg-emerald-500/15 flex items-center justify-center shrink-0">
                <ShieldCheck className="size-4 text-emerald-400" />
              </div>
              <div>
                <h1 className="text-primary font-semibold text-base leading-none">Initialize VeylDock Admin</h1>
                <p className="text-muted text-xs mt-1">Creates your administrator account and saves domain &amp; privacy defaults</p>
              </div>
            </div>
          </div>

          <div className="grid grid-cols-3 gap-1.5 text-[11px] font-medium">
            {[
              { n: '1', label: 'Verify Token' },
              { n: '2', label: 'Admin Account' },
              { n: '3', label: 'Domain & Access' },
            ].map(step => (
              <div key={step.n} className="flex items-center gap-1.5 px-2.5 py-1.5 rounded-lg bg-surface-0/80 border border-border text-secondary">
                <span className="size-4 rounded-full bg-emerald-500/15 text-emerald-400 font-mono text-[10px] font-bold flex items-center justify-center shrink-0">
                  {step.n}
                </span>
                <span className="truncate">{step.label}</span>
              </div>
            ))}
          </div>

          {requiresToken && (
            <div className="rounded-xl border border-emerald-500/25 bg-emerald-500/5 p-3.5 space-y-2">
              <label htmlFor={tokenId} className="text-xs font-semibold text-primary flex items-center gap-1.5">
                <KeyRound className="size-3.5 text-emerald-400" /> One-Time Bootstrap Setup Token
              </label>
              <input
                id={tokenId}
                name="setupToken"
                type="text"
                autoComplete="off"
                spellCheck={false}
                required
                value={setupToken}
                onChange={e => setSetupToken(e.target.value)}
                placeholder="XXXX-XXXX-XXXX-XXXX"
                disabled={loading}
                autoFocus
                className={`w-full bg-surface-0 border rounded-lg px-3 py-2 font-mono text-sm text-primary placeholder-muted focus:outline-none transition-colors ${
                  field === 'token' ? 'border-red-500/60' : 'border-border focus:border-emerald-500/50'
                }`}
              />
              <p className="text-[11px] text-secondary leading-relaxed">
                Find this token in startup logs (<code className="font-mono text-primary">docker compose logs veyldock</code>) or set <code className="font-mono text-primary">ADMIN_SETUP_TOKEN</code> / <code className="font-mono text-primary">ADMIN_PASSWORD</code> in <code className="font-mono text-primary">.env</code>.
              </p>
            </div>
          )}

          <div className="space-y-3">
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label htmlFor={userId} className="text-xs font-medium text-secondary block mb-1.5">Admin Username</label>
                <input
                  id={userId}
                  name="username"
                  type="text"
                  autoComplete="username"
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  required
                  value={username}
                  onChange={e => setUsername(e.target.value)}
                  disabled={loading}
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-sm text-primary focus:outline-none focus:border-emerald-500/50 transition-colors"
                />
              </div>

              <div>
                <label htmlFor={domId} className="text-xs font-medium text-secondary flex items-center gap-1 mb-1.5">
                  <Globe className="size-3 text-muted" /> Primary Mail Domain
                </label>
                <input
                  id={domId}
                  name="initialDomain"
                  type="text"
                  spellCheck={false}
                  autoCapitalize="none"
                  value={initialDomain}
                  onChange={e => setInitialDomain(e.target.value)}
                  placeholder="mail.yourdomain.com"
                  disabled={loading}
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 font-mono text-xs text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                />
              </div>
            </div>

            <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
              <div>
                <label htmlFor={pwId} className="text-xs font-medium text-secondary block mb-1.5">Admin Password (8+ chars)</label>
                <div className="relative">
                  <input
                    id={pwId}
                    name="new-password"
                    type={showPassword ? 'text' : 'password'}
                    value={password}
                    onChange={e => setPassword(e.target.value)}
                    placeholder="••••••••••••"
                    className={`w-full bg-surface-0 border rounded-lg px-3 py-2 pr-9 text-sm text-primary placeholder-muted focus:outline-none transition-colors ${
                      field === 'password' ? 'border-red-500/60' : 'border-border focus:border-emerald-500/50'
                    }`}
                    autoComplete="new-password"
                    minLength={8}
                    required
                    disabled={loading}
                  />
                  <button
                    type="button"
                    onClick={() => setShowPassword(v => !v)}
                    aria-pressed={showPassword}
                    aria-label={showPassword ? 'Hide password' : 'Show password'}
                    className="absolute right-2.5 top-1/2 -translate-y-1/2 text-muted hover:text-secondary transition-colors"
                  >
                    {showPassword ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                  </button>
                </div>
                {password && (
                  <div className="mt-1.5 flex items-center gap-2">
                    <div className="flex gap-0.5 flex-1">
                      {[1, 2, 3, 4, 5].map(i => (
                        <div
                          key={i}
                          className={`h-1 flex-1 rounded-full transition-colors ${
                            i <= strength ? strengthColor : 'bg-surface-3'
                          }`}
                        />
                      ))}
                    </div>
                    <span className="text-[10px] text-muted shrink-0">{strengthLabel}</span>
                  </div>
                )}
              </div>

              <div>
                <label htmlFor={confId} className="text-xs font-medium text-secondary block mb-1.5">Confirm Password</label>
                <input
                  id={confId}
                  name="confirm-password"
                  type={showPassword ? 'text' : 'password'}
                  value={confirmPassword}
                  onChange={e => setConfirm(e.target.value)}
                  placeholder="••••••••••••"
                  className={`w-full bg-surface-0 border rounded-lg px-3 py-2 text-sm text-primary placeholder-muted focus:outline-none transition-colors ${
                    field === 'confirm' ? 'border-red-500/60' : 'border-border focus:border-emerald-500/50'
                  }`}
                  autoComplete="new-password"
                  minLength={8}
                  required
                  disabled={loading}
                />
                {confirmPassword && confirmPassword === password && (
                  <p className="text-[10px] text-emerald-400 mt-1 flex items-center gap-1">
                    <CheckCircle2 className="size-3" /> Passwords match
                  </p>
                )}
              </div>
            </div>
          </div>

          <fieldset className="space-y-2 pt-1 border-t border-border">
            <legend className="text-xs font-medium text-secondary flex items-center gap-1.5 pt-2">
              <Lock className="size-3 text-muted" /> Inbox Access Mode
            </legend>
            <div className="grid grid-cols-1 sm:grid-cols-2 gap-2">
              <label className={`flex items-start gap-2 p-2.5 rounded-lg border cursor-pointer text-xs transition-colors ${
                accessMode === 'private' ? 'border-emerald-500/50 bg-emerald-500/10 text-primary' : 'border-border text-secondary hover:bg-surface-2/60'
              }`}>
                <input
                  type="radio"
                  name="accessMode"
                  value="private"
                  checked={accessMode === 'private'}
                  onChange={() => setAccessMode('private')}
                  className="mt-0.5 accent-emerald-500"
                />
                <span>
                  <strong className="block">Private Workspace</strong>
                  <span className="text-[10px] text-muted">Login required for users &amp; custom aliases</span>
                </span>
              </label>
              <label className={`flex items-start gap-2 p-2.5 rounded-lg border cursor-pointer text-xs transition-colors ${
                accessMode === 'public' ? 'border-emerald-500/50 bg-emerald-500/10 text-primary' : 'border-border text-secondary hover:bg-surface-2/60'
              }`}>
                <input
                  type="radio"
                  name="accessMode"
                  value="public"
                  checked={accessMode === 'public'}
                  onChange={() => setAccessMode('public')}
                  className="mt-0.5 accent-emerald-500"
                />
                <span>
                  <strong className="block">Public Disposable</strong>
                  <span className="text-[10px] text-muted">Anyone can open temp inboxes (+ private logins)</span>
                </span>
              </label>
            </div>
          </fieldset>

          <fieldset className="space-y-2">
            <legend className="text-xs font-medium text-secondary flex items-center gap-1.5">
              <Users className="size-3 text-muted" /> User Registration Policy
            </legend>
            <div className="grid grid-cols-3 gap-2">
              {([
                { val: 'disabled' as const, title: 'Admin Only', sub: 'Manual creation' },
                { val: 'invite' as const, title: 'Invite Links', sub: 'Via invite URL' },
                { val: 'open' as const, title: 'Open Signup', sub: 'Self-service' },
              ]).map(opt => (
                <label
                  key={opt.val}
                  className={`flex items-start gap-2 p-2 rounded-lg border cursor-pointer text-xs transition-colors ${
                    signupMode === opt.val ? 'border-emerald-500/50 bg-emerald-500/10 text-primary' : 'border-border text-secondary hover:bg-surface-2/60'
                  }`}
                >
                  <input
                    type="radio"
                    name="signupMode"
                    value={opt.val}
                    checked={signupMode === opt.val}
                    onChange={() => setSignupMode(opt.val)}
                    className="mt-0.5 accent-emerald-500"
                  />
                  <span className="min-w-0">
                    <strong className="block truncate">{opt.title}</strong>
                    <span className="text-[10px] text-muted block truncate">{opt.sub}</span>
                  </span>
                </label>
              ))}
            </div>
          </fieldset>

          {error && (
            <div role="alert" className="flex items-start gap-2 rounded-lg px-3 py-2.5 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
              <p className="leading-relaxed">{error}</p>
            </div>
          )}

          <button
            type="submit"
            disabled={loading}
            className="w-full bg-emerald-600 hover:bg-emerald-500 text-white text-sm font-semibold rounded-lg py-2.5 mt-1 disabled:opacity-40 transition-colors"
          >
            {loading ? 'Creating admin & signing in…' : 'Complete Admin Setup & Open Dashboard'}
          </button>
        </form>

        <div className="mt-5 flex items-center justify-center gap-4 text-xs text-muted">
          <a href="/login" className="hover:text-secondary transition-colors">User Sign In</a>
          <span>·</span>
          <a href="/" className="hover:text-secondary transition-colors">← Back to inbox</a>
        </div>
      </div>
    </div>
  )
}
