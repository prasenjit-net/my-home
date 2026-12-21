import { useQueryClient } from '@tanstack/react-query'
import { LogOut } from 'lucide-react'
import { LogoFull } from '../components/Logo'
import ChangePasswordForm from './ChangePasswordForm'
import { useAuth } from './context'
import { card, secondaryButton } from './styles'

/** Shown instead of the app to a user signed in with a temporary password. */
export default function ChangePasswordPage() {
  const { user, signOut } = useAuth()
  const queryClient = useQueryClient()
  return (
    <main className="flex min-h-screen items-center justify-center bg-gray-50 px-4 py-12 text-gray-900 dark:bg-slate-950 dark:text-slate-100">
      <div className="w-full max-w-sm space-y-6">
        <div className="flex justify-center">
          <LogoFull iconSize={44} />
        </div>
        <section className={`${card} space-y-4`} aria-labelledby="choose-password-heading">
          <div>
            <h1 id="choose-password-heading" className="text-lg font-semibold">Choose your password</h1>
            <p className="mt-1 text-sm text-gray-500 dark:text-slate-400">
              Hi {user.display_name}. You signed in with a temporary password. Choose your own to continue.
            </p>
          </div>
          <ChangePasswordForm onChanged={() => void queryClient.invalidateQueries({ queryKey: ['auth', 'me'] })} />
        </section>
        <div className="flex justify-center">
          <button type="button" className={secondaryButton} onClick={() => void signOut()}>
            <LogOut aria-hidden="true" className="h-4 w-4" /> Sign out
          </button>
        </div>
      </div>
    </main>
  )
}
