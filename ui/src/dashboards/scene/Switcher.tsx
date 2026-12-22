import { Lightbulb, Shield, Thermometer, type LucideIcon } from 'lucide-react'
import { Link, useSearchParams } from 'react-router-dom'
import { findDashboard } from '../index'
import './scene.css'

/** The scene dashboards, in the switcher's order. */
const scenes: { slug: string; icon: LucideIcon }[] = [
  { slug: 'climate', icon: Thermometer },
  { slug: 'lights', icon: Lightbulb },
  { slug: 'security', icon: Shield },
]

/** What carries over to the next dashboard: wall tablet mode, the pretend
 * home, and the preview's time and weather. A dashboard's own options,
 * such as Security's state, stay behind. */
const KEEP = ['kiosk', 'demo', 'time', 'weather', 'temp', 'wind']

function carried(search: URLSearchParams) {
  const parts = KEEP.flatMap((name) => {
    const value = search.get(name)
    if (value === null) return []
    return [value === '' ? name : `${name}=${encodeURIComponent(value).replace(/%3A/g, ':')}`]
  })
  return parts.length > 0 ? `?${parts.join('&')}` : ''
}

/**
 * A pill floating at the top of the scene dashboards, for going straight
 * from one to another. Put it inside the page's root, which leaves room
 * for it with scene-with-switcher.
 */
export function SceneSwitcher({ current }: { current: string }) {
  const [search] = useSearchParams()
  const query = carried(search)
  return (
    <nav className="scene-switcher" aria-label="Dashboards">
      {scenes.map(({ slug, icon: Icon }) => {
        const title = findDashboard(slug)?.title ?? slug
        return (
          <Link key={slug} to={`/d/${slug}${query}`} className="scene-switcher-link" aria-current={slug === current ? 'page' : undefined}>
            <Icon aria-hidden />
            <span>{title}</span>
          </Link>
        )
      })}
    </nav>
  )
}
