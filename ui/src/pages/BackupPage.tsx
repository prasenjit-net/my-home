import { useEffect, useRef, useState, type ChangeEvent, type FormEvent } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { AlertTriangle, CheckCircle2, Download, FileUp, Info } from 'lucide-react'
import clsx from 'clsx'
import SectionHeader from '../components/SectionHeader'
import { useAuth } from '../auth/context'
import { card, errorText, input, label, primaryButton, secondaryButton } from '../auth/styles'
import {
  backupApi,
  describeCounts,
  maxUploadBytes,
  UploadExpiredError,
  type RestoreResult,
  type StagedRestore,
} from '../services/backup'
import { metaApi } from '../services/api'

const dangerButton =
  'inline-flex min-h-11 shrink-0 items-center justify-center gap-2 whitespace-nowrap rounded-xl bg-red-700 px-4 text-sm font-semibold text-white hover:bg-red-800 focus-visible:outline-solid focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-red-600 disabled:cursor-not-allowed disabled:opacity-50'

const formatTime = (value: string) =>
  new Date(value).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' })

export default function BackupPage() {
  const { data: meta } = useQuery({ queryKey: ['meta'], queryFn: metaApi.get, staleTime: Infinity })
  if (meta?.addon) {
    return (
      <div className="space-y-8 p-8">
        <SectionHeader title="Backups" description="Home Assistant backs up my-home." />
        <section className={card}>
          <p className="text-sm text-gray-600 dark:text-slate-300">
            As a Home Assistant add-on, my-home keeps everything in the add-on&apos;s data folder, which Home Assistant&apos;s
            backups include. Back up and restore it under <strong>Settings › System › Backups</strong> in Home Assistant.
          </p>
        </section>
      </div>
    )
  }
  return (
    <div className="space-y-8 p-8">
      <SectionHeader
        title="Backup & restore"
        description="Save everything my-home stores to one file, or replace what it stores with such a file."
      />
      <div className="grid grid-cols-1 gap-6 xl:grid-cols-2">
        <BackupCard />
        <RestoreCard />
      </div>
    </div>
  )
}

function BackupCard() {
  const download = useMutation({ mutationFn: backupApi.download })
  return (
    <section className={clsx(card, 'space-y-4')}>
      <h2 className="text-base font-semibold text-gray-900 dark:text-slate-100">Back up</h2>
      <p className="text-sm text-gray-600 dark:text-slate-300">
        Downloads a zip file holding everyone's accounts, every task and template, and the history of task runs, as
        one JSON file.
      </p>
      <ul className="list-disc space-y-1 pl-5 text-sm text-gray-600 dark:text-slate-300">
        <li>Sign-ins are left out: after a restore, everyone signs in again.</li>
        <li>
          <code>config.yaml</code> and <code>.env</code>, which hold your settings and keys, are left out. Back them up
          separately.
        </li>
      </ul>
      <p className="flex gap-2 rounded-lg bg-amber-50 px-3 py-2 text-sm text-amber-900 dark:bg-amber-950/40 dark:text-amber-200">
        <AlertTriangle aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" />
        The file holds everyone's password hashes. Keep it somewhere only you can reach.
      </p>
      <div className="flex flex-wrap items-center gap-3">
        <button type="button" className={primaryButton} disabled={download.isPending} onClick={() => download.mutate()}>
          <Download aria-hidden="true" className="h-4 w-4" />
          {download.isPending ? 'Preparing backup…' : 'Download backup'}
        </button>
        {download.isSuccess && (
          <p className="text-sm text-gray-600 dark:text-slate-300" role="status">Saved {download.data}.</p>
        )}
      </div>
      {download.isError && <p className={errorText}>{download.error.message}</p>}
    </section>
  )
}

function RestoreCard() {
  const [staged, setStaged] = useState<StagedRestore | null>(null)
  const [restored, setRestored] = useState<RestoreResult | null>(null)
  const [notice, setNotice] = useState('')
  const fileInput = useRef<HTMLInputElement>(null)

  // Cancelling, choosing again, or leaving the page discards an upload
  // waiting to be confirmed. One the restore used is gone already, and
  // asking about it after the session ended would only be refused.
  const used = useRef<string | null>(null)
  const token = staged?.token
  useEffect(() => {
    if (!token) return
    return () => {
      if (used.current !== token) void backupApi.cancel(token)
    }
  }, [token])

  const upload = useMutation({
    mutationFn: backupApi.upload,
    onSuccess: (result) => setStaged(result),
  })

  const choose = (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0]
    // Cleared so choosing the same file again still counts as a change.
    event.target.value = ''
    if (!file) return
    setNotice('')
    upload.reset()
    if (file.size > maxUploadBytes) {
      setNotice('This file is larger than 100 MB. Restore it from the command line: my-home restore <file>.')
      return
    }
    upload.mutate(file)
  }

  const cancel = () => setStaged(null)

  if (restored) return <Restored result={restored} />

  return (
    <section className={clsx(card, 'space-y-4')}>
      <h2 className="text-base font-semibold text-gray-900 dark:text-slate-100">Restore</h2>
      {!staged && (
        <>
          <p className="text-sm text-gray-600 dark:text-slate-300">
            Replace everything my-home stores with a backup: the zip file, or the JSON file inside it. You see what the
            backup holds before anything changes.
          </p>
          <input
            ref={fileInput}
            type="file"
            accept=".zip,.json,application/zip,application/json"
            className="sr-only"
            id="backup-file"
            onChange={choose}
            disabled={upload.isPending}
          />
          <button type="button" className={secondaryButton} disabled={upload.isPending} onClick={() => fileInput.current?.click()}>
            <FileUp aria-hidden="true" className="h-4 w-4" />
            {upload.isPending ? 'Checking backup…' : 'Choose a backup file'}
          </button>
          {notice && <p className={errorText}>{notice}</p>}
          {upload.isError && <p className={errorText}>{upload.error.message}</p>}
        </>
      )}
      {staged && (
        <ConfirmRestore
          staged={staged}
          onCancel={cancel}
          onExpired={(message) => {
            setStaged(null)
            setNotice(message)
          }}
          onRestored={(result) => {
            used.current = staged.token
            setStaged(null)
            setRestored(result)
          }}
        />
      )}
    </section>
  )
}

