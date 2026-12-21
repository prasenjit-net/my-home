import { useQuery } from '@tanstack/react-query'
import { Activity, Binary, Globe } from 'lucide-react'
import HomeDashboardList from '../components/HomeDashboardList'
import SectionHeader from '../components/SectionHeader'
import StatCard from '../components/StatCard'
import StatusBadge from '../components/StatusBadge'
import { healthApi, metaApi } from '../services/api'

export default function DashboardPage() {
  const healthQuery = useQuery({ queryKey: ['health'], queryFn: healthApi.get, refetchInterval: 10000 })
  const metaQuery = useQuery({ queryKey: ['meta'], queryFn: metaApi.get })

  const health = healthQuery.data
  const meta = metaQuery.data
  const failed = healthQuery.error || metaQuery.error

  return (
    <div className="space-y-10 p-8">
      <div className="space-y-6">
        <SectionHeader
          title="Dashboard"
          description="Home automation, AI assistant, and voice conversations."
          action={health && <StatusBadge status={health.status} />}
        />

        {failed ? (
          <div className="rounded-lg border border-red-200 bg-red-50 p-4 text-red-700 dark:border-red-900/40 dark:bg-red-950/40 dark:text-red-300">
            Failed to load the server's status.
          </div>
        ) : health && meta ? (
          <div className="grid grid-cols-1 gap-4 md:grid-cols-3">
            <StatCard label="Status" value={health.status.toUpperCase()} description="Server health from /api/health" icon={Activity} tone="bg-emerald-50 text-emerald-600 dark:bg-emerald-900/20 dark:text-emerald-300" />
            <StatCard label="Environment" value={meta.environment} description="Current app environment" icon={Globe} tone="bg-sky-50 text-sky-600 dark:bg-sky-900/20 dark:text-sky-300" />
            <StatCard label="Version" value={meta.version.version} description="Running application build" icon={Binary} tone="bg-amber-50 text-amber-600 dark:bg-amber-900/20 dark:text-amber-300" />
          </div>
        ) : (
          <div className="grid animate-pulse grid-cols-1 gap-4 md:grid-cols-3">
            {Array.from({ length: 3 }).map((_, index) => (
              <div key={index} className="h-36 rounded-xl bg-gray-200 dark:bg-slate-800" />
            ))}
          </div>
        )}
      </div>

      <section className="space-y-4" aria-labelledby="home-dashboards">
        <div>
          <h2 id="home-dashboards" className="text-lg font-semibold text-gray-900 dark:text-slate-100">
            Home dashboards
          </h2>
          <p className="mt-1 text-sm text-gray-500 dark:text-slate-400">
            Live views of your home. Each opens full-screen at its own address. On a wall tablet, open it as a wall tablet, then add it to the home screen.
          </p>
        </div>
        <HomeDashboardList />
      </section>
    </div>
  )
}
