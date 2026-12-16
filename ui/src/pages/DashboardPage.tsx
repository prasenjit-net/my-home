import { useQuery } from '@tanstack/react-query'
import { Activity, Binary, Globe } from 'lucide-react'
import SectionHeader from '../components/SectionHeader'
import StatCard from '../components/StatCard'
import StatusBadge from '../components/StatusBadge'
import { healthApi, metaApi } from '../services/api'

export default function DashboardPage() {
  const healthQuery = useQuery({ queryKey: ['health'], queryFn: healthApi.get, refetchInterval: 10000 })
  const metaQuery = useQuery({ queryKey: ['meta'], queryFn: metaApi.get })

  if (healthQuery.isLoading || metaQuery.isLoading) {
    return (
      <div className="p-8">
        <div className="space-y-6 animate-pulse">
          <div className="h-8 w-56 rounded bg-gray-200 dark:bg-slate-800" />
          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            {Array.from({ length: 3 }).map((_, index) => (
              <div key={index} className="h-36 rounded-xl bg-gray-200 dark:bg-slate-800" />
            ))}
          </div>
        </div>
      </div>
    )
  }

  if (healthQuery.error || metaQuery.error) {
    return (
      <div className="p-8">
        <div className="rounded-lg border border-red-200 bg-red-50 p-4 text-red-700 dark:border-red-900/40 dark:bg-red-950/40 dark:text-red-300">
          Failed to load dashboard data.
        </div>
      </div>
    )
  }

  if (!healthQuery.data || !metaQuery.data) {
    return null
  }

  const health = healthQuery.data
  const meta = metaQuery.data

  return (
    <div className="space-y-8 p-8">
      <SectionHeader
        title="Dashboard"
        description="Home automation, AI assistant, and voice conversations."
        action={<StatusBadge status={health.status} />}
      />

      <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
        <StatCard label="Status" value={health.status.toUpperCase()} description="Server health from /api/health" icon={Activity} tone="bg-emerald-50 text-emerald-600 dark:bg-emerald-900/20 dark:text-emerald-300" />
        <StatCard label="Environment" value={meta.environment} description="Current app environment" icon={Globe} tone="bg-sky-50 text-sky-600 dark:bg-sky-900/20 dark:text-sky-300" />
        <StatCard label="Version" value={meta.version.version} description="Running application build" icon={Binary} tone="bg-amber-50 text-amber-600 dark:bg-amber-900/20 dark:text-amber-300" />
      </div>
    </div>
  )
}
