import { useState, type FormEvent } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, KeyRound, LogOut, RefreshCw, Trash2, UserPlus } from 'lucide-react'
import clsx from 'clsx'
import Dialog from '../components/Dialog'
import SectionHeader from '../components/SectionHeader'
import { useAuth } from '../auth/context'
import { card, errorText, input, label, primaryButton, secondaryButton } from '../auth/styles'
import type { Role, User } from '../services/auth'
import { temporaryPassword, usersApi, type UserActivity, type UserChange } from '../services/users'

const usersKey = ['users']

const formatTime = (value: string) =>
  new Date(value).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })

export default function UsersPage() {
  const { user: me } = useAuth()
  const users = useQuery({ queryKey: usersKey, queryFn: usersApi.list })
  const [adding, setAdding] = useState(false)
  const [managing, setManaging] = useState<string | null>(null)
  const managed = users.data?.users.find((user) => user.id === managing)

  return (
    <div className="space-y-8 p-8">
      <SectionHeader
        title="People"
        description="Everyone who can sign in to my-home. Admins can also manage the people here."
        action={
          <button type="button" className={primaryButton} onClick={() => setAdding(true)}>
            <UserPlus aria-hidden="true" className="h-4 w-4" /> Add person
          </button>
        }
      />

      {users.isPending && <p className="text-sm text-gray-500 dark:text-slate-400">Loading people…</p>}
      {users.isError && <p className={errorText}>{users.error.message}</p>}
      {users.data && (
        <section className={clsx(card, 'p-0')}>
          <ul className="divide-y divide-gray-100 dark:divide-slate-800">
            {users.data.users.map((user) => (
              <li key={user.id} className="flex flex-wrap items-center gap-x-6 gap-y-2 px-6 py-4">
                <div className="min-w-0 flex-1">
                  <p className="font-medium text-gray-900 dark:text-slate-100">
                    {user.display_name}
                    {user.id === me.id && <span className="ml-1 font-normal text-gray-500 dark:text-slate-400">(you)</span>}
                  </p>
                  <p className="text-sm text-gray-500 dark:text-slate-400">{user.username}</p>
                </div>
                <div className="flex flex-wrap items-center gap-2 text-xs">
                  <Badge tone={user.role === 'admin' ? 'primary' : 'gray'}>{user.role === 'admin' ? 'Admin' : 'User'}</Badge>
                  {user.disabled && <Badge tone="red">Disabled</Badge>}
                  {!user.disabled && user.must_change_password && <Badge tone="amber">Temporary password</Badge>}
                </div>
                <p className="w-full text-sm text-gray-500 sm:w-56 dark:text-slate-400">
                  {user.last_seen_at ? `Last used ${formatTime(user.last_seen_at)}` : 'Not signed in'}
                  {user.sessions > 0 && ` · ${user.sessions} device${user.sessions === 1 ? '' : 's'}`}
                </p>
                <button type="button" className={secondaryButton} onClick={() => setManaging(user.id)}>Manage</button>
              </li>
            ))}
          </ul>
        </section>
      )}

      <Dialog title="Add a person" open={adding} onClose={() => setAdding(false)}>
        <AddPerson onDone={() => setAdding(false)} />
      </Dialog>
      <Dialog title={managed ? `Manage ${managed.display_name}` : 'Manage'} open={managed !== undefined} onClose={() => setManaging(null)}>
        {/* Keyed so one person's unsaved edits never carry over to another's. */}
        {managed && <ManagePerson key={managed.id} user={managed} isMe={managed.id === me.id} onDeleted={() => setManaging(null)} />}
      </Dialog>
    </div>
  )
}

function Badge({ tone, children }: { tone: 'primary' | 'gray' | 'red' | 'amber'; children: string }) {
  const tones = {
    primary: 'bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-200',
    gray: 'bg-gray-100 text-gray-700 dark:bg-slate-800 dark:text-slate-300',
    red: 'bg-red-50 text-red-700 dark:bg-red-950/50 dark:text-red-300',
    amber: 'bg-amber-50 text-amber-800 dark:bg-amber-950/40 dark:text-amber-200',
  }
  return <span className={clsx('rounded-full px-2 py-0.5 font-semibold', tones[tone])}>{children}</span>
}

