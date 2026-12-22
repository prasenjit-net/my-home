import { useState, type FormEvent } from 'react'
import { useMutation } from '@tanstack/react-query'
import { LogIn } from 'lucide-react'
import { LogoFull } from '../components/Logo'
import { authApi, type User } from '../services/auth'
import { card, errorText, input, label, primaryButton } from './styles'

interface LoginPageProps {
  /** No admin exists yet: say how to create one. */
  needsAdmin: boolean
  /** The server could not be asked who is signed in. */
  unreachable: boolean
  onRetry: () => void
  onSignedIn: (user: User) => void
}

export default function LoginPage({ needsAdmin, unreachable, onRetry, onSignedIn }: LoginPageProps) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const login = useMutation({
    mutationFn: () => authApi.login(username, password),
    onSuccess: ({ user }) => onSignedIn(user),
    onError: () => setPassword(''),
  })

  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (username.trim() && password) login.mutate()
  }

  return (
    <main className="flex min-h-screen items-center justify-center bg-gray-50 px-4 py-12 text-gray-900 dark:bg-slate-950 dark:text-slate-100">
      <div className="w-full max-w-sm space-y-6">
        <div className="flex justify-center">
          <LogoFull iconSize={44} />
        </div>

        <form onSubmit={submit} className={`${card} space-y-4`} aria-labelledby="sign-in-heading">
          <h1 id="sign-in-heading" className="text-lg font-semibold">Sign in</h1>

          {unreachable && (
            <p className={errorText} role="alert">
              my-home did not answer.{' '}
              <button type="button" className="font-semibold underline" onClick={onRetry}>Try again</button>
            </p>
          )}
          {needsAdmin && (
            <div className="rounded-lg bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:bg-amber-950/40 dark:text-amber-200">
              <p>No one can sign in yet. On the server, create the first admin:</p>
              <code className="mt-2 block rounded-sm bg-white/70 px-2 py-1 font-mono text-xs dark:bg-black/30">my-home user add &lt;username&gt; --admin</code>
            </div>
          )}
          {login.isError && <p className={errorText} role="alert">{login.error.message}</p>}

          <div className="space-y-1.5">
            <label htmlFor="username" className={label}>Username</label>
            <input
              id="username"
              className={input}
              autoComplete="username"
              autoCapitalize="none"
              autoCorrect="off"
              spellCheck={false}
              autoFocus
              required
              value={username}
              onChange={(event) => setUsername(event.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <label htmlFor="password" className={label}>Password</label>
            <input
              id="password"
              type="password"
              className={input}
              autoComplete="current-password"
              required
              value={password}
              onChange={(event) => setPassword(event.target.value)}
            />
          </div>
          <button type="submit" className={`${primaryButton} w-full`} disabled={login.isPending}>
            <LogIn aria-hidden="true" className="h-4 w-4" />
            {login.isPending ? 'Signing in…' : 'Sign in'}
          </button>
        </form>
      </div>
    </main>
  )
}
