import { createContext, useContext } from 'react'
import type { User } from '../services/auth'

export interface AuthState {
  user: User
  signOut: () => Promise<void>
  /** Replaces the signed-in user, such as after a password change. */
  signedIn: (user: User) => void
  /** Shows the sign-in page after the session ended on the server, such as by a restore. */
  sessionEnded: () => void
}

export const AuthContext = createContext<AuthState | null>(null)

/** The signed-in user. Only components inside AuthProvider's app may call it. */
export function useAuth(): AuthState {
  const state = useContext(AuthContext)
  if (!state) throw new Error('useAuth needs a signed-in user')
  return state
}
