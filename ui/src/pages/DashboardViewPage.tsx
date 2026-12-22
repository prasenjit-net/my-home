import { Suspense, useEffect } from 'react'
import { Link, useParams, useSearchParams } from 'react-router-dom'
import { Loader2 } from 'lucide-react'
import { findDashboard } from '../dashboards'
import HomeProvider from '../home/HomeProvider'
import { API_BASE } from '../services/api'
import { KioskContext } from '../home/kiosk/context'

/** Shows one dashboard full-screen, without the app's navigation, for wall
 * tablets and phones. */
export default function DashboardViewPage() {
  const { slug } = useParams()
  const dashboard = findDashboard(slug)
  const [search] = useSearchParams()
  const kiosk = search.has('kiosk')
  const demo = dashboard?.demo ?? (search.has('demo') ? dashboard?.preview : undefined)

  useEffect(() => {
    document.title = dashboard ? dashboard.title : 'Dashboard not found'
  }, [dashboard])

  // Adding the page to a home screen installs this dashboard, opening
  // full-screen in kiosk mode.
  useEffect(() => {
    if (!dashboard) return
    const query = new URLSearchParams({ slug: dashboard.slug, title: dashboard.title })
    const manifest = Object.assign(document.createElement('link'), { rel: 'manifest', href: `${API_BASE}/dashboards/manifest?${query}` })
    const title = Object.assign(document.createElement('meta'), { name: 'apple-mobile-web-app-title', content: dashboard.title })
    document.head.append(manifest, title)
    return () => {
      manifest.remove()
      title.remove()
    }
  }, [dashboard])

  if (!dashboard) {
    return (
      <div className="flex min-h-screen flex-col items-center justify-center gap-3 bg-slate-950 p-8 text-center text-slate-200">
        <p className="text-lg font-semibold">There is no dashboard called “{slug}”.</p>
        <Link to="/dashboard" className="text-sm text-primary-300 underline underline-offset-4">
          See all dashboards
        </Link>
      </div>
    )
  }

  const Dashboard = dashboard.component
  return (
    <KioskContext.Provider value={{ enabled: kiosk, options: dashboard.kiosk }}>
      <HomeProvider key={`${dashboard.slug}${demo ? ' demo' : ''}`} follow={dashboard.follow} demo={demo}>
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
    </KioskContext.Provider>
  )
}
