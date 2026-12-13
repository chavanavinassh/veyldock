import { useState, useEffect, useCallback, useRef, useId } from 'react'
import {
  UserPlus, Search, Edit3, Trash2, Shield, User as UserIcon,
  CheckCircle2, XCircle, Eye, EyeOff, RefreshCw, X,
} from 'lucide-react'
import { adminApi, type AdminUser } from '@/api/admin'
import { ConfirmDialog } from '@/components/ConfirmDialog'
import { InvitesCard } from '@/components/admin/InvitesCard'
import { cn } from '@/lib/utils'

interface Props {
  availableDomains: string[]
  onUsersChanged?: () => void
}

function generateStrongPassword(): string {
  const chars = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnpqrstuvwxyz23456789!@#$%'
  const arr = new Uint8Array(14)
  crypto.getRandomValues(arr)
  return Array.from(arr, b => chars[b % chars.length]).join('')
}

export function UsersTab({ availableDomains, onUsersChanged }: Props) {
  const [users, setUsers] = useState<AdminUser[]>([])
  const [total, setTotal] = useState(0)
  const [query, setQuery] = useState('')
  const [roleFilter, setRoleFilter] = useState<'all' | 'admin' | 'user'>('all')
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  const [modalOpen, setModalOpen] = useState(false)
  const [editingUser, setEditingUser] = useState<AdminUser | null>(null)
  const [deleteTarget, setDeleteTarget] = useState<AdminUser | null>(null)
  const [deleting, setDeleting] = useState(false)

  const tableCaptionId = useId()

  const loadUsers = useCallback(async () => {
    setLoading(true)
    setError('')
    try {
      const res = await adminApi.users(query, roleFilter, 1, 100)
      setUsers(res.users ?? [])
      setTotal(res.total ?? 0)
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to load users')
    } finally {
      setLoading(false)
    }
  }, [query, roleFilter])

  useEffect(() => {
    const t = setTimeout(() => { void loadUsers() }, 150)
    return () => clearTimeout(t)
  }, [loadUsers])

  async function handleToggleActive(u: AdminUser) {
    setError('')
    try {
      await adminApi.updateUser(u.id, { isActive: !u.isActive })
      await loadUsers()
      onUsersChanged?.()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to update user')
    }
  }

  async function handleConfirmDelete() {
    if (!deleteTarget) return
    setDeleting(true)
    setError('')
    try {
      await adminApi.deleteUser(deleteTarget.id)
      setDeleteTarget(null)
      await loadUsers()
      onUsersChanged?.()
    } catch (e) {
      setError(e instanceof Error ? e.message : 'Failed to delete user')
    } finally {
      setDeleting(false)
    }
  }

  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-2">
        <search className="relative flex-1 min-w-[200px]">
          <Search className="absolute left-2.5 top-1/2 -translate-y-1/2 size-3.5 text-muted pointer-events-none" />
          <input
            type="search"
            value={query}
            onChange={e => setQuery(e.target.value)}
            placeholder="Search username, name, or email…"
            aria-label="Search users"
            className="w-full pl-8 pr-3 py-1.5 rounded-lg border border-border bg-surface-1 text-sm text-primary placeholder-muted focus:outline-none focus:border-emerald-500/50 transition-colors"
          />
        </search>

        <div className="flex gap-1">
          {(['all', 'user', 'admin'] as const).map(r => (
            <button
              key={r}
              type="button"
              onClick={() => setRoleFilter(r)}
              className={cn(
                'px-2.5 py-1.5 rounded-lg text-xs font-medium capitalize transition-colors',
                roleFilter === r
                  ? 'bg-emerald-600/20 text-emerald-400 border border-emerald-500/30'
                  : 'border border-border text-muted hover:text-secondary hover:bg-surface-2',
              )}
            >
              {r}
            </button>
          ))}
        </div>

        <button
          type="button"
          onClick={() => { setEditingUser(null); setModalOpen(true) }}
          className="flex items-center gap-1.5 px-3 py-1.5 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold transition-colors"
        >
          <UserPlus className="size-3.5" /> Create User
        </button>
      </div>

      {error && (
        <div role="alert" className="rounded-lg px-3 py-2.5 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
          {error}
        </div>
      )}

      <p id={tableCaptionId} className="text-xs text-muted">
        {total} user{total !== 1 ? 's' : ''} registered
      </p>

      <div className="rounded-xl border border-border overflow-hidden bg-surface-1">
        <div
          tabIndex={0}
          role="region"
          aria-labelledby={tableCaptionId}
          className="table-wrapper max-h-[540px]"
        >
          <table className="mt-responsive-table text-sm">
            <thead>
              <tr className="border-b border-border bg-surface-2 text-left">
                <th className="px-3 py-2.5 text-xs font-semibold text-muted">User</th>
                <th className="px-3 py-2.5 text-xs font-semibold text-muted">Role</th>
                <th className="px-3 py-2.5 text-xs font-semibold text-muted">Status</th>
                <th className="px-3 py-2.5 text-xs font-semibold text-muted">Mailboxes</th>
                <th className="px-3 py-2.5 text-xs font-semibold text-muted">Domains</th>
                <th className="px-3 py-2.5 text-xs font-semibold text-muted">Last Login</th>
                <th className="px-3 py-2.5 text-xs font-semibold text-muted text-right">Actions</th>
              </tr>
            </thead>
            <tbody>
              {loading && users.length === 0 ? (
                <tr>
                  <td colSpan={7} className="px-4 py-10 text-center text-xs text-muted">
                    Loading users…
                  </td>
                </tr>
              ) : users.length === 0 ? (
                <tr>
                  <td colSpan={7} className="px-4 py-10 text-center text-xs text-muted">
                    No users found. Click "Create User" to add an account.
                  </td>
                </tr>
              ) : (
                users.map(u => (
                  <tr key={u.id} className="border-b border-border last:border-0 hover:bg-surface-2/50 transition-colors">
                    <td data-label="User" className="px-3 py-2.5">
                      <div className="font-medium text-primary text-xs">
                        {u.displayName || u.username}
                      </div>
                      <div className="font-mono text-[11px] text-muted">
                        @{u.username}{u.email ? ` · ${u.email}` : ''}
                      </div>
                    </td>
                    <td data-label="Role" className="px-3 py-2.5">
                      <span className={cn(
                        'inline-flex items-center gap-1 px-2 py-0.5 rounded text-[10px] font-semibold uppercase',
                        u.role === 'admin'
                          ? 'bg-emerald-500/15 text-emerald-400 border border-emerald-500/30'
                          : 'bg-surface-2 text-secondary border border-border',
                      )}>
                        {u.role === 'admin' ? <Shield className="size-2.5" /> : <UserIcon className="size-2.5" />}
                        {u.role}
                      </span>
                    </td>
                    <td data-label="Status" className="px-3 py-2.5">
                      <button
                        type="button"
                        onClick={() => void handleToggleActive(u)}
                        className={cn(
                          'inline-flex items-center gap-1 px-2 py-0.5 rounded text-[10px] font-semibold border transition-colors',
                          u.isActive
                            ? 'bg-emerald-500/10 text-emerald-400 border-emerald-500/20 hover:bg-emerald-500/20'
                            : 'bg-red-500/10 text-red-400 border-red-500/20 hover:bg-red-500/20',
                        )}
                        title="Click to toggle account status"
                      >
                        {u.isActive ? <CheckCircle2 className="size-2.5" /> : <XCircle className="size-2.5" />}
                        {u.isActive ? 'Active' : 'Disabled'}
                      </button>
                    </td>
                    <td data-label="Mailboxes" className="px-3 py-2.5 font-mono text-xs text-secondary">
                      {u.activeMailboxes} / {u.maxMailboxes === 0 ? '∞' : u.maxMailboxes}
                    </td>
                    <td data-label="Domains" className="px-3 py-2.5 text-xs text-muted">
                      {u.allowedDomains && u.allowedDomains.length > 0 ? (
                        <span className="font-mono text-[11px]">{u.allowedDomains.join(', ')}</span>
                      ) : (
                        <span>All enabled</span>
                      )}
                    </td>
                    <td data-label="Last Login" className="px-3 py-2.5 text-xs text-muted">
                      {u.lastLoginAt ? new Date(u.lastLoginAt).toLocaleDateString() : 'Never'}
                    </td>
                    <td data-label="Actions" className="px-3 py-2.5 text-right">
                      <div className="inline-flex items-center gap-1">
                        <button
                          type="button"
                          onClick={() => { setEditingUser(u); setModalOpen(true) }}
                          title="Edit user"
                          aria-label={`Edit ${u.username}`}
                          className="p-1.5 rounded text-muted hover:text-primary hover:bg-surface-2 transition-colors"
                        >
                          <Edit3 className="size-3.5" />
                        </button>
                        <button
                          type="button"
                          onClick={() => setDeleteTarget(u)}
                          title="Delete user"
                          aria-label={`Delete ${u.username}`}
                          className="p-1.5 rounded text-muted hover:text-red-400 hover:bg-red-950/20 transition-colors"
                        >
                          <Trash2 className="size-3.5" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </div>

      <InvitesCard availableDomains={availableDomains} />

      <UserFormDialog
        open={modalOpen}
        user={editingUser}
        availableDomains={availableDomains}
        onClose={() => setModalOpen(false)}
        onSaved={() => {
          setModalOpen(false)
          void loadUsers()
          onUsersChanged?.()
        }}
      />

      <ConfirmDialog
        open={Boolean(deleteTarget)}
        title={`Delete user "${deleteTarget?.username ?? ''}"?`}
        description="This will permanently delete the user account and all mailboxes and emails owned by them."
        confirmLabel="Delete user"
        cancelLabel="Cancel"
        danger
        loading={deleting}
        onCancel={() => setDeleteTarget(null)}
        onConfirm={() => void handleConfirmDelete()}
      />
    </div>
  )
}

function UserFormDialog({
  open,
  user,
  availableDomains,
  onClose,
  onSaved,
}: {
  open: boolean
  user: AdminUser | null
  availableDomains: string[]
  onClose: () => void
  onSaved: () => void
}) {
  const dlgRef = useRef<HTMLDialogElement>(null)
  const titleId = useId()
  const usernameId = useId()
  const nameId = useId()
  const emailId = useId()
  const passwordId = useId()
  const quotaId = useId()

  const isEdit = Boolean(user)

  const [username, setUsername] = useState('')
  const [displayName, setDisplayName] = useState('')
  const [email, setEmail] = useState('')
  const [password, setPassword] = useState('')
  const [showPw, setShowPw] = useState(false)
  const [role, setRole] = useState<'user' | 'admin'>('user')
  const [isActive, setIsActive] = useState(true)
  const [maxMailboxes, setMaxMailboxes] = useState(10)
  const [allowedDomains, setAllowedDomains] = useState<string[]>([])
  const [saving, setSaving] = useState(false)
  const [error, setError] = useState('')

  useEffect(() => {
    const dlg = dlgRef.current
    if (!dlg) return
    if (open) {
      setError('')
      setShowPw(false)
      if (user) {
        setUsername(user.username)
        setDisplayName(user.displayName)
        setEmail(user.email ?? '')
        setPassword('')
        setRole(user.role)
        setIsActive(user.isActive)
        setMaxMailboxes(user.maxMailboxes)
        setAllowedDomains(user.allowedDomains ?? [])
      } else {
        setUsername('')
        setDisplayName('')
        setEmail('')
        setPassword('')
        setRole('user')
        setIsActive(true)
        setMaxMailboxes(10)
        setAllowedDomains([])
      }
      if (!dlg.open) dlg.showModal()
    } else if (dlg.open) {
      dlg.close()
    }
  }, [open, user])

  function toggleDomain(dom: string) {
    setAllowedDomains(prev =>
      prev.includes(dom) ? prev.filter(d => d !== dom) : [...prev, dom],
    )
  }

  async function handleSubmit(e: React.FormEvent) {
    e.preventDefault()
    setError('')
    setSaving(true)
    try {
      if (isEdit && user) {
        await adminApi.updateUser(user.id, {
          displayName: displayName.trim(),
          email: email.trim(),
          role,
          isActive,
          maxMailboxes,
          allowedDomains,
          newPassword: password || undefined,
        })
      } else {
        await adminApi.createUser({
          username: username.trim().toLowerCase(),
          displayName: displayName.trim() || undefined,
          email: email.trim() || undefined,
          password,
          role,
          isActive,
          maxMailboxes,
          allowedDomains,
        })
      }
      onSaved()
    } catch (err) {
      setError(err instanceof Error ? err.message : 'Failed to save user')
    } finally {
      setSaving(false)
    }
  }

  return (
    <dialog
      ref={dlgRef}
      aria-labelledby={titleId}
      onCancel={e => { e.preventDefault(); onClose() }}
      className="mt-dialog"
    >
      <form onSubmit={handleSubmit} className="bg-surface-1 border border-border rounded-2xl p-6 shadow-2xl space-y-4">
        <div className="flex items-center justify-between">
          <h1 id={titleId} className="text-base font-semibold text-primary">
            {isEdit ? `Edit user @${user?.username}` : 'Create user account'}
          </h1>
          <button
            type="button"
            onClick={onClose}
            aria-label="Close modal"
            className="icon-btn size-7"
          >
            <X className="size-4" />
          </button>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          {!isEdit && (
            <div>
              <label htmlFor={usernameId} className="text-xs font-medium text-secondary block mb-1">
                Username <span aria-hidden="true">*</span>
              </label>
              <input
                id={usernameId}
                name="username"
                type="text"
                required
                autoComplete="off"
                autoCorrect="off"
                autoCapitalize="none"
                spellCheck={false}
                value={username}
                onChange={e => setUsername(e.target.value)}
                placeholder="alice"
                autoFocus
                className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-xs font-mono text-primary focus:outline-none focus:border-emerald-500/50"
              />
            </div>
          )}

          <div className={isEdit ? 'sm:col-span-2' : ''}>
            <label htmlFor={nameId} className="text-xs font-medium text-secondary block mb-1">
              Display Name
            </label>
            <input
              id={nameId}
              name="displayName"
              type="text"
              autoComplete="name"
              value={displayName}
              onChange={e => setDisplayName(e.target.value)}
              placeholder="Alice Rivera"
              className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-xs text-primary focus:outline-none focus:border-emerald-500/50"
            />
          </div>

          <div>
            <label htmlFor={emailId} className="text-xs font-medium text-secondary block mb-1">
              Contact Email <span className="text-muted">(optional)</span>
            </label>
            <input
              id={emailId}
              name="contactEmail"
              type="email"
              value={email}
              onChange={e => setEmail(e.target.value)}
              placeholder="alice@company.com"
              className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-xs text-primary focus:outline-none focus:border-emerald-500/50"
            />
          </div>

          <div>
            <label htmlFor={quotaId} className="text-xs font-medium text-secondary block mb-1">
              Mailbox Quota <span className="text-muted">(0 = unlimited)</span>
            </label>
            <input
              id={quotaId}
              name="maxMailboxes"
              type="number"
              min={0}
              max={1000}
              value={maxMailboxes}
              onChange={e => setMaxMailboxes(Math.max(0, Number(e.target.value) || 0))}
              className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 text-xs text-primary focus:outline-none focus:border-emerald-500/50"
            />
          </div>
        </div>

        <div>
          <div className="flex items-center justify-between mb-1">
            <label htmlFor={passwordId} className="text-xs font-medium text-secondary">
              {isEdit ? 'Reset Password (leave blank to keep)' : 'Password *'}
            </label>
            <button
              type="button"
              onClick={() => { setPassword(generateStrongPassword()); setShowPw(true) }}
              className="inline-flex items-center gap-1 text-[11px] text-emerald-400 hover:text-emerald-300"
            >
              <RefreshCw className="size-3" /> Generate
            </button>
          </div>
          <div className="relative">
            <input
              id={passwordId}
              name="password"
              type={showPw ? 'text' : 'password'}
              autoComplete="new-password"
              required={!isEdit}
              minLength={password ? 8 : undefined}
              value={password}
              onChange={e => setPassword(e.target.value)}
              placeholder={isEdit ? '•••••••• (unchanged)' : 'Minimum 8 characters'}
              className="w-full bg-surface-0 border border-border rounded-lg px-3 py-2 pr-9 text-xs text-primary focus:outline-none focus:border-emerald-500/50"
            />
            <button
              type="button"
              onClick={() => setShowPw(v => !v)}
              aria-pressed={showPw}
              aria-label={showPw ? 'Hide password' : 'Show password'}
              className="absolute right-2.5 top-1/2 -translate-y-1/2 text-muted hover:text-secondary"
            >
              {showPw ? <EyeOff className="size-3.5" /> : <Eye className="size-3.5" />}
            </button>
          </div>
        </div>

        <div className="grid grid-cols-1 sm:grid-cols-2 gap-3">
          <fieldset>
            <legend className="text-xs font-medium text-secondary mb-1.5">Role</legend>
            <div className="flex gap-2">
              {(['user', 'admin'] as const).map(r => (
                <label
                  key={r}
                  className={cn(
                    'flex-1 flex items-center gap-1.5 px-3 py-2 rounded-lg border text-xs cursor-pointer capitalize',
                    role === r ? 'border-emerald-500/50 bg-emerald-500/10 text-primary' : 'border-border text-secondary',
                  )}
                >
                  <input
                    type="radio"
                    name="role"
                    value={r}
                    checked={role === r}
                    onChange={() => setRole(r)}
                    className="accent-emerald-500"
                  />
                  {r}
                </label>
              ))}
            </div>
          </fieldset>

          <div className="flex items-end pb-1">
            <label className="flex items-center gap-2 text-xs text-secondary cursor-pointer">
              <input
                type="checkbox"
                checked={isActive}
                onChange={e => setIsActive(e.target.checked)}
                className="accent-emerald-500 size-4"
              />
              <span>Account active (can sign in)</span>
            </label>
          </div>
        </div>

        {availableDomains.length > 0 && (
          <fieldset>
            <legend className="text-xs font-medium text-secondary mb-1.5">
              Allowed Domains <span className="text-muted">(leave unchecked to allow all)</span>
            </legend>
            <div className="flex flex-wrap gap-2">
              {availableDomains.map(dom => (
                <label
                  key={dom}
                  className={cn(
                    'inline-flex items-center gap-1.5 px-2.5 py-1 rounded-md border text-[11px] font-mono cursor-pointer',
                    allowedDomains.includes(dom)
                      ? 'border-emerald-500/50 bg-emerald-500/10 text-emerald-300'
                      : 'border-border text-muted hover:text-secondary',
                  )}
                >
                  <input
                    type="checkbox"
                    checked={allowedDomains.includes(dom)}
                    onChange={() => toggleDomain(dom)}
                    className="accent-emerald-500"
                  />
                  {dom}
                </label>
              ))}
            </div>
          </fieldset>
        )}

        {error && (
          <div role="alert" className="rounded-lg px-3 py-2 border bg-red-500/10 border-red-500/20 text-xs text-red-400">
            {error}
          </div>
        )}

        <div className="flex items-center justify-end gap-2 pt-2">
          <button
            type="button"
            onClick={onClose}
            className="px-3.5 py-2 rounded-lg border border-border text-xs text-secondary hover:text-primary"
          >
            Cancel
          </button>
          <button
            type="submit"
            disabled={saving}
            className="px-4 py-2 rounded-lg bg-emerald-600 hover:bg-emerald-500 text-white text-xs font-semibold disabled:opacity-40"
          >
            {saving ? 'Saving…' : isEdit ? 'Save changes' : 'Create user'}
          </button>
        </div>
      </form>
    </dialog>
  )
}
