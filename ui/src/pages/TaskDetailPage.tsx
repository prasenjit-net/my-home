import { useState } from 'react'
import { Link, useParams } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { ArrowLeft, Ban, FlaskConical, MessageSquare, Pause, Play } from 'lucide-react'
import HomeAssistantHealth from '../components/HomeAssistantHealth'
import OutcomeBadge from '../components/OutcomeBadge'
import { describeTemplate, formatTime, noticeKinds, outcomeLabels, tasksApi, type Notice, type Occurrence, type Snapshot, type TraceEntry } from '../services/tasks'

const card = 'rounded-2xl border border-gray-200 bg-white p-5 shadow-xs dark:border-slate-800 dark:bg-slate-900'
const button = 'inline-flex min-h-10 items-center gap-2 rounded-xl border border-gray-300 px-3 text-sm font-semibold hover:bg-gray-50 disabled:cursor-not-allowed disabled:opacity-50 dark:border-slate-700 dark:hover:bg-slate-800'

function SnapshotTable({ title, snapshot }: { title: string; snapshot?: Snapshot }) {
  const entries = Object.entries(snapshot ?? {})
  if (entries.length === 0) return null
  return (
    <div>
      <h4 className="text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">{title}</h4>
      <table className="mt-1 w-full text-left text-xs">
        <tbody className="divide-y divide-gray-100 dark:divide-slate-800">
          {entries.map(([id, value]) => (
            <tr key={id}>
              <td className="py-1 pr-3 font-mono">{id}</td>
              <td className="py-1 pr-3">{value.available ? JSON.stringify(value.value) : <span className="text-red-700 dark:text-red-300">{value.reason ?? 'unavailable'}</span>}</td>
              <td className="py-1 text-gray-500 dark:text-slate-400">read {formatTime(value.captured_at)}{value.last_changed && ` · changed ${formatTime(value.last_changed)}`}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}

function TraceList({ trace }: { trace: TraceEntry[] }) {
  return (
    <div>
      <h4 className="text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Trace</h4>
      {trace.length === 0 ? <p className="mt-1 text-xs text-gray-500">No steps recorded yet.</p> : (
        <ol className="mt-1 space-y-1 text-xs">
          {trace.map((entry, index) => (
            <li key={index} className="flex flex-wrap items-center gap-2">
              <span className="tabular-nums text-gray-500 dark:text-slate-400">{formatTime(entry.at)}</span>
              <span className="font-semibold">{entry.kind}</span>
              {entry.step_id && <code>{entry.step_id}</code>}
              <OutcomeBadge value={entry.result} />
              {entry.detail && <span className="text-gray-600 dark:text-slate-300">{entry.detail}</span>}
            </li>
          ))}
        </ol>
      )}
    </div>
  )
}

function DryRun({ id, triggers }: { id: string; triggers: string[] }) {
  const [trigger, setTrigger] = useState(triggers[0] ?? '')
  const dry = useMutation({ mutationFn: () => tasksApi.dryRun(id, trigger) })
  return (
    <section className={card} aria-labelledby="dry-run-title">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 id="dry-run-title" className="text-sm font-semibold">Dry run</h2>
          <p className="mt-1 text-xs text-gray-600 dark:text-slate-400">What a run would do now, from current Home Assistant state. Nothing is called.</p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {triggers.length > 1 && (
            <label className="text-xs">
              <span className="sr-only">Trigger</span>
              <select className="min-h-10 rounded-xl border border-gray-300 bg-white px-2 text-sm dark:border-slate-700 dark:bg-slate-900" value={trigger} onChange={(event) => setTrigger(event.target.value)}>
                {triggers.map((value) => <option key={value} value={value}>{value}</option>)}
              </select>
            </label>
          )}
          <button type="button" className={button} disabled={dry.isPending} onClick={() => dry.mutate()}><FlaskConical aria-hidden="true" className="h-4 w-4" /> Dry run</button>
        </div>
      </div>
      {dry.isError && <p role="alert" className="mt-3 text-sm text-red-700 dark:text-red-300">{dry.error.message}</p>}
      {dry.data && (
        <div className="mt-3 space-y-4 rounded-xl bg-gray-50 p-4 dark:bg-slate-950" aria-live="polite">
          <p className="text-sm font-semibold">{dry.data.outcome}</p>
          {!dry.data.home_assistant_synced && <p className="text-xs text-amber-800 dark:text-amber-200">Home Assistant is not synced, so inputs may read as stale.</p>}
          <SnapshotTable title="Inputs now" snapshot={dry.data.inputs} />
          <TraceList trace={dry.data.trace} />
          {dry.data.calls.length > 0 && (
            <div>
              <h4 className="text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Would call</h4>
              <ul className="mt-1 space-y-1 text-xs">
                {dry.data.calls.map((call) => (
                  <li key={call.step_id}>
                    <code>{call.step_id}</code> · {call.service} on {call.targets.map((target) => `${target}${call.already_in_state?.[target] ? ' (already there)' : ''}`).join(', ')}
                    {call.data && <> · {JSON.stringify(call.data)}</>}
                    {call.times && call.times > 1 && <> · up to {call.times} times</>}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      )}
    </section>
  )
}

function Revisions({ id, current }: { id: string; current: number }) {
  const revisions = useQuery({ queryKey: ['tasks', 'revisions', id, current], queryFn: () => tasksApi.revisions(id) })
  return (
    <section className={card} aria-labelledby="revisions-title">
      <h2 id="revisions-title" className="text-sm font-semibold">Revision history</h2>
      <p className="mt-1 text-xs text-gray-600 dark:text-slate-400">Each run executes the revision it was admitted under.</p>
      {revisions.isPending && <p className="mt-3 text-xs text-gray-500">Loading revisions…</p>}
      {revisions.isError && <p role="alert" className="mt-3 text-sm text-red-700 dark:text-red-300">{revisions.error.message}</p>}
      {revisions.data && (
        <ol className="mt-2 divide-y divide-gray-100 dark:divide-slate-800">
          {revisions.data.revisions.map((entry) => (
            <li key={entry.revision} className="py-3 text-sm">
              <details>
                <summary className="cursor-pointer">
                  <span className="font-semibold">Revision {entry.revision}</span>
                  {entry.revision === current && <span className="ml-2 text-xs text-emerald-700 dark:text-emerald-300">current</span>}
                  <span className="ml-2 text-xs text-gray-600 dark:text-slate-400">{formatTime(entry.created_at)} by {entry.created_by} · {entry.admitted_runs} run(s)</span>
                </summary>
                {entry.note && <p className="mt-2 text-xs italic">“{entry.note}”</p>}
                {entry.template && <p className="mt-2 text-xs text-gray-600 dark:text-slate-400">From template {describeTemplate(entry.template)}</p>}
                <ul className="mt-2 list-disc space-y-0.5 pl-5 text-xs text-gray-700 dark:text-slate-300">
                  {entry.changes.map((change, index) => <li key={index}>{change}</li>)}
                </ul>
                <pre className="mt-2 overflow-x-auto rounded-xl bg-gray-50 p-3 text-xs dark:bg-slate-950">{JSON.stringify(entry.definition, null, 2)}</pre>
              </details>
            </li>
          ))}
        </ol>
      )}
    </section>
  )
}

function RunTrace({ id }: { id: string }) {
  const run = useQuery({ queryKey: ['runs', id], queryFn: () => tasksApi.run(id), refetchInterval: (query) => ['queued', 'running', 'waiting'].includes(query.state.data?.state ?? '') ? 2000 : false })
  if (run.isPending) return <p className="text-xs text-gray-500">Loading trace…</p>
  if (run.isError) return <p role="alert" className="text-xs text-red-700 dark:text-red-300">{run.error.message}</p>
  const detail = run.data
  return (
    <div className="space-y-4 rounded-xl bg-gray-50 p-4 dark:bg-slate-950">
      <dl className="grid gap-2 text-xs sm:grid-cols-5">
        <div><dt className="text-gray-500 dark:text-slate-400">Revision</dt><dd>{detail.revision}</dd></div>
        <div><dt className="text-gray-500 dark:text-slate-400">Admitted</dt><dd>{formatTime(detail.admitted_at)}</dd></div>
        <div><dt className="text-gray-500 dark:text-slate-400">Started</dt><dd>{formatTime(detail.claimed_at)}</dd></div>
        <div><dt className="text-gray-500 dark:text-slate-400">Finished</dt><dd>{formatTime(detail.completed_at)}</dd></div>
        <div><dt className="text-gray-500 dark:text-slate-400">Outcome</dt><dd className="wrap-break-word">{detail.outcome ?? '—'}</dd></div>
      </dl>
      {detail.state === 'waiting' && (
        <p className="text-xs text-amber-800 dark:text-amber-200">Waiting; continues by {formatTime(detail.resume_at)} or sooner when a watched entity changes. The wait survives restarts.</p>
      )}
      <SnapshotTable title="Inputs at admission" snapshot={detail.admission_snapshot} />
      <SnapshotTable title="Inputs at run start" snapshot={detail.snapshot} />
      <TraceList trace={detail.trace} />
      {detail.attempts.length > 0 && (
        <div>
          <h4 className="text-xs font-semibold uppercase tracking-wide text-gray-500 dark:text-slate-400">Actions</h4>
          <ul className="mt-1 space-y-2 text-xs">
            {detail.attempts.map((attempt) => (
              <li key={`${attempt.step_id}-${attempt.number}`}>
                <code>{attempt.step_id}</code> · {JSON.stringify(attempt.request)}
                <div className="mt-0.5 flex flex-wrap gap-2">
                  <span>Home Assistant: <OutcomeBadge value={attempt.result?.status ?? 'no result recorded'} /></span>
                  {attempt.result?.reconciled && <span>verified from device state after restart</span>}
                  {attempt.result?.error && <span className="text-red-700 dark:text-red-300">{attempt.result.error}</span>}
                </div>
                {attempt.observed_state && (
                  <p className="mt-0.5 text-gray-600 dark:text-slate-300">
                    Observed: {Object.entries(attempt.observed_state).map(([entity, observed]) => `${entity} ${observed.state || 'unknown'}${observed.matches ? ' ✓' : ''}`).join(', ')}
                  </p>
                )}
              </li>
            ))}
          </ul>
        </div>
      )}
    </div>
  )
}

function Notifications({ service, notices }: Readonly<{ service?: string; notices: Notice[] }>) {
  if (!service && notices.length === 0) return null
  return (
    <section className={card} aria-labelledby="notifications-title">
      <h2 id="notifications-title" className="text-sm font-semibold">Problem notifications</h2>
      <p className="mt-1 text-xs text-gray-600 dark:text-slate-400">
        {service ? <>Problems are sent to <code>{service}</code> once each, at most hourly, and never retried.</> : 'This revision sends no notifications.'}
      </p>
      {notices.length === 0 ? (
        <p className="mt-3 text-sm text-gray-600 dark:text-slate-400">No problems so far.</p>
      ) : (
        <ul className="mt-2 divide-y divide-gray-100 text-sm dark:divide-slate-800">
          {notices.map((notice) => (
            <li key={notice.id} className="flex flex-wrap items-center gap-3 py-2">
              <span className="tabular-nums text-xs text-gray-600 dark:text-slate-400">{formatTime(notice.created_at)}</span>
              <span>{noticeKinds[notice.kind] ?? notice.kind}{notice.detail && <span className="text-xs text-gray-600 dark:text-slate-300">: {notice.detail}</span>}</span>
              <span className="ml-auto"><OutcomeBadge value={notice.state} /></span>
              {notice.error && <p className="w-full text-xs text-red-700 dark:text-red-300">{notice.error}</p>}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}

function OccurrenceRow({ occurrence }: { occurrence: Occurrence }) {
  const [open, setOpen] = useState(false)
  return (
    <li className="py-3">
      <div className="flex flex-wrap items-center gap-3 text-sm">
        <span className="tabular-nums text-xs text-gray-600 dark:text-slate-400">{formatTime(occurrence.due_at)}</span>
        <code className="text-xs">{occurrence.trigger_id}</code>
        {occurrence.trigger_data?.entity_id && (
          <span className="text-xs text-gray-600 dark:text-slate-300">
            {occurrence.trigger_data.entity_id}: {occurrence.trigger_data.from ?? '—'} → {occurrence.trigger_data.to ?? '—'}
          </span>
        )}
        {occurrence.run_id ? <OutcomeBadge value={occurrence.run_state} /> : <OutcomeBadge value={occurrence.outcome} />}
        {occurrence.run_outcome && <span className="text-xs text-gray-600 dark:text-slate-300">{occurrence.run_outcome}</span>}
        {occurrence.run_id ? (
          <button type="button" className="ml-auto text-xs font-semibold text-primary-700 hover:underline dark:text-primary-200" aria-expanded={open} onClick={() => setOpen(!open)}>
            {open ? 'Hide trace' : 'Show trace'}
          </button>
        ) : occurrence.snapshot && (
          <button type="button" className="ml-auto text-xs font-semibold text-primary-700 hover:underline dark:text-primary-200" aria-expanded={open} onClick={() => setOpen(!open)}>
            {open ? 'Hide inputs' : 'Show inputs'}
          </button>
        )}
      </div>
      {open && (
        <div className="mt-3">
          {occurrence.run_id ? <RunTrace id={occurrence.run_id} /> : <SnapshotTable title="Inputs at admission" snapshot={occurrence.snapshot} />}
        </div>
      )}
    </li>
  )
}

export default function TaskDetailPage() {
  const { id = '' } = useParams()
  const cache = useQueryClient()
  const task = useQuery({ queryKey: ['tasks', 'detail', id], queryFn: () => tasksApi.get(id), refetchInterval: 5000 })
  const lifecycle = useMutation({
    mutationFn: tasksApi.lifecycle,
    onSuccess: (detail) => {
      cache.setQueryData(['tasks', 'detail', id], detail)
      void cache.invalidateQueries({ queryKey: ['tasks', 'list'] })
    },
  })

  if (task.isPending) return <p className="p-8 text-sm text-gray-600 dark:text-slate-400">Loading task…</p>
  if (task.isError) {
    return (
      <div className="mx-auto max-w-5xl space-y-4 p-8">
        <div><Link to="/tasks" className="inline-flex items-center gap-1 text-sm font-semibold text-primary-700 dark:text-primary-200"><ArrowLeft aria-hidden="true" className="h-4 w-4" /> Tasks</Link></div>
        <p role="alert" className="text-sm text-red-700 dark:text-red-300">{task.error.message}</p>
      </div>
    )
  }
  const detail = task.data
  const terminal = detail.state === 'completed' || detail.state === 'cancelled'
  const confirmCancel = () => {
    if (window.confirm(`Cancel “${detail.name}”? Queued runs are cancelled and a running run stops before its next step.`)) {
      lifecycle.mutate({ id, action: 'cancel' })
    }
  }

  return (
    <div className="mx-auto max-w-5xl space-y-6 px-5 py-6 sm:px-8 sm:py-8">
      <div><Link to="/tasks" className="inline-flex items-center gap-1 text-sm font-semibold text-primary-700 dark:text-primary-200"><ArrowLeft aria-hidden="true" className="h-4 w-4" /> Tasks</Link></div>
      <div className="flex flex-wrap items-start justify-between gap-4">
        <div>
          <h1 className="text-2xl font-bold">{detail.name}</h1>
          <div className="mt-2 flex flex-wrap items-center gap-2 text-sm text-gray-600 dark:text-slate-400">
            <OutcomeBadge value={detail.state} />
            {detail.state_reason && <span>{outcomeLabels[detail.state_reason] ?? detail.state_reason}</span>}
            <span>· revision {detail.revision} · created {formatTime(detail.created_at)} by {detail.created_by}</span>
            {detail.copied_from && <span>· copied from <Link className="font-semibold text-primary-700 hover:underline dark:text-primary-200" to={`/tasks/${detail.copied_from}`}>another task</Link></span>}
            {detail.template && <span>· from template {describeTemplate(detail.template)}</span>}
          </div>
        </div>
        <div className="flex flex-wrap gap-2">
          {detail.state === 'active' && <button type="button" className={button} disabled={lifecycle.isPending} onClick={() => lifecycle.mutate({ id, action: 'pause' })}><Pause aria-hidden="true" className="h-4 w-4" /> Pause</button>}
          {(detail.state === 'paused' || detail.state === 'blocked') && <button type="button" className={button} disabled={lifecycle.isPending} onClick={() => lifecycle.mutate({ id, action: 'resume' })}><Play aria-hidden="true" className="h-4 w-4" /> Resume</button>}
          {!terminal && <button type="button" className={`${button} text-red-700 dark:text-red-300`} disabled={lifecycle.isPending} onClick={confirmCancel}><Ban aria-hidden="true" className="h-4 w-4" /> Cancel</button>}
          <Link to="/agent" className={button}><MessageSquare aria-hidden="true" className="h-4 w-4" /> Edit in Agent</Link>
        </div>
      </div>
      {lifecycle.isError && <p role="alert" className="text-sm text-red-700 dark:text-red-300">{lifecycle.error.message}</p>}

      <section className={`${card} space-y-3`} aria-label="Summary">
        <HomeAssistantHealth />
        <p className="text-sm">{detail.summary}</p>
        <dl className="grid gap-3 text-sm sm:grid-cols-4">
          <div><dt className="text-xs text-gray-500 dark:text-slate-400">Next run</dt><dd>{detail.next_due ? formatTime(detail.next_due) : '—'}</dd></div>
          <div><dt className="text-xs text-gray-500 dark:text-slate-400">Admitted runs</dt><dd>{detail.admitted_runs}{detail.run_limit != null && ` of ${detail.run_limit}`}</dd></div>
          <div><dt className="text-xs text-gray-500 dark:text-slate-400">In progress</dt><dd>{detail.outstanding_runs}</dd></div>
          <div><dt className="text-xs text-gray-500 dark:text-slate-400">Stop rule</dt><dd>{detail.stop}</dd></div>
        </dl>
      </section>

      <section className={card} aria-labelledby="timeline-title">
        <h2 id="timeline-title" className="text-sm font-semibold">Occurrences and runs</h2>
        <p className="mt-1 text-xs text-gray-600 dark:text-slate-400">Suppressed, missed, and after-stop occurrences do not count as runs.</p>
        {detail.occurrences.length === 0 ? (
          <p className="mt-3 text-sm text-gray-600 dark:text-slate-400">Nothing is scheduled.</p>
        ) : (
          <ul className="mt-2 divide-y divide-gray-100 dark:divide-slate-800">
            {detail.occurrences.map((occurrence) => <OccurrenceRow key={occurrence.id} occurrence={occurrence} />)}
          </ul>
        )}
      </section>

      <Notifications service={(detail.definition.on_problem as { service?: string } | undefined)?.service} notices={detail.notifications ?? []} />

      {!terminal && <DryRun id={id} triggers={((detail.definition.triggers as { id: string }[] | undefined) ?? []).map((trigger) => trigger.id)} />}

      <Revisions id={id} current={detail.revision} />

      <section className={card} aria-labelledby="definition-title">
        <details>
          <summary id="definition-title" className="cursor-pointer text-sm font-semibold">Definition</summary>
          <pre className="mt-3 overflow-x-auto rounded-xl bg-gray-50 p-4 text-xs dark:bg-slate-950">{JSON.stringify(detail.definition, null, 2)}</pre>
        </details>
      </section>
    </div>
  )
}
