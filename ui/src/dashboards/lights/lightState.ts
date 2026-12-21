import { useCallback, useMemo } from 'react'
import { useCallService, useEntities } from '../../home/hooks'
import { kelvinToRgb } from '../../home/tiles/color'
import { isUnavailable, listAttr, numberAttr } from '../../home/tiles/entity'
import type { Entity, Optimistic } from '../../home/types'
import { clamp, type RGB } from '../scene/sky'
import { rooms, type LightDef, type RoomDef } from './rooms'
import type { Call } from './shortcuts'

/** Plain on and off bulbs and switches, which do not say their colour,
 * shine a warm white. */
const WARM_WHITE: RGB = kelvinToRgb(2900)

export interface LightState {
  def: LightDef
  entity: Entity | undefined
  on: boolean
  unavailable: boolean
  /** How bright, 0 to 1: 1 for lights that only switch. */
  level: number
  colour: RGB
  dims: boolean
  /** The white range, in kelvin, when the light can change it. */
  temperature?: { min: number; max: number; value: number | undefined }
  /** Whether it can take any colour. */
  coloured: boolean
}

export interface RoomState {
  room: RoomDef
  lights: LightState[]
  on: LightState[]
  /** How lit the room is, 0 to 1. */
  level: number
  /** The colour of its light, mixed from the lights that are on. */
  colour: RGB
  pending: boolean
}

function colourOf(entity: Entity | undefined): RGB {
  const rgb = entity?.attributes.rgb_color
  if (Array.isArray(rgb) && rgb.length === 3 && rgb.every((part) => typeof part === 'number')) return rgb as RGB
  const kelvin = numberAttr(entity, 'color_temp_kelvin')
  return kelvin ? kelvinToRgb(kelvin) : WARM_WHITE
}

export function lightState(def: LightDef, entity: Entity | undefined): LightState {
  const modes = listAttr(entity, 'supported_color_modes')
  const brightness = numberAttr(entity, 'brightness')
  const on = entity?.state === 'on'
  const min = numberAttr(entity, 'min_color_temp_kelvin')
  const max = numberAttr(entity, 'max_color_temp_kelvin')
  return {
    def,
    entity,
    on,
    unavailable: isUnavailable(entity),
    // A dimmed bulb still shows: never below a fifth.
    level: on ? (brightness === undefined ? 1 : 0.2 + 0.8 * clamp(brightness / 255)) : 0,
    colour: colourOf(entity),
    dims: modes.length > 0 ? modes.some((mode) => mode !== 'onoff') : brightness !== undefined,
    temperature: modes.includes('color_temp') && min && max ? { min, max, value: numberAttr(entity, 'color_temp_kelvin') } : undefined,
    coloured: modes.some((mode) => ['hs', 'xy', 'rgb', 'rgbw', 'rgbww'].includes(mode)),
  }
}

export function roomState(room: RoomDef, entities: (Entity | undefined)[]): RoomState {
  const lights = room.lights.map((def, index) => lightState(def, entities[index]))
  const on = lights.filter((light) => light.on)
  const total = on.reduce((sum, light) => sum + light.level, 0)
  const colour: RGB = total > 0 ? ([0, 1, 2].map((part) => on.reduce((sum, light) => sum + light.colour[part] * light.level, 0) / total) as RGB) : WARM_WHITE
  return {
    room,
    lights,
    on,
    level: clamp(total / Math.max(1.5, lights.length * 0.6)),
    colour,
    pending: lights.some((light) => light.entity?.pending),
  }
}

const ids = rooms.flatMap((room) => room.lights.map((light) => light.entity))
// Where each room's lights start in ids.
const starts = rooms.map((_, index) => rooms.slice(0, index).reduce((sum, room) => sum + room.lights.length, 0))

/** Every room, with its lights' live state. */
export function useRooms(): RoomState[] {
  const entities = useEntities(ids)
  return useMemo(() => rooms.map((room, index) => roomState(room, entities.slice(starts[index], starts[index] + room.lights.length))), [entities])
}

const turned = (entities: string[], state: 'on' | 'off'): Optimistic => Object.fromEntries(entities.map((id) => [id, { state }]))

/** What the dashboard does to lights, rooms, scenes, and scripts. Rooms are
 * switched by naming their lights: Home Assistant areas are not targets
 * dashboards may use. */
export function useLightActions() {
  const callService = useCallService()
  return useMemo(() => {
    const toggle = (light: LightState) =>
      callService('light', light.on ? 'turn_off' : 'turn_on', { entity_id: light.def.entity }, turned([light.def.entity], light.on ? 'off' : 'on'))
    const brightness = (light: LightState, percent: number) =>
      percent === 0
        ? callService('light', 'turn_off', { entity_id: light.def.entity }, turned([light.def.entity], 'off'))
        : callService(
            'light',
            'turn_on',
            { entity_id: light.def.entity, brightness_pct: percent },
            { [light.def.entity]: { state: 'on', attributes: { brightness: Math.round((percent / 100) * 255) } } },
          )
    const temperature = (light: LightState, kelvin: number) =>
      callService(
        'light',
        'turn_on',
        { entity_id: light.def.entity, color_temp_kelvin: kelvin },
        { [light.def.entity]: { state: 'on', attributes: { color_temp_kelvin: kelvin, rgb_color: kelvinToRgb(kelvin), color_mode: 'color_temp' } } },
      )
    const colour = (light: LightState, rgb: RGB) =>
      callService(
        'light',
        'turn_on',
        { entity_id: light.def.entity, rgb_color: rgb },
        { [light.def.entity]: { state: 'on', attributes: { rgb_color: rgb, color_mode: 'hs' } } },
      )
    /** Switches a room's lights all off when any is on, else all on. */
    const room = (state: RoomState, to: 'on' | 'off' = state.on.length > 0 ? 'off' : 'on') => {
      const targets = (to === 'off' ? state.on : state.lights.filter((light) => !light.unavailable)).map((light) => light.def.entity)
      if (targets.length === 0) return Promise.resolve(true)
      return callService('light', to === 'off' ? 'turn_off' : 'turn_on', { entity_id: targets }, turned(targets, to))
    }
    const scene = (entity: string) => callService('scene', 'turn_on', { entity_id: entity })
    const script = (entity: string, variables?: Record<string, unknown>) =>
      callService('script', 'turn_on', variables ? { entity_id: entity, variables } : { entity_id: entity })
    /** Runs a shortcut's call. */
    const run = (call: Call) => (call.kind === 'script' ? script(call.entity, call.variables) : scene(call.entity))
    return { toggle, brightness, temperature, colour, room, scene, script, run }
  }, [callService])
}

export type LightActions = ReturnType<typeof useLightActions>

/** A function for a room's lights: by id, for handlers that only have one. */
export function useRoomById(states: RoomState[]) {
  return useCallback((id: string | undefined) => states.find((state) => state.room.id === id), [states])
}
