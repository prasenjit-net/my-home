import { useEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useQuery, useQueryClient } from '@tanstack/react-query'
import clsx from 'clsx'
import { card, errorText, input, label, primaryButton, secondaryButton } from '../auth/styles'
import {
  SettingsError, settingsApi, waitForServer,
  type SecretName, type SettingsResponse, type SettingsValues,
} from '../services/settings'

const settingsKey = ['settings']

type Phase = 'editing' | 'saving' | 'restarting' | 'saved' | 'moved' | 'manual'

/** Admins' form for the saved settings: app, Home Assistant, Agent, and server. */
export default function AppSettingsForm() {
  const query = useQuery({ queryKey: settingsKey, queryFn: settingsApi.get, retry: false, refetchOnWindowFocus: false })
  if (query.isPending) return <p className="text-sm text-gray-500 dark:text-slate-400">Loading settings…</p>
  if (query.isError) return <p className={errorText}>{query.error.message}</p>
  return <Form data={query.data} />
}

function Form({ data }: { data: SettingsResponse }) {
  const queryClient = useQueryClient()
  const [values, setValues] = useState<SettingsValues>(data.values)
  const [clear, setClear] = useState<SecretName[]>([])
  const [phase, setPhase] = useState<Phase>('editing')
  const [error, setError] = useState('')
  const [fields, setFields] = useState<Record<string, string>>({})
  const abort = useRef<AbortController | null>(null)
  // After a save the server's values come back: show them, and drop edits.
  const [seen, setSeen] = useState(data)
  if (seen !== data) {
    setSeen(data)
    setValues(data.values)
    setClear([])
  }
  useEffect(() => () => abort.current?.abort(), [])

  const busy = phase === 'saving' || phase === 'restarting'
  const provider = data.providers.find((p) => p.Name === values.provider) ?? data.providers[0]
  const set = <K extends keyof SettingsValues>(key: K, value: SettingsValues[K]) => {
    setValues((current) => ({ ...current, [key]: value }))
    setFields((current) => ({ ...current, [key]: '' }))
    if (phase !== 'editing') setPhase('editing')
  }
  const toggleClear = (name: SecretName) =>
    setClear((current) => (current.includes(name) ? current.filter((n) => n !== name) : [...current, name]))

  // The key shown is the chosen provider's. Switching away from the saved
  // provider means its key is not the saved one.
  const providerChanged = values.provider !== data.values.provider
  const apiKeySaved = data.secrets.apiKey && !providerChanged

  async function submit(event: FormEvent) {
    event.preventDefault()
    setError('')
    setFields({})
    setPhase('saving')
    try {
      const { restarting } = await settingsApi.save(values, clear)
      const addressChanged = !data.addon && (values.port !== data.values.port || values.host !== data.values.host)
      if (!restarting) {
        setPhase('manual')
        return
      }
      if (addressChanged) {
        setPhase('moved')
        return
      }
      setPhase('restarting')
      abort.current = new AbortController()
      const back = await waitForServer(abort.current.signal)
      if (abort.current.signal.aborted) return
      if (!back) {
        setError('my-home did not come back. Check its log.')
        setPhase('editing')
        return
      }
      await Promise.all([
        queryClient.invalidateQueries({ queryKey: settingsKey }),
        queryClient.invalidateQueries({ queryKey: ['meta'] }),
      ])
      setPhase('saved')
    } catch (err) {
      if (err instanceof SettingsError) {
        setError(err.message)
        setFields(err.fields)
      } else {
        setError('Could not reach my-home.')
      }
      setPhase('editing')
    }
  }

  return (
    <form onSubmit={submit} className="space-y-6" noValidate>
      <Section title="App">
        <div className="grid gap-4 md:grid-cols-2">
          <Field label="Name" error={fields.name}>
            <input className={input} value={values.name} onChange={(e) => set('name', e.target.value)} required />
          </Field>
          <Field label="Environment" error={fields.env}>
            <select className={input} value={values.env} onChange={(e) => set('env', e.target.value)}>
              <option>production</option>
              <option>development</option>
            </select>
          </Field>
        </div>
        <Field label="Address people open my-home at" hint="Notifications link to it, such as https://home.example.com." error={fields.url}>
          <input className={input} inputMode="url" value={values.url} onChange={(e) => set('url', e.target.value)} required />
        </Field>
      </Section>

      <Section title="Home Assistant">
        {data.addon ? (
          <p className="text-sm text-gray-600 dark:text-slate-400">
            Connected through the Home Assistant Supervisor. There is nothing to set.
          </p>
        ) : (
          <>
            <Field label="URL" hint="Such as http://homeassistant.local:8123. Leave empty to turn it off." error={fields.haURL}>
              <input className={input} inputMode="url" value={values.haURL} onChange={(e) => set('haURL', e.target.value)} />
            </Field>
            <Secret
              label="Long-lived access token" hint="From your Home Assistant profile's Security tab."
              saved={data.secrets.haToken} value={values.haToken} removed={clear.includes('haToken')}
              onChange={(v) => set('haToken', v)} onToggleRemove={() => toggleClear('haToken')} error={fields.haToken}
            />
          </>
        )}
      </Section>

      <Section title="Agent">
        <div className="grid gap-4 md:grid-cols-2">
          <Field label="Model provider" error={fields.provider}>
            <select className={input} value={values.provider} onChange={(e) => set('provider', e.target.value)}>
              {data.providers.map((p) => <option key={p.Name} value={p.Name}>{p.Label}</option>)}
            </select>
          </Field>
          <Field label="Model" hint="Empty uses the default." error={fields.model}>
            <input className={input} value={values.model} placeholder={provider?.DefaultModel} onChange={(e) => set('model', e.target.value)} />
          </Field>
        </div>
        <Secret
          label={`${provider?.Label ?? ''} API key`} saved={apiKeySaved} value={values.apiKey}
          removed={clear.includes('apiKey')} onChange={(v) => set('apiKey', v)} onToggleRemove={() => toggleClear('apiKey')}
          error={fields.apiKey}
        />
        <Secret
          label="Gemini API key" hint="For talking to the Agent by voice."
          saved={data.secrets.gemini} value={values.gemini} removed={clear.includes('gemini')}
          onChange={(v) => set('gemini', v)} onToggleRemove={() => toggleClear('gemini')} error={fields.gemini}
        />
      </Section>

      <Section title="Server">
        {data.addon ? (
          <p className="text-sm text-gray-600 dark:text-slate-400">
            The add-on listens on port 8080 inside Home Assistant. Change the port it is reachable at on the add-on&rsquo;s Network tab.
          </p>
        ) : (
          <div className="grid gap-4 md:grid-cols-2">
            <Field label="Listen on" hint="0.0.0.0 for your network, 127.0.0.1 for this machine only." error={fields.host}>
              <input className={input} value={values.host} onChange={(e) => set('host', e.target.value)} required />
            </Field>
            <Field label="Port" error={fields.port}>
              <input
                className={input} type="number" min={1} max={65535} value={values.port}
                onChange={(e) => set('port', Number(e.target.value))} required
              />
            </Field>
          </div>
        )}
        <div className="grid gap-4 md:grid-cols-2">
          <Field label="Log level" error={fields.logLevel}>
            <select className={input} value={values.logLevel} onChange={(e) => set('logLevel', e.target.value)}>
              <option>debug</option>
              <option>info</option>
              <option>warn</option>
              <option>error</option>
            </select>
          </Field>
          <Field label="Database file" hint="Fixed: moving it would leave your data behind.">
            <input className={clsx(input, 'opacity-70')} value={data.values.database} readOnly />
          </Field>
        </div>
      </Section>

      {error && <p role="alert" className={errorText}>{error}</p>}
      <Status phase={phase} canRestart={data.can_restart} port={values.port} />

      <div className="flex flex-wrap items-center gap-3">
        <button type="submit" className={primaryButton} disabled={busy}>
          {phase === 'saving' ? 'Saving…' : phase === 'restarting' ? 'Restarting…' : data.can_restart ? 'Save and restart' : 'Save'}
        </button>
        <button
          type="button" className={secondaryButton} disabled={busy}
          onClick={() => { setValues(data.values); setClear([]); setFields({}); setError(''); setPhase('editing') }}
        >
          Discard changes
        </button>
      </div>
    </form>
  )
}

