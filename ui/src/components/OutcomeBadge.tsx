import clsx from 'clsx'
import { outcomeLabels, outcomeTone } from '../services/tasks'

export default function OutcomeBadge({ value }: { value?: string }) {
  if (!value) return <span className="text-xs text-gray-500 dark:text-slate-400">—</span>
  return (
    <span className={clsx('inline-flex rounded-md px-2 py-0.5 text-xs font-medium', outcomeTone(value))}>
      {outcomeLabels[value] ?? value}
    </span>
  )
}
