import { useState } from 'react'
import { Link } from 'react-router-dom'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckCheck, LayoutTemplate, ListChecks, MessageSquare } from 'lucide-react'
import SectionHeader from '../components/SectionHeader'
import OutcomeBadge from '../components/OutcomeBadge'
import HomeAssistantHealth from '../components/HomeAssistantHealth'
import { formatTime, outcomeLabels, tasksApi, type TemplateParameter } from '../services/tasks'

function describeParameter(parameter: TemplateParameter) {
  const kind = parameter.domain ? `${parameter.domain} entity` : parameter.type
  return parameter.default === undefined ? `${parameter.name} (${kind})` : `${parameter.name} (${kind}, default ${String(parameter.default)})`
}

function Templates() {
  const templates = useQuery({ queryKey: ['tasks', 'templates'], queryFn: tasksApi.templates })
  if (!templates.data || templates.data.templates.length === 0) return null
  return (
    <section aria-labelledby="templates-title" className={`${card} p-5`}>
      <h2 id="templates-title" className="flex items-center gap-2 text-sm font-semibold"><LayoutTemplate aria-hidden="true" className="h-4 w-4" /> Templates</h2>
      <p className="mt-1 text-xs text-gray-600 dark:text-slate-400">Ask Agent chat to use one, such as “turn off the porch light in 20 minutes using the template”, or to save a task as a new template.</p>
      <ul className="mt-3 grid gap-3 sm:grid-cols-2">
        {templates.data.templates.map((template) => (
          <li key={template.id} className="rounded-xl border border-gray-200 p-3 text-sm dark:border-slate-800">
            <p className="font-medium">{template.name}</p>
            <p className="text-xs text-gray-500 dark:text-slate-400"><code>{template.id}</code> · version {template.version}{template.builtin && ' · built in'}</p>
            {template.description && <p className="mt-1 text-xs">{template.description}</p>}
            <p className="mt-1 text-xs text-gray-600 dark:text-slate-300">Parameters: {template.parameters.map(describeParameter).join(', ') || 'none'}</p>
          </li>
        ))}
      </ul>
    </section>
  )
}

const states = ['', 'active', 'draft', 'paused', 'blocked', 'draining', 'completed', 'cancelled']
const card = 'rounded-2xl border border-gray-200 bg-white shadow-sm dark:border-slate-800 dark:bg-slate-900'

