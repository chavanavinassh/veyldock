import { createContext, useContext, useEffect, useState, useCallback } from 'react'
import { authLogin, authLogout, authMe, getPublicConfig, setStoredApiKey } from '@/api/client'
import type { AuthState, LoginResult, PublicConfig } from '@/types'

interface AuthContextValue {
  auth: AuthState | null
  config: PublicConfig | null
  loading: boolean
  refresh: () => Promise<void>
  login: (username: string, password: string) => Promise<LoginResult>
  logout: () => Promise<void>
  saveApiKey: (key: string) => Promise<void>
}

const AuthContext = createContext<AuthContextValue>({
  auth: null,
  config: null,
  loading: true,
  refresh: async () => {},
  login: async () => ({ status: 'ok' }),
  logout: async () => {},
  saveApiKey: async () => {},
})

export function AuthProvider({ children }: { children: React.ReactNode }) {
  const [auth, setAuth] = useState<AuthState | null>(null)
  const [config, setConfig] = useState<PublicConfig | null>(null)
  const [loading, setLoading] = useState(true)

  const refresh = useCallback(async () => {
    try {
      const [a, c] = await Promise.all([authMe(), getPublicConfig()])
      setAuth(a)
      setConfig(c)
    } catch {
      // keep existing state on transient error
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    void refresh()
  }, [refresh])

  const login = useCallback(async (username: string, password: string): Promise<LoginResult> => {
    const res = await authLogin(username, password)
    if (res.status === 'ok') {
      await refresh()
    }
    return res
  }, [refresh])

  const logout = useCallback(async () => {
    await authLogout()
    try { localStorage.removeItem('veyldock_tabs_v2') } catch { /* ignore */ }
    await refresh()
  }, [refresh])

  const saveApiKey = useCallback(async (key: string) => {
    setStoredApiKey(key)
    await refresh()
  }, [refresh])

  return (
    <AuthContext.Provider value={{ auth, config, loading, refresh, login, logout, saveApiKey }}>
      {children}
    </AuthContext.Provider>
  )
}

export function useAuth() {
  return useContext(AuthContext)
}