function Status({ phase, canRestart, port }: { phase: Phase; canRestart: boolean; port: number }) {
  const message: Partial<Record<Phase, string>> = {
    restarting: 'Saved. my-home is restarting to apply the changes…',
    saved: 'Saved. The changes are in effect.',
    moved: `Saved. my-home is restarting and now listens on port ${port}: open it at the new address.`,
    manual: canRestart ? '' : 'Saved. Restart my-home for the changes to take effect.',
  }
  const text = message[phase]
  return text ? <p role="status" className="rounded-lg bg-green-50 px-3 py-2 text-sm text-green-800 dark:bg-green-950/50 dark:text-green-300">{text}</p> : null
}

function Section({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className={clsx(card, 'space-y-4')}>
      <h2 className="text-base font-semibold text-gray-900 dark:text-slate-100">{title}</h2>
      {children}
    </section>
  )
}

function Field({ label: text, hint, error, children }: { label: string; hint?: string; error?: string; children: ReactNode }) {
  return (
    <label className="flex flex-col gap-1">
      <span className={label}>{text}</span>
      {hint && <span className="text-xs text-gray-500 dark:text-slate-400">{hint}</span>}
      {error && <span className="text-xs text-red-600 dark:text-red-300">{error}</span>}
      <span className="mt-auto pt-1">{children}</span>
    </label>
  )
}

/** A secret the server never sends back: blank keeps the saved one. */
function Secret(props: {
  label: string; hint?: string; saved: boolean; value: string; removed: boolean
  onChange: (value: string) => void; onToggleRemove: () => void; error?: string
}) {
  const { saved, removed } = props
  return (
    <Field label={props.label} hint={props.hint} error={props.error}>
      <span className="flex items-center gap-3">
        <input
          className={input} type="password" autoComplete="off" value={props.value} disabled={removed}
          placeholder={removed ? 'Will be removed' : saved ? 'Saved. Leave blank to keep it.' : 'Not set'}
          onChange={(e) => props.onChange(e.target.value)}
        />
        {saved && (
          <button type="button" className={clsx(secondaryButton, removed && 'border-red-400 text-red-700 dark:text-red-300')} onClick={props.onToggleRemove}>
            {removed ? 'Keep it' : 'Remove'}
          </button>
        )}
      </span>
    </Field>
  )
}
