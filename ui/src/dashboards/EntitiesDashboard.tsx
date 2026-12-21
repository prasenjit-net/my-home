import { memo, useMemo, useState } from 'react'
import { Link } from 'react-router-dom'
import { ArrowLeft, Search } from 'lucide-react'
import clsx from 'clsx'
import DashboardShell from '../home/components/DashboardShell'
import { useKiosk } from '../home/kiosk/context'
import { useCallService, useEntity, useEntityIds, useHomeConnection } from '../home/hooks'

/** Domains whose entities turn on and off with <domain>.toggle. */
const TOGGLEABLE = new Set(['light', 'switch', 'fan', 'input_boolean'])
const UNAVAILABLE = new Set(['unavailable', 'unknown'])

const domainOf = (id: string) => id.slice(0, id.indexOf('.'))

/**
 * Lists every entity Home Assistant has, live, and toggles the ones that
 * turn on and off. It is a working check of the stream and controls, and a
 * place to look up entity IDs for other dashboards.
 */
export default function EntitiesDashboard() {
  const ids = useEntityIds()
  const { status } = useHomeConnection()
  const [query, setQuery] = useState('')
  const kiosk = useKiosk()

  const domains = useMemo(() => {
    const counts = new Map<string, number>()
    for (const id of ids) {
      const domain = domainOf(id)
      counts.set(domain, (counts.get(domain) ?? 0) + 1)
    }
    return [...counts]
  }, [ids])
  const [chosen, setChosen] = useState<string>()
  const domain = chosen ?? (domains.some(([name]) => name === 'light') ? 'light' : 'all')
  const shown = domain === 'all' ? ids : ids.filter((id) => domainOf(id) === domain)

  return (
    <DashboardShell>
      <div className="mx-auto max-w-5xl px-4 py-6 sm:px-8 sm:py-10">
        <header className="flex flex-wrap items-end justify-between gap-4">
          <div>
            {!kiosk.enabled && (
              <Link to="/dashboards" className="mb-3 inline-flex items-center gap-1 text-sm text-slate-400 hover:text-slate-200">
                <ArrowLeft className="h-4 w-4" aria-hidden />
                Dashboards
              </Link>
            )}
            <h1 className="text-3xl font-semibold tracking-tight">All entities</h1>
            <p className="mt-1 text-sm text-slate-400">
              {status?.synced ? `${ids.length} entities, updating live` : 'Waiting for Home Assistant…'}
            </p>
          </div>
          <label className="relative w-full sm:w-72">
            <span className="sr-only">Search entities</span>
            <Search className="pointer-events-none absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-slate-500" aria-hidden />
            <input
              type="search"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
              placeholder="Search by name or ID"
              className="w-full rounded-xl border border-white/10 bg-white/5 py-2.5 pl-9 pr-3 text-sm placeholder:text-slate-500 focus:border-primary-400 focus:outline-none focus:ring-2 focus:ring-primary-400/30"
            />
          </label>
        </header>

        <nav aria-label="Domains" className="mt-6 flex flex-wrap gap-2">
          {[['all', ids.length] as const, ...domains].map(([name, count]) => (
            <button
              key={name}
              type="button"
              onClick={() => setChosen(name)}
              aria-pressed={domain === name}
              className={clsx(
                'rounded-full px-3 py-1.5 text-xs font-medium transition-colors',
                domain === name ? 'bg-primary-500 text-white' : 'bg-white/5 text-slate-300 hover:bg-white/10',
              )}
            >
              {name} <span className="opacity-60">{count}</span>
            </button>
          ))}
        </nav>

        <ul className="mt-6 grid grid-cols-1 gap-2 md:grid-cols-2">
          {shown.map((id) => (
            <EntityRow key={id} id={id} query={query.trim().toLowerCase()} />
          ))}
        </ul>
      </div>
    </DashboardShell>
  )
}

const EntityRow = memo(function EntityRow({ id, query }: { id: string; query: string }) {
  const entity = useEntity(id)
  const callService = useCallService()
  if (!entity) {
    return null
  }
  const name = typeof entity.attributes.friendly_name === 'string' ? entity.attributes.friendly_name : id
  if (query && !name.toLowerCase().includes(query) && !id.includes(query)) {
    return null
  }
  const domain = domainOf(id)
  const unit = typeof entity.attributes.unit_of_measurement === 'string' ? entity.attributes.unit_of_measurement : ''
  const unavailable = UNAVAILABLE.has(entity.state)
  const on = entity.state === 'on'
  const toggleable = TOGGLEABLE.has(domain) && !unavailable

  const toggle = () =>
    callService(domain, 'toggle', { entity_id: id }, { [id]: { state: on ? 'off' : 'on' } })

  return (
    <li
      className={clsx(
        'flex items-center gap-4 rounded-2xl px-4 py-3 ring-1 transition-colors duration-200',
        on ? 'bg-amber-400/10 ring-amber-300/30' : 'bg-white/[0.04] ring-white/10',
      )}
    >
      <div className="min-w-0 flex-1">
        <p className="truncate font-medium">{name}</p>
        <p className="truncate font-mono text-xs text-slate-500">{id}</p>
      </div>
      {toggleable ? (
        <button
          type="button"
          role="switch"
          aria-checked={on}
          aria-label={`${name} ${on ? 'on' : 'off'}`}
          onClick={toggle}
          className={clsx(
            'relative h-8 w-14 shrink-0 rounded-full transition-colors duration-200',
            on ? 'bg-amber-400' : 'bg-slate-700',
            entity.pending && 'animate-pulse',
          )}
        >
          <span
            className={clsx(
              'absolute top-1 h-6 w-6 rounded-full bg-white shadow transition-transform duration-200',
              on ? 'translate-x-7' : 'translate-x-1',
            )}
          />
        </button>
      ) : (
        <p
          className={clsx('max-w-[45%] truncate text-right text-sm tabular-nums', unavailable ? 'text-slate-500' : 'text-slate-200')}
          title={new Date(entity.last_changed).toLocaleString()}
        >
          {entity.state}
          {unit && <span className="ml-1 text-slate-400">{unit}</span>}
        </p>
      )}
    </li>
  )
})
