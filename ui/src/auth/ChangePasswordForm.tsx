import { useState, type FormEvent } from 'react'
import { useMutation } from '@tanstack/react-query'
import { authApi } from '../services/auth'
import { errorText, input, label, primaryButton } from './styles'

const minLength = 12

/** Changes the signed-in user's password. Other sessions of theirs end. */
export default function ChangePasswordForm({ onChanged }: { onChanged?: () => void }) {
  const [current, setCurrent] = useState('')
  const [next, setNext] = useState('')
  const [again, setAgain] = useState('')
  const [done, setDone] = useState(false)
  const change = useMutation({
    mutationFn: () => authApi.changePassword(current, next),
    onSuccess: () => {
      setCurrent('')
      setNext('')
      setAgain('')
      setDone(true)
      onChanged?.()
    },
  })

  const mismatch = again !== '' && again !== next
  const tooShort = next !== '' && [...next].length < minLength
  const submit = (event: FormEvent) => {
    event.preventDefault()
    setDone(false)
    if (!mismatch && !tooShort && current && next) change.mutate()
  }

  return (
    <form onSubmit={submit} className="space-y-4">
      {change.isError && <p className={errorText} role="alert">{change.error.message}</p>}
      {done && <p className="rounded-lg bg-green-50 px-3 py-2 text-sm text-green-800 dark:bg-green-950/40 dark:text-green-300" role="status">Password changed. Your other devices are signed out.</p>}
      {/* Lets a password manager tell which account this is. */}
      <input type="text" autoComplete="username" hidden readOnly />
      <div className="space-y-1.5">
        <label htmlFor="current-password" className={label}>Current password</label>
        <input id="current-password" type="password" className={input} autoComplete="current-password" required value={current} onChange={(event) => setCurrent(event.target.value)} />
      </div>
      <div className="space-y-1.5">
        <label htmlFor="new-password" className={label}>New password</label>
        <input
          id="new-password"
          type="password"
          className={input}
          autoComplete="new-password"
          required
          minLength={minLength}
          aria-describedby="new-password-hint"
          value={next}
          onChange={(event) => setNext(event.target.value)}
        />
        <p id="new-password-hint" className={tooShort ? 'text-xs text-red-600 dark:text-red-300' : 'text-xs text-gray-500 dark:text-slate-400'}>
          At least {minLength} characters. A few unrelated words work well.
        </p>
      </div>
      <div className="space-y-1.5">
        <label htmlFor="new-password-again" className={label}>New password again</label>
        <input id="new-password-again" type="password" className={input} autoComplete="new-password" required value={again} onChange={(event) => setAgain(event.target.value)} aria-invalid={mismatch} />
        {mismatch && <p className="text-xs text-red-600 dark:text-red-300">The passwords differ.</p>}
      </div>
      <button type="submit" className={primaryButton} disabled={change.isPending || mismatch || tooShort}>
        {change.isPending ? 'Changing…' : 'Change password'}
      </button>
    </form>
  )
}
