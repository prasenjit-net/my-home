import { useEffect, useMemo, useRef, useState } from 'react'
import { BedDouble, Laptop, Sofa, type LucideIcon } from 'lucide-react'
import { useCallService, useEntities } from '../../home/hooks'
import { isUnavailable, listAttr, numberAttr, stringAttr } from '../../home/tiles/entity'
import type { Entity } from '../../home/types'

/** Which windows of the drawn house a zone lights. */
export type HouseWindows = 'ground' | 'upper' | 'wing'

export interface Zone {
  id: string
  name: string
  icon: LucideIcon
  /** The climate entity that heats or cools the zone. */
  entity: string
  /** A sensor that reads the room better than the device's own, such as a
   * space heater's, which sits next to the heat. */
  room?: string
  windows: HouseWindows
  /** On the twin layout: a full dial, or a small capsule. */
  twin: 'dial' | 'capsule'
}

export const zones: Zone[] = [
  { id: 'downstairs', name: 'Downstairs', icon: Sofa, entity: 'climate.downstairs_thermostat_t6_pro_thermostat', windows: 'ground', twin: 'dial' },
  { id: 'upstairs', name: 'Upstairs', icon: BedDouble, entity: 'climate.upstairs_thermostat_t6_pro_thermostat', windows: 'upper', twin: 'dial' },
  {
    id: 'office',
    name: 'Office',
    icon: Laptop,
    entity: 'climate.smart_space_heater',
    room: 'sensor.office_office_presence_sensor_temperature',
    windows: 'wing',
    twin: 'capsule',
  },
]

export const WEATHER = 'weather.wardrobe_home'
export const SUN = 'sun.sun'
export const OUTDOOR_HUMIDITY = 'sensor.living_room_downstairs_thermostat_cloud_outdoor_humidity'
export const INDOOR_HUMIDITY = 'sensor.office_office_presence_sensor_humidity'

/** heating and cooling are what the device is doing now; on means a mode
 * other than off, at rest. */
export type Activity = 'heating' | 'cooling' | 'fan' | 'on' | 'off' | 'unavailable'

export interface ZoneState {
  zone: Zone
  entity: Entity | undefined
  available: boolean
  mode: string
  action: string | undefined
  activity: Activity
  current: number | undefined
  target: number | undefined
  low: number | undefined
  high: number | undefined
  min: number
  max: number
  step: number
  unit: string
  modes: string[]
  /** How hard the zone is working, 0 to 1: the gap to the setpoint. */
  intensity: number
}

/** Modes the page offers, in the order it shows them. */
export const modeOrder = ['heat', 'cool', 'heat_cool', 'auto', 'dry', 'fan_only', 'off']

function activityOf(entity: Entity | undefined, mode: string, action: string | undefined): Activity {
  if (isUnavailable(entity)) return 'unavailable'
  if (mode === 'off' || action === 'off') return 'off'
  if (action === 'heating' || action === 'preheating') return 'heating'
  if (action === 'cooling') return 'cooling'
  if (action === 'fan') return 'fan'
  // A device that does not say what it is doing: assume its mode.
  if (!action && mode === 'heat') return 'heating'
  if (!action && mode === 'cool') return 'cooling'
  return 'on'
}

/** A zone's climate from its device and, when it has one, its room sensor. */
export function zoneState(zone: Zone, entity: Entity | undefined, room: Entity | undefined): ZoneState {
  const mode = entity?.state ?? 'off'
  const action = stringAttr(entity, 'hvac_action')
  const unit = stringAttr(entity, 'temperature_unit') ?? '°C'
  const reading = room && room.state.trim() !== '' ? Number(room.state) : NaN
  const current = Number.isFinite(reading) ? reading : numberAttr(entity, 'current_temperature')
  const target = numberAttr(entity, 'temperature')
  const activity = activityOf(entity, mode, action)
  const span = unit.includes('F') ? 5 : 3
  const gap = target !== undefined && current !== undefined ? Math.abs(target - current) : span / 2
  const intensity = activity === 'heating' || activity === 'cooling' ? 0.35 + 0.65 * Math.min(1, gap / span) : 0
  return {
    zone,
    entity,
    available: !isUnavailable(entity),
    mode,
    action,
    activity,
    current,
    target,
    low: numberAttr(entity, 'target_temp_low'),
    high: numberAttr(entity, 'target_temp_high'),
    min: numberAttr(entity, 'min_temp') ?? 7,
    max: numberAttr(entity, 'max_temp') ?? 35,
    step: numberAttr(entity, 'target_temp_step') ?? (unit.includes('F') ? 1 : 0.5),
    unit,
    modes: modeOrder.filter((option) => listAttr(entity, 'hvac_modes').includes(option)),
    intensity,
  }
}

/** Every zone's climate, live, in the order given. */
export function useZones(list: Zone[]): ZoneState[] {
  const devices = useEntities(list.map((zone) => zone.entity))
  const rooms = useEntities(list.flatMap((zone) => (zone.room ? [zone.room] : [])))
  return useMemo(() => {
    let next = 0
    return list.map((zone, index) => zoneState(zone, devices[index], zone.room ? rooms[next++] : undefined))
  }, [list, devices, rooms])
}

/** How long taps on − and + gather before the setpoint is sent. */
const SETTLE_MS = 900

/**
 * A zone's setpoint while it is being changed: shown at once, and sent to
 * Home Assistant when the taps or the drag stop. Key its component by the
 * zone, so another zone starts clean.
 */
export function useSetpoint(state: ZoneState) {
  const callService = useCallService()
  const id = state.zone.entity
  const [draft, setDraftState] = useState<number>()
  // The latest draft, for taps faster than a render.
  const latest = useRef<number | undefined>(undefined)
  const setDraft = (value: number | undefined) => {
    latest.current = value
    setDraftState(value)
  }
  const settle = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(settle.current), [])

  const send = (value: number) => {
    clearTimeout(settle.current)
    setDraft(undefined)
    void callService('climate', 'set_temperature', { entity_id: id, temperature: value }, { [id]: { attributes: { temperature: value } } })
  }
  const round = (value: number) => {
    const snapped = Math.round(value / state.step) * state.step
    return Math.min(state.max, Math.max(state.min, Number(snapped.toFixed(2))))
  }

  return {
    shown: draft ?? state.target,
    dirty: draft !== undefined,
    /** Shows value; sends it now when final, or after a pause. */
    set(value: number, final: boolean) {
      const next = round(value)
      if (final) {
        if (next !== state.target) send(next)
        else setDraft(undefined)
        return
      }
      setDraft(next)
      clearTimeout(settle.current)
    },
    /** A tap on − or +: sent once the taps stop. */
    nudge(direction: 1 | -1) {
      const start = latest.current ?? state.target
      if (start === undefined) return
      const next = round(start + direction * state.step)
      setDraft(next)
      clearTimeout(settle.current)
      settle.current = setTimeout(() => send(next), SETTLE_MS)
    },
  }
}

export function useSetMode(id: string) {
  const callService = useCallService()
  return (mode: string) => callService('climate', 'set_hvac_mode', { entity_id: id, hvac_mode: mode }, { [id]: { state: mode } })
}
