import { Armchair, BedDouble, BedSingle, Clapperboard, DoorClosed, Fence, LampCeiling, MoonStar, TreePine, type LucideIcon } from 'lucide-react'

export interface Call {
  kind: 'script' | 'scene'
  entity: string
  variables?: Record<string, unknown>
}

export interface ShortcutWay {
  name: string
  icon: LucideIcon
  call: Call
  /** The local hours it is used at, from this home's logbook. */
  hours: number[] | 'dusk'
}

export interface Shortcut {
  id: string
  /** Shortcuts that change the whole house are held to run, so a stray
   * tap does not. */
  hold?: boolean
  /** A short line under the name, for the bigger ones. */
  detail?: string
  way: ShortcutWay
  /** For a shortcut that turns something on and off: its other way, taken
   * while any of watch is on. */
  off?: ShortcutWay & { watch: string[] }
}

/**
 * The shortcuts, scripts first: they are what this home runs most. Hours
 * are from a month of the logbook.
 */
export const shortcuts: Shortcut[] = [
  {
    id: 'wind-down',
    hold: true,
    detail: 'Downstairs, loft, office dark; bedtimes',
    way: { name: 'Wind down', icon: MoonStar, call: { kind: 'script', entity: 'script.wind_down' }, hours: [23, 0, 1] },
  },
  {
    id: 'downstairs-off',
    hold: true,
    detail: 'Keeps the idol lights',
    way: { name: 'Downstairs off', icon: Armchair, call: { kind: 'script', entity: 'script.downstairs_lights_off_except_guest_idol' }, hours: [22, 23, 0] },
  },
  {
    id: 'outdoor',
    way: {
      name: 'Outside on',
      icon: Fence,
      call: { kind: 'script', entity: 'script.outdoor_lighting_control', variables: { turn_on: true } },
      hours: 'dusk',
    },
    off: {
      name: 'Outside off',
      icon: Fence,
      call: { kind: 'script', entity: 'script.outdoor_lighting_control', variables: { turn_on: false } },
      hours: [22, 23, 0, 5],
      watch: ['light.outdoor_permanent_light', 'light.outdoor_flood_lights', 'light.outdoor_fence_light', 'light.outdoor_decoration_light_2'],
    },
  },
  {
    id: 'away',
    hold: true,
    detail: 'Lights and climate off, cameras on',
    way: { name: 'Away', icon: DoorClosed, call: { kind: 'script', entity: 'script.away_mode' }, hours: [14, 16, 17, 18] },
  },
  {
    id: 'bedtime',
    way: { name: 'Bedtime', icon: BedDouble, call: { kind: 'scene', entity: 'scene.time_to_sleep_master' }, hours: [23, 0, 1] },
  },
  {
    id: 'tatan-bedtime',
    way: { name: 'Tatan’s bedtime', icon: BedSingle, call: { kind: 'scene', entity: 'scene.time_to_sleep_tatan' }, hours: [23, 0] },
  },
  {
    id: 'loft-off',
    way: { name: 'Loft off', icon: LampCeiling, call: { kind: 'scene', entity: 'scene.dark_loft' }, hours: [23, 0] },
  },
  {
    id: 'movie',
    way: { name: 'Movie time', icon: Clapperboard, call: { kind: 'scene', entity: 'scene.movie_time' }, hours: [19, 20, 21, 22] },
  },
  {
    id: 'christmas',
    way: { name: 'Christmas on', icon: TreePine, call: { kind: 'scene', entity: 'scene.christmas_lights_on' }, hours: [16, 17, 18] },
    off: {
      name: 'Christmas off',
      icon: TreePine,
      call: { kind: 'scene', entity: 'scene.christmas_lights_off' },
      hours: [23, 0, 4],
      watch: ['switch.dual_smart_plug_2_outlet_1', 'switch.dual_smart_plug_2_outlet_2'],
    },
  },
]

export const watched = shortcuts.flatMap((shortcut) => shortcut.off?.watch ?? [])

/** Hours apart on the clock, the short way round. */
const apart = (a: number, b: number) => Math.min(Math.abs(a - b), 24 - Math.abs(a - b))

/** The hours a shortcut's way is used at, with dusk taken from the sunset:
 * the hour before it until nine. */
export function hoursOf(way: ShortcutWay, sunset: Date | undefined) {
  if (way.hours !== 'dusk') return way.hours
  const from = sunset ? sunset.getHours() - 1 : 16
  const hours: number[] = []
  for (let hour = from; hour <= 21; hour++) hours.push(hour)
  return hours
}

export interface ShortcutNow {
  shortcut: Shortcut
  way: ShortcutWay
  /** Whether this is the time it is usually used. */
  suggested: boolean
}

/**
 * The shortcuts for this moment: up to three used around this hour come
 * first, marked; the rest keep their places, so they stay where hands
 * expect them.
 */
export function shortcutsNow(isOn: (entity: string) => boolean, now: Date, sunset: Date | undefined): ShortcutNow[] {
  const hour = now.getHours()
  const all = shortcuts.map((shortcut) => {
    const way = shortcut.off && shortcut.off.watch.some(isOn) ? shortcut.off : shortcut.way
    const distance = Math.min(...hoursOf(way, sunset).map((at) => apart(at, hour)))
    return { shortcut, way, distance }
  })
  const near = all
    .filter((entry) => entry.distance === 0)
    .sort((a, b) => Number(a.way.call.kind === 'scene') - Number(b.way.call.kind === 'scene'))
    .slice(0, 3)
  const rest = all.filter((entry) => !near.includes(entry))
  return [...near.map((entry) => ({ ...entry, suggested: true })), ...rest.map((entry) => ({ ...entry, suggested: false }))].map(
    ({ shortcut, way, suggested }) => ({ shortcut, way, suggested }),
  )
}