function RoleChoice({ value, onChange }: { value: Role; onChange: (role: Role) => void }) {
  return (
    <fieldset className="space-y-2">
      <legend className={label}>Role</legend>
      {([
        ['user', 'User', 'Uses dashboards, the Agent, and tasks.'],
        ['admin', 'Admin', 'Can also add people, reset passwords, and remove access.'],
      ] as const).map(([role, name, hint]) => (
        <label key={role} className="flex cursor-pointer items-start gap-3 rounded-xl border border-gray-200 px-3 py-2 text-sm has-[:checked]:border-primary-600 dark:border-slate-700">
          <input type="radio" name="role" className="mt-1" checked={value === role} onChange={() => onChange(role)} />
          <span>
            <span className="font-medium">{name}</span>
            <span className="block text-gray-500 dark:text-slate-400">{hint}</span>
          </span>
        </label>
      ))}
    </fieldset>
  )
}

/** Shows a temporary password once, to pass on, with a button to copy it. */
function PasswordToShare({ name, password }: { name: string; password: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="space-y-2 rounded-xl bg-green-50 p-4 text-sm text-green-900 dark:bg-green-950/40 dark:text-green-200">
      <p>Give {name} this temporary password. They choose their own when they first sign in. It is not shown again.</p>
      <div className="flex items-center gap-2">
        <code className="flex-1 select-all rounded-lg bg-white px-3 py-2 font-mono text-base text-gray-900 dark:bg-slate-950 dark:text-slate-100">{password}</code>
        <button
          type="button"
          className={secondaryButton}
          onClick={() => void navigator.clipboard?.writeText(password).then(() => setCopied(true))}
          aria-label="Copy the temporary password"
        >
          {copied ? <Check aria-hidden="true" className="h-4 w-4" /> : <Copy aria-hidden="true" className="h-4 w-4" />}
        </button>
      </div>
    </div>
  )
}

function AddPerson({ onDone }: { onDone: () => void }) {
  const queryClient = useQueryClient()
  const [username, setUsername] = useState('')
  const [name, setName] = useState('')
  const [role, setRole] = useState<Role>('user')
  const [password] = useState(temporaryPassword)
  const create = useMutation({
    mutationFn: () => usersApi.create({ username, display_name: name || username, role, password }),
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: usersKey }),
  })

  if (create.isSuccess) {
    return (
      <div className="space-y-4">
        <PasswordToShare name={create.data.user.display_name} password={password} />
        <p className="text-sm text-gray-600 dark:text-slate-300">They sign in as <strong>{create.data.user.username}</strong>.</p>
        <button type="button" className={primaryButton} onClick={onDone}>Done</button>
      </div>
    )
  }

  const submit = (event: FormEvent) => {
    event.preventDefault()
    if (username.trim()) create.mutate()
  }
  return (
    <form onSubmit={submit} className="space-y-4">
      {create.isError && <p className={errorText} role="alert">{create.error.message}</p>}
      <div className="space-y-1.5">
        <label htmlFor="new-username" className={label}>Username</label>
        <input id="new-username" className={input} required autoCapitalize="none" autoCorrect="off" spellCheck={false} autoComplete="off" pattern="[A-Za-z0-9._\-]{1,32}" title="Letters, digits, dots, dashes, or underscores" value={username} onChange={(event) => setUsername(event.target.value)} />
        <p className="text-xs text-gray-500 dark:text-slate-400">What they type to sign in: letters, digits, dots, dashes, or underscores.</p>
      </div>
      <div className="space-y-1.5">
        <label htmlFor="new-name" className={label}>Name</label>
        <input id="new-name" className={input} maxLength={64} autoComplete="off" placeholder={username || 'As shown in the app'} value={name} onChange={(event) => setName(event.target.value)} />
      </div>
      <RoleChoice value={role} onChange={setRole} />
      <button type="submit" className={primaryButton} disabled={create.isPending}>
        <UserPlus aria-hidden="true" className="h-4 w-4" /> {create.isPending ? 'Adding…' : 'Add and show temporary password'}
      </button>
    </form>
  )
}

