import { API_BASE, handleResponse } from './api'

export type TaskState = 'draft' | 'active' | 'paused' | 'blocked' | 'draining' | 'completed' | 'cancelled'

export interface TaskSummary {
  id: string
  name: string
  state: TaskState
  state_reason?: string
  revision: number
  created_at: string
  created_by: string
  triggers: string[]
  next_due?: string
  admitted_runs: number
  run_limit?: number
  cutoff?: string
  outstanding_runs: number
  last_outcome?: string
  last_outcome_at?: string
  problem: boolean
  activated_at?: string
  copied_from?: string
}

export interface Observation {
  available: boolean
  value: unknown
  reason?: string
  captured_at?: string
  last_changed?: string
  last_updated?: string
}

export type Snapshot = Record<string, Observation>

export interface Occurrence {
  id: number
  trigger_id: string
  due_at: string
  expires_at?: string
  outcome: string
  decided_at?: string
  snapshot?: Snapshot
  trigger_data?: { entity_id?: string; from?: string; to?: string; time_fired?: string }
  run_id?: string
  run_state?: string
  run_outcome?: string
}

export interface TemplateUse {
  id: string
  version: number
  parameters: Record<string, unknown>
}

export interface Notice {
  id: number
  revision: number
  kind: string
  detail?: string
  service: string
  state: string
  error?: string
  created_at: string
  completed_at?: string
}

export interface TemplateParameter {
  name: string
  type: string
  description?: string
  default?: unknown
  domain?: string
  min?: unknown
  max?: unknown
  options?: string[]
}

export interface TaskTemplate {
  id: string
  version: number
  name: string
  description?: string
  parameters: TemplateParameter[]
  definition: Record<string, unknown>
  builtin?: boolean
  created_at: string
}

export interface TaskDetail extends TaskSummary {
  definition: Record<string, unknown>
  stop: string
  summary: string
  occurrences: Occurrence[]
  template?: TemplateUse
  notifications: Notice[]
}

export interface TraceEntry {
  step_id?: string
  kind: string
  result: string
  detail?: string
  at: string
}

export interface StepAttempt {
  step_id: string
  number: number
  request: unknown
  result?: { status?: string; error?: string; reconciled?: boolean }
  observed_state?: Record<string, { state: string; matches: boolean; observed_at: string }>
  started_at?: string
  completed_at?: string
}

export interface RunDetail {
  id: string
  task_id: string
  task_name: string
  revision: number
  trigger_id: string
  due_at: string
  admitted_at?: string
  state: string
  outcome?: string
  claimed_at?: string
  completed_at?: string
  resume_at?: string
  admission_snapshot?: Snapshot
  snapshot?: Snapshot
  gate_result?: string
  trace: TraceEntry[]
  attempts: StepAttempt[]
}

export interface RevisionEntry {
  revision: number
  created_at?: string
  created_by: string
  note?: string
  changes: string[]
  definition: Record<string, unknown>
  admitted_runs: number
  template?: TemplateUse
}

export interface PlannedCall {
  step_id: string
  service: string
  targets: string[]
  data?: Record<string, unknown>
  already_in_state?: Record<string, boolean>
  verifiable: boolean
  times?: number
}

export interface DryRunResult {
  trigger_id: string
  inputs?: Snapshot
  gate?: string
  outcome: string
  trace: TraceEntry[]
  calls: PlannedCall[]
  home_assistant_synced: boolean
}

export interface ProblemCount {
  total: number
  failed: number
  partial: number
  uncertain: number
  missed: number
  blocked: number
}

export interface TaskFilter {
  state?: string
  problems?: boolean
}

const post = async (path: string) => {
  const response = await fetch(`${API_BASE}${path}`, { method: 'POST' })
  if (response.status === 204) return undefined
  return handleResponse<TaskDetail>(response)
}

