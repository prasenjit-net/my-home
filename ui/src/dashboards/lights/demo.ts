import { kelvinToRgb } from '../../home/tiles/color'
import type { HassState } from '../../home/types'
import { rooms } from './rooms'

const at = '2026-12-21T18:30:00Z'
const entity = (entity_id: string, state: string, attributes: Record<string, unknown>): HassState => ({
  entity_id,
  state,
  attributes,
  last_changed: at,
  last_updated: at,
})

type Target = { state: 'on' | 'off'; attributes?: Record<string, unknown> }
type Targets = Record<string, Target>

const off: Target = { state: 'off' }
const on = (brightness = 255, kelvin?: number, rgb?: [number, number, number]): Target => ({
  state: 'on',
  attributes: {
    brightness,
    ...(kelvin ? { color_temp_kelvin: kelvin, rgb_color: kelvinToRgb(kelvin), color_mode: 'color_temp' } : {}),
    ...(rgb ? { rgb_color: rgb, color_mode: 'hs' } : {}),
  },
})

const lightsOf = (...ids: string[]) => rooms.filter((room) => ids.includes(room.id)).flatMap((room) => room.lights.map((light) => light.entity))
const allOff = (...ids: string[]): Targets => Object.fromEntries(lightsOf(...ids).map((id) => [id, off]))

// What this home's lights can do, as Home Assistant reports it.
const modes: Record<string, string[]> = {
  'light.master_bedroom_master_bedroom_fan': ['color_temp'],
  'light.master_bedroom_left_light': ['color_temp', 'hs', 'xy'],
  'light.master_bedroom_right_light': ['color_temp', 'hs', 'xy'],
  'light.master_bedroom_night_stand': ['color_temp', 'hs', 'xy'],
  'light.smart_dimmer_switch_3_way': ['brightness'],
  'light.christmas_tree_light': ['color_temp', 'hs'],
  'light.tatan_bedroom_night_light': ['color_temp', 'hs', 'xy'],
  'light.guest_bedroom_floor_light': ['color_temp', 'hs', 'xy'],
  'light.living_room_recess_light': ['brightness'],
  'light.living_room_console_light': ['color_temp', 'hs', 'xy'],
  'light.living_room_tv_decoration_light': ['brightness'],
  'light.common_bath_recess_light': ['brightness'],
  'light.outdoor_flood_lights': ['color_temp', 'hs'],
  'light.outdoor_permanent_light': ['color_temp', 'hs'],
  'light.outdoor_fence_light': ['color_temp', 'hs'],
}

const kelvinRange = (id: string) =>
  modes[id]?.includes('color_temp') ? { min_color_temp_kelvin: id.startsWith('light.outdoor') ? 2000 : 2202, max_color_temp_kelvin: 6535 } : {}

// An evening: the kitchen and dining room lit, the TV on, the tree on in
// the loft, Tatan's night light, the office left on, and the eaves red.
const evening: Targets = {
  'light.smart_dimmer_switch_3_way': on(110),
  'light.christmas_tree_light': on(255, undefined, [255, 170, 80]),
  'light.tatan_bedroom_night_light': on(25, 2202),
  'light.office_recess_light': on(),
  'light.office_desk_light': on(),
  'light.guest_bedroom_guest_bedroom_idol_lights': on(),
  'light.living_room_living_room_chandelier': on(),
  'light.living_room_tv_decoration_light': on(200),
  'light.living_room_console_light': on(150, 2700),
  'light.tz3000_ckkbyyn6_ts0001_3': on(),
  'light.tz3000_ckkbyyn6_ts0001': on(),
  'light.outdoor_permanent_light': on(255, undefined, [255, 48, 64]),
  'light.outdoor_fence_light': on(200, 2700),
  'light.tz3000_ckkbyyn6_ts0001_4': on(),
  'light.loft_recess_light': on(),
}

