import { useState, useEffect, useId } from 'react'
import { adminApi } from '@/api/admin'
import { useTheme } from '@/contexts/ThemeContext'
import { Sun, Moon, Monitor, Eye, EyeOff, Shield, User } from 'lucide-react'

type ErrorCode = 'needs_setup' | 'locked_out' | 'wrong_password' | 'empty_password' | 'bad_request' | 'network' | ''

function errorStyles(code: ErrorCode) {
  if (code === 'locked_out') return 'bg-orange-500/10 border-orange-500/20 text-orange-400'
  if (code === 'needs_setup') return 'bg-blue-500/10 border-blue-500/20 text-blue-400'
  return 'bg-red-500/10 border-red-500/20 text-red-400'
}

export default function AdminLogin() {
  const { theme, setTheme } = useTheme()
  const [username, setUsername]     = useState('admin')
  const [password, setPassword]     = useState('')
  const [showPw, setShowPw]         = useState(false)
  const [envOverride, setEnvOverride] = useState(false)
  const [error, setError]           = useState('')
  const [errorCode, setErrorCode]   = useState<ErrorCode>('')
  const [loading, setLoading]       = useState(false)
  const [checking, setChecking]     = useState(true)

  const userId = useId()
  const pwId = useId()

  useEffect(() => {
    adminApi.setupStatus()
      .then(st => {
        if (st.needsSetup) {
          window.location.href = '/admin/setup'
          return
        }
        if (st.authenticated) {
          window.location.href = '/admin/dashboard'
          return
        }
        setEnvOverride(Boolean(st.envOverride))
        setChecking(false)
      })
      .catch(() => setChecking(false))
  }, [])

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (!password) {
      setError('Please enter your password.')
      setErrorCode('empty_password')
      return
    }
    setLoading(true)
    setError('')
    setErrorCode('')
    try {
      await adminApi.login(password, username.trim())
      window.location.href = '/admin/dashboard'
    } catch (err) {
      const msg = err instanceof Error ? err.message : 'Login failed. Please try again.'
      setError(msg)
      if (msg.includes('locked') || msg.includes('lockout') || msg.includes('Too many'))
        setErrorCode('locked_out')
      else if (msg.includes('setup'))
        setErrorCode('needs_setup')
      else
        setErrorCode('wrong_password')
    } finally {
      setLoading(false)
    }
  }

  const themeOptions: Array<{ value: typeof theme; icon: typeof Sun }> = [
    { value: 'dark',   icon: Moon },
    { value: 'light',  icon: Sun },
    { value: 'system', icon: Monitor },
  ]
  const next = themeOptions[(themeOptions.findIndex(t => t.value === theme) + 1) % 3]
  const ThemeIcon = themeOptions.find(t => t.value === theme)?.icon ?? Moon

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

      <div className="w-full max-w-sm">
        <div className="mb-6 text-center">
          <div className="inline-flex items-center gap-2.5 mb-2">
            <img src="/favicon-96x96.png" alt="VeylDock" className="w-9 h-9 rounded-xl object-cover shadow-md" />
            <span className="text-primary font-bold text-2xl tracking-tight">VeylDock</span>
          </div>
          <p className="text-muted text-xs">Administrator Console</p>
        </div>

        <div className="mb-3 grid grid-cols-2 gap-1 p-1 rounded-xl border border-border bg-surface-1/80 text-xs font-medium">
          <a
            href="/login"
            className="flex items-center justify-center gap-1.5 py-1.5 rounded-lg text-muted hover:text-primary transition-colors"
          >
            <User className="size-3.5" /> User Sign In
          </a>
          <span
            aria-current="page"
            className="flex items-center justify-center gap-1.5 py-1.5 rounded-lg bg-emerald-500/15 text-emerald-400 border border-emerald-500/30 font-semibold"
          >
            <Shield className="size-3.5" /> Admin Login
          </span>
        </div>

        {errorCode === 'needs_setup' ? (
          <div className="bg-surface-1/95 backdrop-blur-md border border-border rounded-2xl p-6 sm:p-7 shadow-2xl space-y-4 text-center">
            <h1 className="text-primary font-semibold text-base mb-1">Admin Setup Required</h1>
            <p className="text-secondary text-sm leading-relaxed">
              The administrator account has not been configured yet.
            </p>
            <a
              href="/admin/setup"
              className="block w-full bg-emerald-600 hover:bg-emerald-500 text-white text-sm font-semibold rounded-lg py-2.5 text-center transition-colors"
            >
              Open First-Run Setup Wizard
            </a>
          </div>
        ) : (
          <form onSubmit={handleSubmit} className="bg-surface-1/95 backdrop-blur-md border border-border rounded-2xl p-6 sm:p-7 shadow-2xl">
            <div className="flex items-center justify-between gap-2 mb-5">
              <div className="flex items-center gap-2.5">
                <div className="size-8 rounded-lg bg-emerald-500/15 flex items-center justify-center">
                  <Shield className="size-4 text-emerald-400" />
                </div>
                <div>
                  <h1 className="text-primary font-semibold text-base leading-none">Sign in to Admin</h1>
                  <p className="text-muted text-[11px] mt-1">Manage users, domains, DKIM &amp; backups</p>
                </div>
              </div>
              {envOverride && (
                <span className="px-2 py-0.5 rounded bg-surface-2 border border-border text-[10px] font-mono text-muted">
                  ENV
                </span>
              )}
            </div>

            <div className="space-y-3">
              <div>
                <label htmlFor={userId} className="text-xs font-medium text-secondary block mb-1.5">Admin Username</label>
                <input
                  id={userId}
                  name="username"
                  type="text"
                  value={username}
                  onChange={e => setUsername(e.target.value)}
                  placeholder="admin"
                  autoComplete="username"
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  enterKeyHint="next"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2.5 text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                  disabled={loading}
                />
              </div>

              <div>
                <label htmlFor={pwId} className="text-xs font-medium text-secondary block mb-1.5">Password</label>
                <div className="relative">
                  <input
                    id={pwId}
                    name="password"
                    type={showPw ? 'text' : 'password'}
                    value={password}
                    onChange={e => setPassword(e.target.value)}
                    placeholder="••••••••••••"
                    className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2.5 pr-10 text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                    autoFocus
                    autoComplete="current-password"
                    enterKeyHint="done"
                    required
                    disabled={loading}
                  />
                  <button
                    type="button"
                    onClick={() => setShowPw(v => !v)}
                    aria-pressed={showPw}
                    aria-label={showPw ? 'Hide password' : 'Show password'}
                    className="absolute right-2.5 top-1/2 -translate-y-1/2 text-muted hover:text-secondary p-1"
                  >
                    {showPw ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                  </button>
                </div>
              </div>

              {error && (
                <div role="alert" className={`flex items-start gap-2 rounded-lg px-3 py-2.5 border text-xs ${errorStyles(errorCode)}`}>
                  <p className="leading-relaxed">{error}</p>
                </div>
              )}

              <button
                type="submit"
                disabled={loading}
                className="w-full bg-emerald-600 hover:bg-emerald-500 text-white text-sm font-semibold rounded-lg py-2.5 mt-1 disabled:opacity-40 transition-colors"
              >
                {loading ? 'Signing in…' : 'Sign in to Admin Dashboard'}
              </button>
            </div>
          </form>
        )}

        <p className="text-center mt-5">
          <a href="/" className="text-muted text-xs hover:text-secondary transition-colors">← Back to inbox</a>
        </p>
      </div>
    </div>
  )
}