function ConfirmRestore({
  staged,
  onCancel,
  onExpired,
  onRestored,
}: {
  staged: StagedRestore
  onCancel: () => void
  onExpired: (message: string) => void
  onRestored: (result: RestoreResult) => void
}) {
  const { user } = useAuth()
  const [password, setPassword] = useState('')
  const replace = staged.mode === 'replace'
  const confirm = useMutation({
    mutationFn: () => backupApi.confirm(staged.token, password),
    onSuccess: onRestored,
    onError: (error) => {
      if (error instanceof UploadExpiredError) onExpired(error.message)
      setPassword('')
    },
  })
  const { backup } = staged

  const submit = (event: FormEvent) => {
    event.preventDefault()
    confirm.mutate()
  }

  return (
    <form className="space-y-4" onSubmit={submit}>
      <div className="space-y-1 rounded-xl border border-gray-200 px-4 py-3 text-sm dark:border-slate-700">
        <p className="font-medium text-gray-900 dark:text-slate-100">
          Backup from {formatTime(backup.created_at)}
        </p>
        <p className="text-gray-600 dark:text-slate-300">
          {[backup.created_by && `Made by ${backup.created_by}`, backup.app_version && `with my-home ${backup.app_version}`]
            .filter(Boolean)
            .join(' ')}
        </p>
        <p className="text-gray-600 dark:text-slate-300">It holds {describeCounts(backup.counts)}.</p>
      </div>

      {replace ? (
        <div className="space-y-2 rounded-xl bg-red-50 px-4 py-3 text-sm text-red-800 dark:bg-red-950/50 dark:text-red-200">
          <p className="flex gap-2 font-semibold">
            <AlertTriangle aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" />
            This permanently wipes everything on this server and replaces it with the backup.
          </p>
          <p>
            Now: {describeCounts(staged.current)}
            <br />
            After: {describeCounts(backup.counts)}
          </p>
          <p>Everyone, including you, is signed out and signs in again with an account from the backup.</p>
        </div>
      ) : (
        <p className="flex gap-2 rounded-xl bg-primary-50 px-4 py-3 text-sm text-primary-900 dark:bg-primary-900/30 dark:text-primary-100">
          <Info aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" />
          <span>
            This server has no data yet, so nothing is lost. Your account, <strong>{user.username}</strong>, is replaced
            by the backup's accounts: sign in with one of those afterwards.
          </span>
        </p>
      )}

      {replace && (
        <div className="space-y-1">
          <label htmlFor="restore-password" className={label}>Your password</label>
          <input
            id="restore-password"
            type="password"
            autoComplete="current-password"
            className={input}
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            required
          />
        </div>
      )}

      {confirm.isError && !(confirm.error instanceof UploadExpiredError) && <p className={errorText}>{confirm.error.message}</p>}

      <div className="flex flex-wrap gap-3">
        <button type="submit" className={replace ? dangerButton : primaryButton} disabled={confirm.isPending || (replace && !password)}>
          {confirm.isPending ? 'Restoring…' : replace ? 'Wipe and restore' : 'Restore'}
        </button>
        <button type="button" className={secondaryButton} onClick={onCancel} disabled={confirm.isPending}>
          Cancel
        </button>
      </div>
      <p className="text-xs text-gray-500 dark:text-slate-400">
        The upload is kept until {new Date(staged.expires_at).toLocaleTimeString(undefined, { timeStyle: 'short' })}.
        A copy of the data it replaces is saved on the server first.
      </p>
    </form>
  )
}

function Restored({ result }: { result: RestoreResult }) {
  const { sessionEnded } = useAuth()
  return (
    <section className={clsx(card, 'space-y-4')}>
      <h2 className="text-base font-semibold text-gray-900 dark:text-slate-100">Restore</h2>
      <p className="flex gap-2 rounded-xl bg-green-50 px-4 py-3 text-sm text-green-900 dark:bg-green-950/40 dark:text-green-200" role="status">
        <CheckCircle2 aria-hidden="true" className="mt-0.5 h-4 w-4 shrink-0" />
        Restored {describeCounts(result.counts)}. Everyone has been signed out.
      </p>
      {result.warning && <p className={errorText}>{result.warning}</p>}
      <button type="button" className={primaryButton} onClick={sessionEnded}>Sign in</button>
    </section>
  )
}
