import { lazy, type ComponentType, type LazyExoticComponent } from 'react'

/**
 * A dashboard lives at /d/<slug>. To add one, write its component in this
 * folder and list it here. Each loads only when opened, so a wall tablet
 * downloads just its own dashboard.
 */
export interface DashboardDefinition {
  slug: string
  title: string
  description: string
  /** 'tracked' (the default) streams only the entities the dashboard's tiles
   * use. 'all' streams every entity, for pages that list them. */
  follow?: 'tracked' | 'all'
  component: LazyExoticComponent<ComponentType>
}

export const dashboards: DashboardDefinition[] = [
  {
    slug: 'entities',
    title: 'All entities',
    description: 'Every entity in Home Assistant, updating live. Switch lights, switches, and fans on and off.',
    follow: 'all',
    component: lazy(() => import('./EntitiesDashboard')),
  },
]

export const findDashboard = (slug: string | undefined) => dashboards.find((dashboard) => dashboard.slug === slug)