function ManagePerson({ user, isMe, onDeleted }: { user: UserActivity; isMe: boolean; onDeleted: () => void }) {
  const queryClient = useQueryClient()
  const { signedIn } = useAuth()
  const [name, setName] = useState(user.display_name)
  const [role, setRole] = useState<Role>(user.role)
  const [newPassword, setNewPassword] = useState<string | null>(null)
  const [confirmDelete, setConfirmDelete] = useState(false)
  const refresh = () => void queryClient.invalidateQueries({ queryKey: usersKey })
  const applyToMe = (updated: User) => {
    if (isMe) signedIn(updated)
  }

  const update = useMutation({
    mutationFn: (change: UserChange) => usersApi.update(user.id, change),
    onSuccess: ({ user: updated }) => applyToMe(updated),
    onSettled: refresh,
  })
  const reset = useMutation({
    mutationFn: (password: string) => usersApi.setTemporaryPassword(user.id, password),
    onSettled: refresh,
  })
  const signOut = useMutation({ mutationFn: () => usersApi.signOutEverywhere(user.id), onSettled: refresh })
  const remove = useMutation({
    mutationFn: () => usersApi.remove(user.id),
    onSuccess: () => {
      onDeleted()
      refresh()
    },
  })
  const failure = [update, reset, signOut, remove].find((mutation) => mutation.isError)?.error

  const save = (event: FormEvent) => {
    event.preventDefault()
    const change: UserChange = {}
    if (name.trim() !== user.display_name) change.display_name = name
    if (role !== user.role) change.role = role
    if (Object.keys(change).length > 0) update.mutate(change)
  }

  return (
    <div className="space-y-6">
      {failure && <p className={errorText} role="alert">{failure.message}</p>}

      <form onSubmit={save} className="space-y-4">
        <div className="space-y-1.5">
          <label htmlFor="manage-name" className={label}>Name</label>
          <input id="manage-name" className={input} required maxLength={64} value={name} onChange={(event) => setName(event.target.value)} />
          <p className="text-xs text-gray-500 dark:text-slate-400">Signs in as {user.username}.</p>
        </div>
        <RoleChoice value={role} onChange={setRole} />
        <button type="submit" className={primaryButton} disabled={update.isPending || (name.trim() === user.display_name && role === user.role)}>
          {update.isPending ? 'Saving…' : 'Save'}
        </button>
      </form>

      <section className="space-y-3 border-t border-gray-100 pt-4 dark:border-slate-800">
        <h3 className="text-sm font-semibold">Access</h3>
        {reset.isSuccess && newPassword ? (
          <PasswordToShare name={user.display_name} password={newPassword} />
        ) : newPassword ? (
          <div className="space-y-2 text-sm">
            <p>Set <code className="font-mono">{newPassword}</code> as {user.display_name}’s temporary password? It signs them out everywhere.</p>
            <div className="flex gap-2">
              <button type="button" className={primaryButton} disabled={reset.isPending} onClick={() => reset.mutate(newPassword)}>Set it</button>
              <button type="button" className={secondaryButton} onClick={() => setNewPassword(temporaryPassword())} aria-label="Another password"><RefreshCw aria-hidden="true" className="h-4 w-4" /></button>
              <button type="button" className={secondaryButton} onClick={() => setNewPassword(null)}>Cancel</button>
            </div>
          </div>
        ) : (
          <div className="flex flex-wrap gap-2">
            {!isMe && (
              <button type="button" className={secondaryButton} onClick={() => setNewPassword(temporaryPassword())}>
                <KeyRound aria-hidden="true" className="h-4 w-4" /> Reset password
              </button>
            )}
            <button type="button" className={secondaryButton} disabled={signOut.isPending || user.sessions === 0} onClick={() => signOut.mutate()}>
              <LogOut aria-hidden="true" className="h-4 w-4" /> Sign out everywhere
            </button>
          </div>
        )}
        {isMe && <p className="text-xs text-gray-500 dark:text-slate-400">Change your own password under Settings.</p>}
      </section>

      {!isMe && (
        <section className="space-y-3 border-t border-gray-100 pt-4 dark:border-slate-800">
          <h3 className="text-sm font-semibold">Remove access</h3>
          <div className="flex flex-wrap gap-2">
            <button type="button" className={secondaryButton} disabled={update.isPending} onClick={() => update.mutate({ disabled: !user.disabled })}>
              {user.disabled ? 'Enable' : 'Disable'}
            </button>
            {confirmDelete ? (
              <button type="button" className={clsx(secondaryButton, 'border-red-300 text-red-700 dark:border-red-900 dark:text-red-300')} disabled={remove.isPending} onClick={() => remove.mutate()}>
                <Trash2 aria-hidden="true" className="h-4 w-4" /> Delete {user.display_name} for good
              </button>
            ) : (
              <button type="button" className={clsx(secondaryButton, 'text-red-700 dark:text-red-300')} onClick={() => setConfirmDelete(true)}>
                <Trash2 aria-hidden="true" className="h-4 w-4" /> Delete
              </button>
            )}
          </div>
          <p className="text-xs text-gray-500 dark:text-slate-400">
            Disabling keeps the account and signs it out everywhere, so it can be enabled again. Deleting removes it. Tasks it created keep running.
          </p>
        </section>
      )}
    </div>
  )
}
