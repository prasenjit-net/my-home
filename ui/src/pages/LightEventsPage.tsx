import { useEffect, useRef, useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { ArrowRight, Lightbulb, Plug, Power, Square } from 'lucide-react'
import SectionHeader from '../components/SectionHeader'
import { homeAssistantApi, type LightChange, type LightState, type LightStreamMessage } from '../services/homeAssistant'

const historyLimit = 50
const eventTime = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit', second: '2-digit' })

type Connection = 'disconnected' | 'connecting' | 'live'
const connectionLabels: Record<Connection, string> = {
  disconnected: 'Disconnected',
  connecting: 'Connecting…',
  live: 'Live',
}

function State({ value }: { value: LightState | null }) {
  const label = value?.state ?? '—'
  const tone = label === 'on'
    ? 'bg-amber-100 text-amber-900 dark:bg-amber-950/60 dark:text-amber-200'
    : 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300'
  return (
    <span className={`rounded-md px-2 py-0.5 text-xs font-medium ${tone}`}>
      {label}
      {value?.brightness != null && ` · ${Math.round(value.brightness / 255 * 100)}%`}
    </span>
  )
}

export default function LightEventsPage() {
  const setup = useQuery({ queryKey: ['home-assistant', 'status'], queryFn: homeAssistantApi.status, retry: false })
  const toggle = useMutation({ mutationFn: homeAssistantApi.toggleOfficeDeskLight, retry: false })
  const [connection, setConnection] = useState<Connection>('disconnected')
  const [error, setError] = useState('')
  const [events, setEvents] = useState<Array<LightChange & { key: number }>>([])
  const socket = useRef<WebSocket | null>(null)
  const nextEvent = useRef(0)

  useEffect(() => () => {
    const current = socket.current
    socket.current = null
    current?.close()
  }, [])

  const stop = () => {
    const current = socket.current
    socket.current = null
    current?.close()
    setConnection('disconnected')
  }

  const start = () => {
    if (socket.current || !setup.data?.configured) return
    setError('')
    setConnection('connecting')

    const current = homeAssistantApi.lightEvents()
    socket.current = current
    current.onmessage = ({ data }: MessageEvent<string>) => {
      if (socket.current !== current) return
      const message = JSON.parse(data) as LightStreamMessage
      switch (message.type) {
        case 'ready':
          setConnection('live')
          break
        case 'light': {
          const event = { ...message.light, key: nextEvent.current++ }
          setEvents((previous) => [event, ...previous.slice(0, historyLimit - 1)])
          break
        }
        case 'error':
          setError(message.error)
          stop()
          break
      }
    }
    current.onclose = () => {
      if (socket.current !== current) return
      stop()
      setError('The connection closed. Start the stream to reconnect.')
    }
  }

  const running = connection !== 'disconnected'

  return (
    <div className="mx-auto max-w-5xl space-y-6 px-5 py-6 sm:px-8 sm:py-8">
      <SectionHeader title="Light events" description="Watch light state and attribute changes from Home Assistant." />

      <section aria-label="Connection" className="rounded-2xl border border-gray-200 bg-white p-5 shadow-sm dark:border-slate-800 dark:bg-slate-900">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="flex items-center gap-3">
            <div className="rounded-xl bg-amber-100 p-2.5 text-amber-800 dark:bg-amber-950/60 dark:text-amber-200">
              <Lightbulb aria-hidden="true" className="h-5 w-5" />
            </div>
            <div>
              <p className="text-sm font-semibold">Home Assistant</p>
              <p role="status" className="mt-0.5 flex items-center gap-2 text-sm text-gray-600 dark:text-slate-300">
                <span className={`h-2 w-2 rounded-full ${connection === 'live' ? 'bg-emerald-500' : connection === 'connecting' ? 'animate-pulse bg-amber-500' : 'bg-slate-400'}`} />
                {setup.isPending ? 'Checking setup…' : setup.isError ? 'Setup unavailable' : setup.data?.configured ? connectionLabels[connection] : 'Setup required'}
              </p>
            </div>
          </div>
          <button
            type="button"
            onClick={running ? stop : start}
            disabled={!setup.data?.configured}
            className="inline-flex min-h-11 items-center gap-2 rounded-xl bg-primary-700 px-4 text-sm font-semibold text-white hover:bg-primary-800 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50"
          >
            {running ? <Square aria-hidden="true" className="h-4 w-4" /> : <Plug aria-hidden="true" className="h-4 w-4" />}
            {running ? 'Stop stream' : 'Start stream'}
          </button>
        </div>
        {setup.isError && (
          <button type="button" onClick={() => void setup.refetch()} className="mt-3 text-sm font-semibold text-primary-700 underline dark:text-primary-200">
            Retry setup check
          </button>
        )}
        {setup.data?.error && <p className="mt-3 text-sm text-gray-600 dark:text-slate-300">{setup.data.error}</p>}
        {error && <p role="alert" className="mt-3 text-sm text-red-700 dark:text-red-300">{error}</p>}
      </section>

      <section aria-labelledby="office-light-title" className="rounded-2xl border border-gray-200 bg-white p-5 shadow-sm dark:border-slate-800 dark:bg-slate-900">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <h2 id="office-light-title" className="text-sm font-semibold">Office desk light</h2>
          <button
            type="button"
            disabled={!setup.data?.configured || toggle.isPending}
            onClick={() => toggle.mutate()}
            className="inline-flex min-h-11 items-center gap-2 rounded-xl border border-gray-300 px-4 text-sm font-semibold hover:bg-gray-50 focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-primary-600 disabled:cursor-not-allowed disabled:opacity-50 dark:border-slate-700 dark:hover:bg-slate-800"
          >
            <Power aria-hidden="true" className="h-4 w-4" />
            {toggle.isPending ? 'Toggling…' : 'Toggle office desk light'}
          </button>
        </div>
        {toggle.isSuccess && <p role="status" className="mt-3 text-sm text-gray-600 dark:text-slate-300">Home Assistant accepted the toggle.</p>}
        {toggle.isError && <p role="alert" className="mt-3 text-sm text-red-700 dark:text-red-300">{toggle.error.message}</p>}
      </section>

      <section aria-labelledby="activity-title" className="overflow-hidden rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-slate-800 dark:bg-slate-900">
        <div className="flex items-center justify-between gap-4 border-b border-gray-200 px-5 py-4 dark:border-slate-800">
          <h2 id="activity-title" className="text-sm font-semibold">Recent changes</h2>
          {events.length > 0 && (
            <button type="button" onClick={() => setEvents([])} className="text-sm font-medium text-primary-700 hover:underline dark:text-primary-200">
              Clear
            </button>
          )}
        </div>
        {events.length === 0 ? (
          <p className="px-5 py-8 text-sm text-gray-600 dark:text-slate-400">
            {connection === 'live' ? 'Waiting for a change. Toggle the office desk light or change a light in Home Assistant.' : 'Start the stream to see new light events.'}
          </p>
        ) : (
          <ul className="divide-y divide-gray-100 dark:divide-slate-800">
            {events.map((event) => {
              const time = new Date(event.timeFired)
              const validTime = !Number.isNaN(time.getTime())
              return (
                <li key={event.key} className="grid gap-2 px-5 py-4 text-sm sm:grid-cols-[minmax(0,1fr)_auto_auto] sm:items-center sm:gap-6">
                  <div className="min-w-0">
                    <p className="break-words font-medium">{event.name}</p>
                    {event.name !== event.entityId && <p className="break-all font-mono text-xs text-gray-600 dark:text-slate-400">{event.entityId}</p>}
                  </div>
                  <div className="flex flex-wrap items-center gap-2">
                    <State value={event.previous} />
                    <ArrowRight aria-label="changed to" className="h-3.5 w-3.5 text-slate-400" />
                    <State value={event.current} />
                  </div>
                  {validTime && (
                    <time dateTime={event.timeFired} className="text-xs tabular-nums text-gray-600 dark:text-slate-400">
                      {eventTime.format(time)}
                    </time>
                  )}
                </li>
              )
            })}
          </ul>
        )}
      </section>
    </div>
  )
}
