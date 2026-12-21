import { Suspense, useEffect } from 'react'
import { Link, useParams } from 'react-router-dom'
import { Loader2 } from 'lucide-react'
import { findDashboard } from '../dashboards'
import HomeProvider from '../home/HomeProvider'

/** Shows one dashboard full-screen, without the app's navigation, for wall
 * tablets and phones. */
export default function DashboardViewPage() {
  const { slug } = useParams()
  const dashboard = findDashboard(slug)

  useEffect(() => {
    document.title = dashboard ? dashboard.title : 'Dashboard not found'
  }, [dashboard])

  if (!dashboard) {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-3 bg-slate-950 p-8 text-center text-slate-200">
        <p className="text-lg font-semibold">There is no dashboard called “{slug}”.</p>
        <Link to="/dashboards" className="text-sm text-primary-300 underline underline-offset-4">
          See all dashboards
        </Link>
      </div>
    )
  }

  const Dashboard = dashboard.component
  return (
    <HomeProvider key={dashboard.slug} follow={dashboard.follow} demo={dashboard.demo}>
      <Suspense
        fallback={
          <div className="flex min-h-screen items-center justify-center bg-slate-950 text-slate-400">
            <Loader2 className="h-6 w-6 animate-spin" aria-label="Loading dashboard" />
          </div>
        }
      >
        <Dashboard />
      </Suspense>
    </HomeProvider>
  )
}
