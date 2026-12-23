import { lazy, type ComponentType, type LazyExoticComponent } from 'react'
import type { HassState } from '../home/types'

/**
 * A dashboard lives at /d/<slug>. To add one, write its component in this
 * folder and list it here. Each loads only when opened, so a wall tablet
 * downloads just its own dashboard.
 */
export interface DashboardDefinition {
  slug: string
  title: string
  description: string
  /** Pretend entities the dashboard runs against when opened with ?demo,
   * to try it without touching real devices. */
  preview?: () => Promise<HassState[]>
  component: LazyExoticComponent<ComponentType>
}

export const dashboards: DashboardDefinition[] = [
  {
    slug: 'climate',
    title: 'Climate',
    description: 'Heating and cooling in every zone, over a sky that follows the weather, the time of day, and the thermostats. Add ?demo to try it with a pretend home.',
    preview: () => import('./climate/demo').then((module) => module.climateDemo),
    component: lazy(() => import('./climate/ClimateDashboard')),
  },
  {
    slug: 'lights',
    title: 'Lights',
    description: 'Every room’s lights, drawn lit in their own colours across one house, with scenes and shortcuts ordered by the time of day. Add ?demo to try it with a pretend home.',
    preview: () => import('./lights/demo').then((module) => module.lightsDemo()),
    component: lazy(() => import('./lights/LightsDashboard')),
  },
  {
    slug: 'security',
    title: 'Security',
    description: 'The alarms, the gate, the garage, every door and window, and the cameras, drawn on the property under a sky that follows the time of day and turns with the alarm. Read only. Add ?demo to try it with a pretend home.',
    preview: () => import('./security/demo').then((module) => module.securityDemo()),
    component: lazy(() => import('./security/SecurityDashboard')),
  },
]

export const findDashboard = (slug: string | undefined) => dashboards.find((dashboard) => dashboard.slug === slug)
