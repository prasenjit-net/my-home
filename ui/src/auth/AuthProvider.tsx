import { useCallback, useEffect, useMemo, type ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { authApi, watchForSignOut, type AuthStatus, type User } from '../services/auth'
import { AuthContext } from './context'
import LoginPage from './LoginPage'
import ChangePasswordPage from './ChangePasswordPage'

const meKey = ['auth', 'me']

/**
 * Shows the app only to a signed-in user, and the sign-in page to anyone
 * else, at whatever address they opened. A user with a temporary password
 * chooses a new one first.
 */
export default function AuthProvider({ children }: { children: ReactNode }) {
  const queryClient = useQueryClient()
  const me = useQuery({ queryKey: meKey, queryFn: authApi.me, retry: false, staleTime: Infinity })

  // A refused API call means the session ended elsewhere: check again.
  useEffect(() => watchForSignOut(() => void queryClient.invalidateQueries({ queryKey: meKey })), [queryClient])

  // Nothing cached for one user may show through to the next.
  const forgetAppData = useCallback(() => {
    queryClient.removeQueries({ predicate: (query) => query.queryKey[0] !== meKey[0] })
  }, [queryClient])

  const signedIn = useCallback((user: User) => {
    forgetAppData()
    queryClient.setQueryData<AuthStatus>(meKey, { user })
  }, [queryClient, forgetAppData])

  const signOut = useCallback(async () => {
    await authApi.logout()
    forgetAppData()
    queryClient.setQueryData<AuthStatus>(meKey, { needs_admin: false })
  }, [queryClient, forgetAppData])

  const sessionEnded = useCallback(() => {
    forgetAppData()
    queryClient.setQueryData<AuthStatus>(meKey, { needs_admin: false })
  }, [queryClient, forgetAppData])

  const user = me.data?.user
  const value = useMemo(() => (user ? { user, signOut, signedIn, sessionEnded } : null), [user, signOut, signedIn, sessionEnded])

  if (me.isPending) {
    return <div className="flex h-screen items-center justify-center bg-gray-50 text-sm text-gray-500 dark:bg-slate-950 dark:text-slate-400">Loading…</div>
  }
  if (!value) {
    return <LoginPage needsAdmin={me.data?.needs_admin === true} unreachable={me.isError} onRetry={() => void me.refetch()} onSignedIn={signedIn} />
  }
  return (
    <AuthContext.Provider value={value}>
      {value.user.must_change_password ? <ChangePasswordPage /> : children}
    </AuthContext.Provider>
  )
}
