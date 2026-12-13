import { useEffect, useId, useState } from 'react'
import {
  ArrowLeft, CheckCircle2, Eye, EyeOff, Fingerprint, KeyRound,
  Lock, Mail, Monitor, Moon, Shield, ShieldCheck, Sun, User, UserPlus,
} from 'lucide-react'
import {
  authVerifyMfa, checkInvite, forgotPassword, loginWithPasskey,
  registerAccount, resetPassword,
} from '@/api/client'
import { useAuth } from '@/contexts/AuthContext'
import { useTheme } from '@/contexts/ThemeContext'
import type { InviteCheckResult } from '@/types'

type Mode = 'login' | 'mfa' | 'register' | 'forgot' | 'reset'

export default function UserLogin({ redirectTo = '/' }: { redirectTo?: string }) {
  const { auth, config, login, refresh } = useAuth()
  const { theme, setTheme } = useTheme()

  const search = typeof window !== 'undefined' ? new URLSearchParams(window.location.search) : null
  const initialInvite = search?.get('invite')?.trim() ?? ''
  const initialReset = search?.get('reset')?.trim() ?? ''

  const [mode, setMode] = useState<Mode>(() => {
    if (initialReset) return 'reset'
    if (initialInvite) return 'register'
    return 'login'
  })

  // Sign-in state
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [showPassword, setShowPassword] = useState(false)

  // 2FA challenge state
  const [mfaToken, setMfaToken] = useState('')
  const [mfaMethods, setMfaMethods] = useState<{ totp: boolean; passkey: boolean }>({ totp: false, passkey: false })
  const [mfaCode, setMfaCode] = useState('')

  // Registration state
  const [inviteToken, setInviteToken] = useState(initialInvite)
  const [inviteInfo, setInviteInfo] = useState<InviteCheckResult | null>(null)
  const [regUsername, setRegUsername] = useState('')
  const [regDisplayName, setRegDisplayName] = useState('')
  const [regEmail, setRegEmail] = useState('')
  const [regPassword, setRegPassword] = useState('')

  // Password recovery state
  const [forgotIdent, setForgotIdent] = useState('')
  const [resetToken, setResetToken] = useState(initialReset)
  const [resetNewPw, setResetNewPw] = useState('')
  const [resetConfirmPw, setResetConfirmPw] = useState('')

  const [loading, setLoading] = useState(false)
  const [error, setError] = useState('')
  const [notice, setNotice] = useState('')

  const usernameId = useId()
  const passwordId = useId()
  const mfaCodeId = useId()
  const inviteTokenId = useId()
  const regUserId = useId()
  const regNameId = useId()
  const regEmailId = useId()
  const regPwId = useId()
  const forgotId = useId()
  const resetTokId = useId()
  const resetPwId = useId()
  const resetConfId = useId()

  useEffect(() => {
    if (!initialInvite) return
    let active = true
    void checkInvite(initialInvite)
      .then(info => {
        if (!active) return
        setInviteInfo(info)
        if (info.email && !info.email.startsWith('@')) {
          setRegEmail(info.email)
        }
      })
      .catch(err => {
        if (active) setError(err instanceof Error ? err.message : 'Invite link is invalid or expired.')
      })
    return () => { active = false }
  }, [initialInvite])

  const themeOptions: Array<{ value: typeof theme; icon: typeof Sun }> = [
    { value: 'dark', icon: Moon },
    { value: 'light', icon: Sun },
    { value: 'system', icon: Monitor },
  ]
  const next = themeOptions[(themeOptions.findIndex(t => t.value === theme) + 1) % 3]
  const ThemeIcon = themeOptions.find(t => t.value === theme)?.icon ?? Moon

  const signupMode = auth?.signupMode ?? config?.signupMode ?? 'disabled'
  const canShowRegister = signupMode !== 'disabled' || Boolean(inviteToken)

  function finishSignIn() {
    if (window.location.pathname === '/login') {
      window.location.href = redirectTo
    }
  }

  async function handleLoginSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (!username.trim() || !password) {
      setError('Please enter your username and password.')
      return
    }
    setLoading(true)
    setError('')
    setNotice('')
    try {
      const res = await login(username.trim(), password)
      if (res.status === 'mfa_required' && res.mfaToken) {
        setMfaToken(res.mfaToken)
        setMfaMethods(res.methods ?? { totp: true, passkey: false })
        setMfaCode('')
        setMode('mfa')
        return
      }
      finishSignIn()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Sign in failed.')
    } finally {
      setLoading(false)
    }
  }

  async function handleVerifyMfa(e: React.FormEvent) {
    e.preventDefault()
    if (!mfaCode.trim()) {
      setError('Enter your 6-digit authenticator code or recovery code.')
      return
    }
    setLoading(true)
    setError('')
    try {
      await authVerifyMfa(mfaToken, mfaCode.trim())
      await refresh()
      finishSignIn()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Invalid verification code.')
    } finally {
      setLoading(false)
    }
  }

  async function handlePasskeySignIn(useMfaToken = false) {
    setLoading(true)
    setError('')
    try {
      await loginWithPasskey(useMfaToken ? { mfaToken } : { username: username.trim() || undefined })
      await refresh()
      finishSignIn()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Passkey authentication failed.')
    } finally {
      setLoading(false)
    }
  }

  async function handleRegisterSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (regPassword.length < 8) {
      setError('Password must be at least 8 characters.')
      return
    }
    setLoading(true)
    setError('')
    try {
      await registerAccount({
        username: regUsername.trim(),
        displayName: regDisplayName.trim() || undefined,
        email: regEmail.trim() || undefined,
        password: regPassword,
        inviteToken: inviteToken.trim() || undefined,
      })
      await refresh()
      finishSignIn()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Registration failed.')
    } finally {
      setLoading(false)
    }
  }

  async function handleForgotSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (!forgotIdent.trim()) {
      setError('Enter your username or recovery email address.')
      return
    }
    setLoading(true)
    setError('')
    setNotice('')
    try {
      const res = await forgotPassword(forgotIdent.trim())
      setNotice(res.message)
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to request password reset.')
    } finally {
      setLoading(false)
    }
  }

  async function handleResetSubmit(e: React.FormEvent) {
    e.preventDefault()
    if (resetNewPw.length < 8) {
      setError('New password must be at least 8 characters.')
      return
    }
    if (resetNewPw !== resetConfirmPw) {
      setError('Passwords do not match.')
      return
    }
    setLoading(true)
    setError('')
    setNotice('')
    try {
      await resetPassword(resetToken.trim(), resetNewPw)
      setNotice('Password updated successfully. You can now sign in.')
      setResetNewPw('')
      setResetConfirmPw('')
      setMode('login')
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Reset token is invalid or expired.')
    } finally {
      setLoading(false)
    }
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
        <div className="mb-7 text-center">
          <div className="inline-flex items-center gap-2.5 mb-2">
            <img src="/favicon-96x96.png" alt="VeylDock" className="w-9 h-9 rounded-xl object-cover shadow-md" />
            <span className="text-primary font-bold text-2xl tracking-tight">VeylDock</span>
          </div>
          <p className="text-muted text-xs">
            {config?.smtpDomain ? `Mail server · ${config.smtpDomain}` : 'Self-hosted email inbox'}
          </p>
        </div>

        {auth?.setupRequired && (
          <div className="mb-4 rounded-2xl border border-emerald-500/35 bg-emerald-500/10 p-4 text-xs text-emerald-700 dark:text-emerald-300 space-y-2.5 shadow-sm">
            <div className="flex items-start gap-2.5">
              <ShieldCheck className="size-4 text-emerald-400 shrink-0 mt-0.5" />
              <div className="min-w-0">
                <p className="font-semibold text-primary">First-Run Admin Setup Required</p>
                <p className="text-[11px] text-secondary mt-0.5 leading-relaxed">
                  Create your administrator account, set your mail domain, and configure user login access on this site.
                </p>
              </div>
            </div>
            <a
              href="/admin/setup"
              className="flex items-center justify-center gap-1.5 w-full px-3 py-2 rounded-xl bg-emerald-600 hover:bg-emerald-500 text-white font-semibold transition-colors"
            >
              <Shield className="size-3.5" />
              Start Admin Setup Wizard
            </a>
          </div>
        )}

        <div className="mb-3 grid grid-cols-2 gap-1 p-1 rounded-xl border border-border bg-surface-1/80 text-xs font-medium">
          <span
            aria-current="page"
            className="flex items-center justify-center gap-1.5 py-1.5 rounded-lg bg-emerald-500/15 text-emerald-400 border border-emerald-500/30 font-semibold"
          >
            <User className="size-3.5" /> User Sign In
          </span>
          <a
            href={auth?.setupRequired ? '/admin/setup' : '/admin/login'}
            className="flex items-center justify-center gap-1.5 py-1.5 rounded-lg text-muted hover:text-primary transition-colors"
          >
            <Shield className="size-3.5" /> {auth?.setupRequired ? 'Admin Setup' : 'Admin Login'}
          </a>
        </div>

        {/* ── Sign In ───────────────────────────────────────────────── */}
        {mode === 'login' && (
          <form onSubmit={e => void handleLoginSubmit(e)} className="bg-surface-1/95 backdrop-blur-md border border-border rounded-2xl p-6 sm:p-7 shadow-2xl space-y-4">
            <div className="flex items-center gap-2.5">
              <div className="size-8 rounded-lg bg-emerald-500/15 flex items-center justify-center">
                <Lock className="size-4 text-emerald-400" />
              </div>
              <div>
                <h1 className="text-primary font-semibold text-base leading-none">Sign in to VeylDock</h1>
                <p className="text-muted text-xs mt-1">Access your private aliases and custom domains</p>
              </div>
            </div>

            {notice && (
              <div role="status" className="rounded-lg px-3 py-2.5 border bg-emerald-500/10 border-emerald-500/20 text-xs text-emerald-400 flex items-start gap-2">
                <CheckCircle2 className="size-3.5 shrink-0 mt-0.5" />
                <span>{notice}</span>
              </div>
            )}

            <div className="space-y-3">
              <div>
                <label htmlFor={usernameId} className="text-xs font-medium text-secondary block mb-1.5">
                  Username
                </label>
                <input
                  id={usernameId}
                  name="username"
                  type="text"
                  autoComplete="username"
                  autoCorrect="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  enterKeyHint="next"
                  required
                  value={username}
                  onChange={e => setUsername(e.target.value)}
                  placeholder="alice"
                  disabled={loading}
                  autoFocus
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2.5 text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                />
              </div>

              <div>
                <div className="flex items-center justify-between mb-1.5">
                  <label htmlFor={passwordId} className="text-xs font-medium text-secondary">
                    Password
                  </label>
                  <button
                    type="button"
                    onClick={() => { setError(''); setNotice(''); setMode('forgot') }}
                    className="text-[11px] text-emerald-400 hover:text-emerald-300 transition-colors"
                  >
                    Forgot password?
                  </button>
                </div>
                <div className="relative">
                  <input
                    id={passwordId}
                    name="password"
                    type={showPassword ? 'text' : 'password'}
                    autoComplete="current-password"
                    enterKeyHint="done"
                    required
                    value={password}
                    onChange={e => setPassword(e.target.value)}
                    placeholder="••••••••••••"
                    disabled={loading}
                    className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2.5 pr-10 text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                  />
                  <button
                    type="button"
                    onClick={() => setShowPassword(v => !v)}
                    aria-pressed={showPassword}
                    aria-label={showPassword ? 'Hide password' : 'Show password'}
                    className="absolute right-2.5 top-1/2 -translate-y-1/2 text-muted hover:text-secondary p-1 transition-colors"
                  >
                    {showPassword ? <EyeOff className="size-4" /> : <Eye className="size-4" />}
                  </button>
                </div>
              </div>

              {error && (
                <div role="alert" className="rounded-lg px-3 py-2.5 border bg-red-500/10 border-red-500/20 text-xs text-red-400 leading-relaxed">
                  {error}
                </div>
              )}

              <button
                type="submit"
                disabled={loading}
                className="w-full bg-emerald-600 hover:bg-emerald-500 text-white text-sm font-semibold rounded-lg py-2.5 disabled:opacity-40 transition-colors"
              >
                {loading ? 'Signing in…' : 'Sign in'}
              </button>

              <button
                type="button"
                disabled={loading}
                onClick={() => void handlePasskeySignIn(false)}
                className="w-full flex items-center justify-center gap-2 border border-border bg-surface-0 hover:bg-surface-2 text-primary text-xs font-semibold rounded-lg py-2.5 disabled:opacity-40 transition-colors"
              >
                <Fingerprint className="size-4 text-emerald-400" />
                Sign in with a Passkey
              </button>
            </div>

            {canShowRegister && (
              <div className="pt-2 border-t border-border text-center">
                <button
                  type="button"
                  onClick={() => { setError(''); setNotice(''); setMode('register') }}
                  className="inline-flex items-center gap-1.5 text-xs font-medium text-emerald-400 hover:text-emerald-300 transition-colors"
                >
                  <UserPlus className="size-3.5" />
                  {signupMode === 'invite' ? 'Have an invite link? Create account' : 'Create a new account'}
                </button>
              </div>
            )}
          </form>
        )}

        {/* ── 2FA Verification Step-Up ──────────────────────────────── */}
        {mode === 'mfa' && (
          <form onSubmit={e => void handleVerifyMfa(e)} className="bg-surface-1/95 backdrop-blur-md border border-border rounded-2xl p-6 sm:p-7 shadow-2xl space-y-4">
            <div className="flex items-center gap-2.5">
              <div className="size-8 rounded-lg bg-emerald-500/15 flex items-center justify-center">
                <ShieldCheck className="size-4 text-emerald-400" />
              </div>
              <div>
                <h1 className="text-primary font-semibold text-base leading-none">Two-Factor Verification</h1>
                <p className="text-muted text-xs mt-1">Verify your identity to finish signing in</p>
              </div>
            </div>

            {mfaMethods.totp && (
              <div>
                <label htmlFor={mfaCodeId} className="text-xs font-medium text-secondary block mb-1.5">
                  Authenticator code or recovery code
                </label>
                <input
                  id={mfaCodeId}
                  type="text"
                  autoComplete="one-time-code"
                  spellCheck={false}
                  autoCapitalize="none"
                  value={mfaCode}
                  onChange={e => setMfaCode(e.target.value)}
                  placeholder="123456 or ABCD-EFGH"
                  disabled={loading}
                  autoFocus
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2.5 font-mono text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
                />
              </div>
            )}

            {error && (
              <div role="alert" className="rounded-lg px-3 py-2.5 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
                {error}
              </div>
            )}

            {mfaMethods.totp && (
              <button
                type="submit"
                disabled={loading}
                className="w-full bg-emerald-600 hover:bg-emerald-500 text-white text-sm font-semibold rounded-lg py-2.5 disabled:opacity-40 transition-colors"
              >
                {loading ? 'Verifying…' : 'Verify Code'}
              </button>
            )}

            {mfaMethods.passkey && (
              <button
                type="button"
                disabled={loading}
                onClick={() => void handlePasskeySignIn(true)}
                className="w-full flex items-center justify-center gap-2 border border-border bg-surface-0 hover:bg-surface-2 text-primary text-xs font-semibold rounded-lg py-2.5 disabled:opacity-40 transition-colors"
              >
                <Fingerprint className="size-4 text-emerald-400" />
                Use Passkey / Security Key
              </button>
            )}

            <button
              type="button"
              onClick={() => { setError(''); setMfaToken(''); setMode('login') }}
              className="inline-flex items-center gap-1 text-xs text-muted hover:text-secondary transition-colors"
            >
              <ArrowLeft className="size-3" /> Back to sign in
            </button>
          </form>
        )}

        {/* ── Invite / Open Registration ────────────────────────────── */}
        {mode === 'register' && (
          <form onSubmit={e => void handleRegisterSubmit(e)} className="bg-surface-1/95 backdrop-blur-md border border-border rounded-2xl p-6 sm:p-7 shadow-2xl space-y-4">
            <div className="flex items-center gap-2.5">
              <div className="size-8 rounded-lg bg-emerald-500/15 flex items-center justify-center">
                <UserPlus className="size-4 text-emerald-400" />
              </div>
              <div>
                <h1 className="text-primary font-semibold text-base leading-none">Create Account</h1>
                <p className="text-muted text-xs mt-1">
                  {inviteInfo ? 'You have been invited to VeylDock' : 'Register your personal VeylDock account'}
                </p>
              </div>
            </div>

            {inviteInfo && (
              <div role="status" className="rounded-lg border border-emerald-500/30 bg-emerald-500/10 px-3 py-2 text-xs text-emerald-400">
                Invite verified · Role: <span className="font-mono uppercase">{inviteInfo.role}</span> · Quota:{' '}
                {inviteInfo.maxMailboxes === 0 ? 'Unlimited' : `${inviteInfo.maxMailboxes} mailboxes`}
                {inviteInfo.email ? ` · Locked to ${inviteInfo.email}` : ''}
              </div>
            )}

            <div className="space-y-3">
              {signupMode === 'invite' && !inviteInfo && (
                <div>
                  <label htmlFor={inviteTokenId} className="text-xs font-medium text-secondary block mb-1">Invite token</label>
                  <input
                    id={inviteTokenId}
                    type="text"
                    spellCheck={false}
                    autoCapitalize="none"
                    required
                    value={inviteToken}
                    onChange={e => setInviteToken(e.target.value)}
                    placeholder="vd_inv_…"
                    className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 font-mono text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                  />
                </div>
              )}

              <div>
                <label htmlFor={regUserId} className="text-xs font-medium text-secondary block mb-1">Username</label>
                <input
                  id={regUserId}
                  type="text"
                  autoComplete="username"
                  spellCheck={false}
                  autoCapitalize="none"
                  required
                  value={regUsername}
                  onChange={e => setRegUsername(e.target.value)}
                  placeholder="alice"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-sm text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>

              <div>
                <label htmlFor={regNameId} className="text-xs font-medium text-secondary block mb-1">Display name (optional)</label>
                <input
                  id={regNameId}
                  type="text"
                  autoComplete="name"
                  value={regDisplayName}
                  onChange={e => setRegDisplayName(e.target.value)}
                  placeholder="Alice"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-sm text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>

              <div>
                <label htmlFor={regEmailId} className="text-xs font-medium text-secondary block mb-1">
                  Recovery email {inviteInfo?.email ? '(required by invite)' : '(recommended for password reset)'}
                </label>
                <input
                  id={regEmailId}
                  type="email"
                  autoComplete="email"
                  spellCheck={false}
                  required={Boolean(inviteInfo?.email)}
                  readOnly={Boolean(inviteInfo?.email && !inviteInfo.email.startsWith('@'))}
                  value={regEmail}
                  onChange={e => setRegEmail(e.target.value)}
                  placeholder="alice@example.com"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-sm text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>

              <div>
                <label htmlFor={regPwId} className="text-xs font-medium text-secondary block mb-1">Password (8+ chars)</label>
                <input
                  id={regPwId}
                  type="password"
                  autoComplete="new-password"
                  minLength={8}
                  required
                  value={regPassword}
                  onChange={e => setRegPassword(e.target.value)}
                  placeholder="••••••••••••"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-sm text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>

              {error && (
                <div role="alert" className="rounded-lg px-3 py-2.5 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
                  {error}
                </div>
              )}

              <button
                type="submit"
                disabled={loading}
                className="w-full bg-emerald-600 hover:bg-emerald-500 text-white text-sm font-semibold rounded-lg py-2.5 disabled:opacity-40 transition-colors"
              >
                {loading ? 'Creating account…' : 'Create Account & Sign in'}
              </button>
            </div>

            <button
              type="button"
              onClick={() => { setError(''); setMode('login') }}
              className="inline-flex items-center gap-1 text-xs text-muted hover:text-secondary transition-colors"
            >
              <ArrowLeft className="size-3" /> Already have an account? Sign in
            </button>
          </form>
        )}

        {/* ── Forgot Password ───────────────────────────────────────── */}
        {mode === 'forgot' && (
          <form onSubmit={e => void handleForgotSubmit(e)} className="bg-surface-1/95 backdrop-blur-md border border-border rounded-2xl p-6 sm:p-7 shadow-2xl space-y-4">
            <div className="flex items-center gap-2.5">
              <div className="size-8 rounded-lg bg-emerald-500/15 flex items-center justify-center">
                <Mail className="size-4 text-emerald-400" />
              </div>
              <div>
                <h1 className="text-primary font-semibold text-base leading-none">Reset Password</h1>
                <p className="text-muted text-xs mt-1">Receive a one-time reset link via recovery email</p>
              </div>
            </div>

            <div>
              <label htmlFor={forgotId} className="text-xs font-medium text-secondary block mb-1.5">
                Username or recovery email
              </label>
              <input
                id={forgotId}
                type="text"
                spellCheck={false}
                autoCapitalize="none"
                required
                value={forgotIdent}
                onChange={e => setForgotIdent(e.target.value)}
                placeholder="alice or alice@example.com"
                className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2.5 text-sm text-primary placeholder-muted outline-none focus:border-emerald-500/50"
              />
            </div>

            {notice && (
              <div role="status" className="rounded-lg px-3 py-2.5 border bg-emerald-500/10 border-emerald-500/20 text-xs text-emerald-400">
                {notice}
              </div>
            )}
            {error && (
              <div role="alert" className="rounded-lg px-3 py-2.5 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
                {error}
              </div>
            )}

            <button
              type="submit"
              disabled={loading}
              className="w-full bg-emerald-600 hover:bg-emerald-500 text-white text-sm font-semibold rounded-lg py-2.5 disabled:opacity-40 transition-colors"
            >
              {loading ? 'Sending…' : 'Send Reset Link'}
            </button>

            <button
              type="button"
              onClick={() => { setError(''); setNotice(''); setMode('login') }}
              className="inline-flex items-center gap-1 text-xs text-muted hover:text-secondary transition-colors"
            >
              <ArrowLeft className="size-3" /> Back to sign in
            </button>
          </form>
        )}

        {/* ── Complete Password Reset ───────────────────────────────── */}
        {mode === 'reset' && (
          <form onSubmit={e => void handleResetSubmit(e)} className="bg-surface-1/95 backdrop-blur-md border border-border rounded-2xl p-6 sm:p-7 shadow-2xl space-y-4">
            <div className="flex items-center gap-2.5">
              <div className="size-8 rounded-lg bg-emerald-500/15 flex items-center justify-center">
                <KeyRound className="size-4 text-emerald-400" />
              </div>
              <div>
                <h1 className="text-primary font-semibold text-base leading-none">Choose New Password</h1>
                <p className="text-muted text-xs mt-1">All previous sessions will be signed out</p>
              </div>
            </div>

            <div className="space-y-3">
              <div>
                <label htmlFor={resetTokId} className="text-xs font-medium text-secondary block mb-1">Reset token</label>
                <input
                  id={resetTokId}
                  type="text"
                  spellCheck={false}
                  autoCapitalize="none"
                  required
                  value={resetToken}
                  onChange={e => setResetToken(e.target.value)}
                  placeholder="vdr_…"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 font-mono text-xs text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>

              <div>
                <label htmlFor={resetPwId} className="text-xs font-medium text-secondary block mb-1">New password (8+ chars)</label>
                <input
                  id={resetPwId}
                  type="password"
                  autoComplete="new-password"
                  minLength={8}
                  required
                  value={resetNewPw}
                  onChange={e => setResetNewPw(e.target.value)}
                  placeholder="••••••••••••"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-sm text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>

              <div>
                <label htmlFor={resetConfId} className="text-xs font-medium text-secondary block mb-1">Confirm new password</label>
                <input
                  id={resetConfId}
                  type="password"
                  autoComplete="new-password"
                  minLength={8}
                  required
                  value={resetConfirmPw}
                  onChange={e => setResetConfirmPw(e.target.value)}
                  placeholder="••••••••••••"
                  className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-sm text-primary placeholder-muted outline-none focus:border-emerald-500/50"
                />
              </div>

              {error && (
                <div role="alert" className="rounded-lg px-3 py-2.5 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
                  {error}
                </div>
              )}

              <button
                type="submit"
                disabled={loading}
                className="w-full bg-emerald-600 hover:bg-emerald-500 text-white text-sm font-semibold rounded-lg py-2.5 disabled:opacity-40 transition-colors"
              >
                {loading ? 'Updating…' : 'Set New Password'}
              </button>
            </div>

            <button
              type="button"
              onClick={() => { setError(''); setMode('login') }}
              className="inline-flex items-center gap-1 text-xs text-muted hover:text-secondary transition-colors"
            >
              <ArrowLeft className="size-3" /> Back to sign in
            </button>
          </form>
        )}

        <div className="mt-5 flex items-center justify-center gap-4 text-xs text-muted">
          {auth?.accessMode === 'public' && (
            <a href="/" className="hover:text-secondary transition-colors">← Public inbox</a>
          )}
          <a href="/admin" className="inline-flex items-center gap-1 hover:text-secondary transition-colors">
            <Shield className="size-3" /> Admin Panel
          </a>
        </div>
      </div>
    </div>
  )
}
