import { Link } from 'react-router-dom'
import { ArrowUpRight } from 'lucide-react'
import SectionHeader from '../components/SectionHeader'
import { dashboards } from '../dashboards'

export default function DashboardsPage() {
  return (
    <div className="space-y-8 p-8">
      <SectionHeader
        title="Dashboards"
        description="Live views of your home. Each opens full-screen at its own address, ready for a wall tablet."
      />
      <ul className="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
        {dashboards.map((dashboard) => (
          <li key={dashboard.slug}>
            <Link
              to={`/d/${dashboard.slug}`}
              className="group flex h-full flex-col rounded-xl border border-gray-200 bg-white p-5 transition-colors hover:border-primary-300 hover:bg-primary-50/40 dark:border-slate-800 dark:bg-slate-900 dark:hover:border-primary-700 dark:hover:bg-slate-800/60"
            >
              <div className="flex items-start justify-between gap-3">
                <h2 className="font-semibold text-gray-900 dark:text-slate-100">{dashboard.title}</h2>
                <ArrowUpRight className="h-4 w-4 text-gray-400 transition-colors group-hover:text-primary-600 dark:group-hover:text-primary-300" aria-hidden />
              </div>
              <p className="mt-1 flex-1 text-sm text-gray-500 dark:text-slate-400">{dashboard.description}</p>
              <p className="mt-4 font-mono text-xs text-gray-400 dark:text-slate-500">/d/{dashboard.slug}</p>
            </Link>
          </li>
        ))}
      </ul>
    </div>
  )
}
