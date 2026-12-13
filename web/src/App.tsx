import { lazy, Suspense } from 'react'
import { Toaster } from 'sonner'
import { ThemeProvider } from '@/contexts/ThemeContext'
import { AuthProvider, useAuth } from '@/contexts/AuthContext'

const InboxPage = lazy(() => import('@/pages/InboxPage'))
const UserLogin = lazy(() => import('@/pages/UserLogin'))
const AdminLogin = lazy(() => import('@/pages/AdminLogin'))
const AdminDashboard = lazy(() => import('@/pages/AdminDashboard'))
const AdminSetup = lazy(() => import('@/pages/AdminSetup'))

function PageSpinner() {
  return (
    <div className="min-h-dvh bg-surface-0 flex items-center justify-center">
      <div className="size-5 border-2 border-emerald-500 border-t-transparent rounded-full animate-spin" />
    </div>
  )
}

function getRoute(): 'admin-login' | 'admin-dashboard' | 'admin-setup' | 'user-login' | 'inbox' {
  const p = window.location.pathname
  if (p === '/admin' || p === '/admin/' || p === '/admin/login') return 'admin-login'
  if (p === '/admin/dashboard') return 'admin-dashboard'
  if (p === '/admin/setup') return 'admin-setup'
  if (p === '/login') return 'user-login'
  return 'inbox'
}

function RootRouter() {
  const route = getRoute()
  const { auth, loading } = useAuth()

  if (route === 'admin-login') return <AdminLogin />
  if (route === 'admin-dashboard') return <AdminDashboard />
  if (route === 'admin-setup') return <AdminSetup />
  if (route === 'user-login') return <UserLogin />

  if (loading) {
    return <PageSpinner />
  }

  // In private mode, require an authenticated user (or admin) session to use the inbox.
  if (auth?.accessMode === 'private' && !auth.authenticated) {
    return <UserLogin />
  }

  return <InboxPage />
}

export default function App() {
  return (
    <ThemeProvider>
      <AuthProvider>
        <Suspense fallback={<PageSpinner />}>
          <RootRouter />
        </Suspense>
        <Toaster
          position="bottom-right"
          toastOptions={{
            classNames: {
              toast: 'bg-surface-3 border border-border text-primary text-sm rounded-lg shadow-lg',
              title: 'font-medium',
              description: 'text-secondary text-xs',
              actionButton: 'bg-accent text-white text-xs rounded px-2 py-1',
              cancelButton: 'text-secondary text-xs',
            },
          }}
        />
      </AuthProvider>
    </ThemeProvider>
  )
}