export default function TasksPage() {
  const cache = useQueryClient()
  const [state, setState] = useState('')
  const [problemsOnly, setProblemsOnly] = useState(false)
  const list = useQuery({
    queryKey: ['tasks', 'list', state, problemsOnly],
    queryFn: () => tasksApi.list({ state, problems: problemsOnly }),
    refetchInterval: 5000,
  })
  const problems = useQuery({ queryKey: ['tasks', 'problems'], queryFn: tasksApi.problems, refetchInterval: 15000 })
  const acknowledge = useMutation({
    mutationFn: tasksApi.acknowledge,
    onSuccess: () => cache.invalidateQueries({ queryKey: ['tasks'] }),
  })

  return (
    <div className="mx-auto max-w-6xl space-y-6 px-5 py-6 sm:px-8 sm:py-8">
      <SectionHeader
        title="Tasks"
        description="Automations created in Agent chat, what is scheduled, and what happened on each run."
        action={<Link to="/agent" className="inline-flex min-h-11 items-center gap-2 rounded-xl bg-primary-700 px-4 text-sm font-semibold text-white hover:bg-primary-800"><MessageSquare aria-hidden="true" className="h-4 w-4" /> Create in Agent</Link>}
      />

      <section aria-label="Status" className={`${card} flex flex-wrap items-center justify-between gap-4 p-5`}>
        <HomeAssistantHealth />
        {problems.data && problems.data.total > 0 ? (
          <div className="flex flex-wrap items-center gap-3 text-sm">
            <span className="font-semibold text-red-700 dark:text-red-300">
              {problems.data.total} new {problems.data.total === 1 ? 'problem' : 'problems'}
            </span>
            <span className="text-gray-600 dark:text-slate-400">
              {(['failed', 'partial', 'uncertain', 'missed', 'blocked'] as const).filter((key) => problems.data[key] > 0).map((key) => `${problems.data[key]} ${key}`).join(' · ')}
            </span>
            <button type="button" disabled={acknowledge.isPending} onClick={() => acknowledge.mutate()} className="inline-flex min-h-9 items-center gap-1.5 rounded-lg border border-gray-300 px-3 font-semibold hover:bg-gray-50 disabled:opacity-50 dark:border-slate-700 dark:hover:bg-slate-800">
              <CheckCheck aria-hidden="true" className="h-4 w-4" /> Acknowledge
            </button>
          </div>
        ) : (
          <p className="text-sm text-gray-600 dark:text-slate-400">No unacknowledged problems.</p>
        )}
      </section>

      <section aria-labelledby="task-list-title" className={`${card} overflow-hidden`}>
        <div className="flex flex-wrap items-center justify-between gap-3 border-b border-gray-200 px-5 py-4 dark:border-slate-800">
          <h2 id="task-list-title" className="text-sm font-semibold">Saved tasks</h2>
          <div className="flex flex-wrap items-center gap-3 text-sm">
            <label className="flex items-center gap-2">
              State
              <select value={state} onChange={(event) => setState(event.target.value)} className="rounded-lg border border-gray-300 bg-white px-2 py-1 dark:border-slate-700 dark:bg-slate-900">
                {states.map((value) => <option key={value} value={value}>{value || 'All'}</option>)}
              </select>
            </label>
            <label className="flex items-center gap-2">
              <input type="checkbox" checked={problemsOnly} onChange={(event) => setProblemsOnly(event.target.checked)} />
              Recent problems
            </label>
          </div>
        </div>
        {list.isError ? (
          <p role="alert" className="px-5 py-8 text-sm text-red-700 dark:text-red-300">{list.error.message}</p>
        ) : list.isPending ? (
          <p className="px-5 py-8 text-sm text-gray-600 dark:text-slate-400">Loading tasks…</p>
        ) : list.data.tasks.length === 0 ? (
          <div className="flex items-center gap-3 px-5 py-8 text-sm text-gray-600 dark:text-slate-400">
            <ListChecks aria-hidden="true" className="h-5 w-5" />
            No tasks match. Describe an automation in Agent chat to create one.
          </div>
        ) : (
          <div className="overflow-x-auto">
            <table className="w-full text-left text-sm">
              <thead className="bg-gray-50 text-xs uppercase tracking-wide text-gray-500 dark:bg-slate-950 dark:text-slate-400">
                <tr>
                  <th className="px-5 py-3 font-semibold">Task</th>
                  <th className="px-5 py-3 font-semibold">State</th>
                  <th className="px-5 py-3 font-semibold">Trigger</th>
                  <th className="px-5 py-3 font-semibold">Next run</th>
                  <th className="px-5 py-3 font-semibold">Runs</th>
                  <th className="px-5 py-3 font-semibold">Last outcome</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-gray-100 dark:divide-slate-800">
                {list.data.tasks.map((task) => (
                  <tr key={task.id} className={task.problem ? 'bg-red-50/50 dark:bg-red-950/10' : undefined}>
                    <td className="px-5 py-3">
                      <Link to={`/tasks/${task.id}`} className="font-medium text-primary-700 hover:underline dark:text-primary-200">{task.name}</Link>
                      <p className="text-xs text-gray-500 dark:text-slate-400">Created {formatTime(task.created_at)} · {task.created_by}</p>
                    </td>
                    <td className="px-5 py-3"><OutcomeBadge value={task.state} />{task.state_reason && <p className="mt-1 max-w-48 truncate text-xs text-gray-500 dark:text-slate-400" title={task.state_reason}>{outcomeLabels[task.state_reason] ?? task.state_reason}</p>}</td>
                    <td className="px-5 py-3 text-xs">{task.triggers.join(' or ')}</td>
                    <td className="px-5 py-3 text-xs tabular-nums">{task.next_due ? formatTime(task.next_due) : '—'}</td>
                    <td className="px-5 py-3 text-xs tabular-nums">
                      {task.admitted_runs}{task.run_limit != null && ` of ${task.run_limit}`}
                      {task.outstanding_runs > 0 && <span className="block text-amber-700 dark:text-amber-300">{task.outstanding_runs} in progress</span>}
                      {task.cutoff && <span className="block">until {formatTime(task.cutoff)}</span>}
                    </td>
                    <td className="px-5 py-3"><OutcomeBadge value={task.last_outcome} /></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </section>

      <Templates />
    </div>
  )
}