const lights = rooms.flatMap((room) =>
  room.lights.map((light) => {
    const id = light.entity
    const target = evening[id]
    const supported = modes[id] ?? ['onoff']
    if (id === 'light.range_light') return entity(id, 'unavailable', { friendly_name: 'Range Light', supported_color_modes: ['onoff'] })
    return entity(id, target?.state ?? 'off', {
      friendly_name: `${room.name} ${light.name}`,
      supported_color_modes: supported,
      ...kelvinRange(id),
      ...(target?.state === 'on'
        ? { color_mode: supported[0] === 'onoff' ? 'onoff' : supported[0], ...(supported[0] === 'onoff' ? {} : { brightness: 255 }), ...target.attributes }
        : {}),
    })
  }),
)

/** A pretend scene: the states it sets, for the demo home to apply. */
const scene = (id: string, name: string, targets: Targets) => entity(id, at, { friendly_name: name, demo_states: targets })

const darkScenes = {
  living: allOff('living'),
  dining: allOff('dining'),
  kitchen: allOff('kitchen'),
  guest: allOff('guest'),
  loft: { ...allOff('loft'), 'light.christmas_tree_light': { state: 'on' } as Target },
  office: allOff('office'),
}
const bedtimeMaster: Targets = { ...allOff('master'), 'light.master_bedroom_night_stand': on(25, 2202) }
const bedtimeTatan: Targets = { 'light.smart_wi_fi_switch': off, 'light.tatan_bedroom_night_light': on(25, 2202) }
const outdoor = ['light.outdoor_permanent_light', 'light.outdoor_flood_lights', 'light.outdoor_fence_light', 'light.outdoor_decoration_light_2']

const scenes = [
  scene('scene.time_to_sleep_master', 'Time to sleep master', bedtimeMaster),
  scene('scene.time_to_play', 'Time to play', {
    'light.master_bedroom_recess_lights': off,
    'light.master_bedroom_left_light': on(200, undefined, [160, 80, 255]),
    'light.master_bedroom_right_light': on(200, undefined, [255, 60, 150]),
  }),
  scene('scene.master_bedroom_dark', 'Master Bedroom Dark', allOff('master')),
  scene('scene.bright_loft', 'Bright Loft', { 'light.smart_dimmer_switch_3_way': on(255), 'light.smart_switch_single_pole_3_way': on() }),
  scene('scene.dark_loft', 'Dark Loft', darkScenes.loft),
  scene('scene.tatan_reading', 'Tatan reading', { 'light.smart_wi_fi_switch': on(), 'light.tatan_bedroom_night_light': on(150, 2700) }),
  scene('scene.time_to_sleep_tatan', 'Time to sleep, Tatan', bedtimeTatan),
  scene('scene.tatans_bedroom_dark', 'Tatan’s bedroom dark', allOff('tatan')),
  scene('scene.bright_office', 'Bright Office', { 'light.office_recess_light': on(), 'light.office_desk_light': on(), 'light.office_floor_light': on() }),
  scene('scene.dark_office', 'Dark Office', darkScenes.office),
  scene('scene.movie_time', 'Movie Time', {
    'light.living_room_living_room_chandelier': off,
    'light.living_room_recess_light': off,
    'light.living_room_corridor_light': off,
    'light.living_room_tv_decoration_light': on(150),
    'light.living_room_console_light': on(50, 2202),
  }),
  scene('scene.living_room_dark', 'Living Room Dark', darkScenes.living),
  scene('scene.bright_dining', 'Bright Dining', { 'light.tz3000_ckkbyyn6_ts0001_3': on() }),
  scene('scene.dining_dark', 'Dining Dark', darkScenes.dining),
  scene('scene.bright_kitchen', 'Bright Kitchen', { 'light.tz3000_ckkbyyn6_ts0001': on(), 'light.tz3000_ckkbyyn6_ts0001_2': on() }),
  scene('scene.kitchen_dark', 'Kitchen Dark', darkScenes.kitchen),
  scene('scene.bright_guest_bedroom', 'Bright Guest Bedroom', { 'light.guest_bedroom_guest_bedroom_recess_light': on(), 'light.guest_bedroom_floor_light': on(255, 3000) }),
  scene('scene.guest_bedroom_dark', 'Guest Bedroom Dark', { ...darkScenes.guest, 'light.guest_bedroom_guest_bedroom_idol_lights': { state: 'on' } }),
  scene('scene.idol_lights_on', 'Idol Lights On', { 'light.guest_bedroom_guest_bedroom_idol_lights': { state: 'on' } }),
  scene('scene.idol_lights_off', 'Idol Lights Off', { 'light.guest_bedroom_guest_bedroom_idol_lights': off }),
  scene('scene.christmas_lights_on', 'Christmas Lights On', { 'switch.dual_smart_plug_2_outlet_1': { state: 'on' }, 'switch.dual_smart_plug_2_outlet_2': { state: 'on' } }),
  scene('scene.christmas_lights_off', 'Christmas Lights Off', { 'switch.dual_smart_plug_2_outlet_1': off, 'switch.dual_smart_plug_2_outlet_2': off }),
]