export const tasksApi = {
  list: async (filter: TaskFilter) => {
    const params = new URLSearchParams()
    if (filter.state) params.set('state', filter.state)
    if (filter.problems) params.set('problems', '1')
    return handleResponse<{ tasks: TaskSummary[]; more: boolean }>(await fetch(`${API_BASE}/tasks?${params}`))
  },
  get: async (id: string) => handleResponse<TaskDetail>(await fetch(`${API_BASE}/tasks/${encodeURIComponent(id)}`)),
  run: async (id: string) => handleResponse<RunDetail>(await fetch(`${API_BASE}/runs/${encodeURIComponent(id)}`)),
  revisions: async (id: string) =>
    handleResponse<{ revisions: RevisionEntry[] }>(await fetch(`${API_BASE}/tasks/${encodeURIComponent(id)}/revisions`)),
  dryRun: async (id: string, trigger?: string) => {
    const params = new URLSearchParams()
    if (trigger) params.set('trigger', trigger)
    return handleResponse<DryRunResult>(await fetch(`${API_BASE}/tasks/${encodeURIComponent(id)}/dry-run?${params}`))
  },
  templates: async () => handleResponse<{ templates: TaskTemplate[] }>(await fetch(`${API_BASE}/task-templates`)),
  problems: async () => handleResponse<ProblemCount>(await fetch(`${API_BASE}/tasks/problems`)),
  acknowledge: async () => { await post('/tasks/problems/acknowledge') },
  lifecycle: async ({ id, action }: { id: string; action: 'pause' | 'resume' | 'cancel' }) =>
    post(`/tasks/${encodeURIComponent(id)}/${action}`) as Promise<TaskDetail>,
}

const time = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'medium' })

export function formatTime(value?: string) {
  if (!value) return '—'
  const date = new Date(value)
  return Number.isNaN(date.getTime()) ? value : time.format(date)
}

export const problemOutcomes = new Set(['failed', 'partial', 'uncertain', 'missed', 'blocked'])

export function outcomeTone(value?: string) {
  if (!value) return 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300'
  if (problemOutcomes.has(value)) return 'bg-red-100 text-red-800 dark:bg-red-950/50 dark:text-red-200'
  if (['succeeded', 'completed', 'active', 'admitted', 'sent'].includes(value)) return 'bg-emerald-100 text-emerald-800 dark:bg-emerald-950/50 dark:text-emerald-200'
  if (['queued', 'running', 'waiting', 'draining', 'paused', 'draft', 'planned', 'pending', 'sending'].includes(value)) return 'bg-amber-100 text-amber-900 dark:bg-amber-950/50 dark:text-amber-200'
  return 'bg-slate-100 text-slate-700 dark:bg-slate-800 dark:text-slate-300'
}

export const outcomeLabels: Record<string, string> = {
  gate_false: 'suppressed (gate)',
  gate_indeterminate: 'suppressed (gate unknown)',
  after_stop: 'after stop',
  overlap: 'suppressed (overlap)',
  cooldown: 'suppressed (cooldown)',
  triggers_exhausted: 'triggers exhausted',
  max_runs: 'run limit reached',
  would_dispatch: 'would call',
  would_wait: 'would wait',
  satisfied: 'condition met',
  timeout: 'timed out',
  elapsed: 'elapsed',
  gate_recheck_false: 'skipped (gate recheck)',
  gate_recheck_indeterminate: 'skipped (gate unknown)',
  suppressed: 'not sent (quiet hour)',
  refused: 'refused (allowlist)',
}

export const noticeKinds: Record<string, string> = {
  failed: 'A run failed',
  partial: 'A run only partly completed',
  uncertain: "A run's result is uncertain",
  missed: 'An occurrence was missed',
  blocked: 'The task was blocked',
}

export function describeTemplate(use: TemplateUse) {
  const values = Object.entries(use.parameters ?? {}).map(([name, value]) => `${name}: ${String(value)}`).join(', ')
  return `${use.id} v${use.version}${values ? ` (${values})` : ''}`
}
