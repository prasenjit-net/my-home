import { lazy, type ComponentType, type LazyExoticComponent } from 'react'
import type { KioskOptions } from '../home/kiosk/options'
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
  /** 'tracked' (the default) streams only the entities the dashboard's tiles
   * use. 'all' streams every entity, for pages that list them. */
  follow?: 'tracked' | 'all'
  /** Runs the dashboard against these pretend entities instead of Home
   * Assistant. */
  demo?: () => Promise<HassState[]>
  /** Pretend entities the dashboard runs against when opened with ?demo,
   * to try it without touching real devices. */
  preview?: () => Promise<HassState[]>
  /** How the dashboard behaves on a wall tablet, when opened with ?kiosk:
   * when to dim, when to reload. See KioskOptions for the defaults. */
  kiosk?: KioskOptions
  component: LazyExoticComponent<ComponentType>
}

export const dashboards: DashboardDefinition[] = [
  {
    slug: 'downstairs',
    title: 'Downstairs',
    description: 'The living room, kitchen, dining room, and guest bedroom, the door and the yard, the garage, energy, and leak sensors.',
    component: lazy(() => import('./DownstairsDashboard')),
  },
  {
    slug: 'upstairs',
    title: 'Upstairs',
    description: 'The bedrooms, the loft, the office, and the bathrooms, with bedtime scenes first.',
    // Outside bedrooms: dim earlier, and further.
    kiosk: { dim: { from: '21:00', to: '07:00', brightness: 0.12 } },
    component: lazy(() => import('./UpstairsDashboard')),
  },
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
  {
    slug: 'gallery',
    title: 'Tile gallery',
    description: 'Every tile, running against a pretend home, so you can try them without touching real devices.',
    demo: () => import('./gallery/demoHome').then((module) => module.demoHome),
    component: lazy(() => import('./gallery/GalleryDashboard')),
  },
  {
    slug: 'entities',
    title: 'All entities',
    description: 'Every entity in Home Assistant, updating live. Switch lights, switches, and fans on and off.',
    follow: 'all',
    component: lazy(() => import('./EntitiesDashboard')),
  },
]

export const findDashboard = (slug: string | undefined) => dashboards.find((dashboard) => dashboard.slug === slug)