const script = (id: string, name: string, attributes: Record<string, unknown>) => entity(id, 'off', { friendly_name: name, ...attributes })

const scripts = [
  script('script.wind_down', 'Wind Down', {
    demo_states: { ...darkScenes.living, ...darkScenes.dining, ...darkScenes.kitchen, ...darkScenes.guest, ...darkScenes.loft, ...darkScenes.office, ...bedtimeMaster, ...bedtimeTatan },
  }),
  script('script.downstairs_lights_off_except_guest_idol', 'Downstairs Lights Off — Keep Guest Idol Light', {
    demo_states: { ...allOff('living', 'dining', 'kitchen', 'garage', 'guest', 'guest-bath'), 'light.guest_bedroom_guest_bedroom_idol_lights': { state: 'on' } },
  }),
  script('script.outdoor_lighting_control', 'Outdoor Lighting Control', {
    demo_states_by_variables: {
      '{"turn_on":true}': Object.fromEntries(outdoor.map((id) => [id, { state: 'on' }])),
      '{"turn_on":false}': Object.fromEntries(outdoor.map((id) => [id, off])),
    },
  }),
  script('script.away_mode', 'Away Mode', {
    demo_states: allOff('master', 'common-bath', 'loft', 'tatan', 'office', 'garage', 'guest', 'guest-bath', 'living', 'dining', 'kitchen'),
  }),
]

/** The next time the clock shows hours:minutes. */
function next(hours: number, minutes: number) {
  const when = new Date()
  when.setHours(hours, minutes, 0, 0)
  if (when.getTime() <= Date.now()) when.setDate(when.getDate() + 1)
  return when.toISOString()
}

const daytime = () => {
  const now = new Date()
  const minutes = now.getHours() * 60 + now.getMinutes()
  return minutes >= 7 * 60 + 41 && minutes < 16 * 60 + 52
}

/** A pretend home for /d/lights?demo: an evening, with snow. Its scenes and
 * scripts change the lights the way this home's do. */
export const lightsDemo = (): HassState[] => [
  ...lights,
  ...scenes,
  ...scripts,
  entity('switch.dual_smart_plug_2_outlet_1', 'on', { friendly_name: 'Outlet 1' }),
  entity('switch.dual_smart_plug_2_outlet_2', 'on', { friendly_name: 'Outlet 2' }),
  entity('binary_sensor.office_office_presence_sensor_occupancy', 'off', { friendly_name: 'Office Presence Sensor Occupancy', device_class: 'occupancy' }),
  entity('sun.sun', daytime() ? 'above_horizon' : 'below_horizon', { friendly_name: 'Sun', next_rising: next(7, 41), next_setting: next(16, 52) }),
  entity('weather.wardrobe_home', 'snowy', {
    friendly_name: 'Home',
    temperature: -2,
    temperature_unit: '°C',
    apparent_temperature: -7,
    humidity: 88,
    wind_speed: 14,
    wind_speed_unit: 'km/h',
  }),
]
