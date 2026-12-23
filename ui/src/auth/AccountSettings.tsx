import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { LogOut } from 'lucide-react'
import { authApi, describeDevice } from '../services/auth'
import ChangePasswordForm from './ChangePasswordForm'
import { useAuth } from './context'
import { card, errorText, secondaryButton } from './styles'

const sessionsKey = ['auth', 'sessions']

const formatTime = (value: string) =>
  new Date(value).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })

export default function AccountSettings() {
  const { user } = useAuth()
  if (user.source === 'homeassistant') {
    return (
      <section className={card} aria-labelledby="account-heading">
        <h2 id="account-heading" className="text-base font-semibold text-gray-900 dark:text-slate-100">Account</h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-slate-400">
          {user.display_name} · {user.username} · {user.role === 'admin' ? 'Admin' : 'User'}
        </p>
        <p className="mt-4 text-sm text-gray-600 dark:text-slate-300">
          Home Assistant signed you in. Change your name or password, or sign out, in Home Assistant.
        </p>
      </section>
    )
  }
  return <LocalAccountSettings />
}

/** A local account's password and signed-in devices. */
function LocalAccountSettings() {
  const { user, signOut } = useAuth()
  const queryClient = useQueryClient()
  const sessions = useQuery({ queryKey: sessionsKey, queryFn: authApi.sessions })
  const end = useMutation({
    mutationFn: authApi.endSession,
    onSettled: () => void queryClient.invalidateQueries({ queryKey: sessionsKey }),
  })

  return (
    <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
      <section className={card} aria-labelledby="account-heading">
        <div className="flex items-start justify-between gap-4">
          <div>
            <h2 id="account-heading" className="text-base font-semibold text-gray-900 dark:text-slate-100">Account</h2>
            <p className="mt-1 text-sm text-gray-500 dark:text-slate-400">
              {user.display_name} · {user.username} · {user.role === 'admin' ? 'Admin' : 'User'}
            </p>
          </div>
          <button type="button" className={secondaryButton} onClick={() => void signOut()}>
            <LogOut aria-hidden="true" className="h-4 w-4" /> Sign out
          </button>
        </div>
        <h3 className="mt-6 text-sm font-semibold text-gray-900 dark:text-slate-100">Change password</h3>
        <div className="mt-3">
          <ChangePasswordForm onChanged={() => void queryClient.invalidateQueries({ queryKey: sessionsKey })} />
        </div>
      </section>

      <section className={card} aria-labelledby="devices-heading">
        <h2 id="devices-heading" className="text-base font-semibold text-gray-900 dark:text-slate-100">Signed-in devices</h2>
        <p className="mt-1 text-sm text-gray-500 dark:text-slate-400">
          A device stays signed in while it is used at least once a month, for up to 90 days.
        </p>
        {sessions.isError && <p className={`${errorText} mt-4`}>{sessions.error.message}</p>}
        {end.isError && <p className={`${errorText} mt-4`} role="alert">{end.error.message}</p>}
        <ul className="mt-4 divide-y divide-gray-100 dark:divide-slate-800">
          {sessions.data?.sessions.map((session) => (
            <li key={session.id} className="flex items-center justify-between gap-4 py-3 text-sm">
              <div className="min-w-0">
                <p className="font-medium text-gray-900 dark:text-slate-100">
                  {describeDevice(session.user_agent)}
                  {session.current && <span className="ml-2 rounded-full bg-primary-50 px-2 py-0.5 text-xs font-semibold text-primary-700 dark:bg-primary-900/30 dark:text-primary-200">This device</span>}
                </p>
                <p className="truncate text-xs text-gray-500 dark:text-slate-400">
                  {session.ip || 'Unknown address'} · last used {formatTime(session.last_seen_at)} · signed in {formatTime(session.created_at)}
                </p>
              </div>
              {!session.current && (
                <button
                  type="button"
                  className="shrink-0 text-sm font-semibold text-red-700 hover:underline disabled:opacity-50 dark:text-red-300"
                  disabled={end.isPending}
                  onClick={() => end.mutate(session.id)}
                >
                  Sign out
                </button>
              )}
            </li>
          ))}
        </ul>
      </section>
    </div>
  )
}
