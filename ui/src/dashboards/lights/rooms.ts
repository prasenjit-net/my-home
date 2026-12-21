/**
 * The house as the Lights dashboard draws it: each room, where it sits in
 * the drawing, and the lights in it, by entity ID. Rooms are listed by hand,
 * not read from Home Assistant's areas, so a light without an area (the
 * master bedroom's recess lights) still has a room, and duplicates (the WiZ
 * bulbs, the office's light group) are left out.
 *
 * The drawing is 1600 by 900 units, with the ground at GROUND. A room's box
 * is its inside: x and y are its top left corner, at the ceiling.
 */

export const VIEW = { width: 1600, height: 900 }
export const GROUND = 780

export type Floor = 'upstairs' | 'downstairs' | 'outside'

/** How a light is drawn, and how its light falls. */
export type Fixture =
  | 'recess' // ceiling downlights, in a row
  | 'pendant' // hanging over a table or an island
  | 'chandelier'
  | 'fan' // a ceiling fan's light
  | 'lamp' // a floor lamp
  | 'table' // a bedside or console lamp
  | 'desk'
  | 'strip' // behind the TV
  | 'night' // a low night light
  | 'tree' // a Christmas tree's string
  | 'idol' // the shrine's lights
  | 'wall' // a wall light, inside or out
  | 'eaves' // a string along the roof
  | 'flood'
  | 'fence'
  | 'post' // a lamp post
  | 'garland' // decoration string on a shrub

export type Furniture =
  | 'master'
  | 'bath'
  | 'loft'
  | 'kid'
  | 'office'
  | 'guest'
  | 'living'
  | 'dining'
  | 'kitchen'
  | 'garage'
  | 'yard'

export interface LightDef {
  entity: string
  name: string
  fixture: Fixture
  /** Where the fixture is, as fractions of the room's box (or, outside, in
   * drawing units). */
  at: [number, number]
}

export interface SceneDef {
  entity: string
  name: string
  /** What the scene does to the room's lights, roughly: shown on its chip. */
  look: 'bright' | 'dark' | 'night' | 'cosy' | 'show'
}

export interface RoomDef {
  id: string
  name: string
  /** A shorter name, for a narrow room's label on the drawing. */
  short?: string
  floor: Floor
  /** The room's inside, in drawing units. Outside has none. */
  box?: { x: number; y: number; w: number; h: number }
  furniture: Furniture
  lights: LightDef[]
  scenes: SceneDef[]
}

// Ground floor: 560 to 780. Upstairs: 320 to 548. The garage, single storey,
// on the left.
const DOWN = { y: 560, h: 220 }
const UP = { y: 320, h: 228 }

export const HOUSE = { left: 400, right: 1400, garageLeft: 120, eaves: UP.y, peak: { x: 900, y: 112 } }

export const rooms: RoomDef[] = [
  {
    id: 'master',
    name: 'Master Bedroom',
    floor: 'upstairs',
    box: { x: 400, ...UP, w: 276 },
    furniture: 'master',
    lights: [
      { entity: 'light.master_bedroom_recess_lights', name: 'Recess lights', fixture: 'recess', at: [0.5, 0] },
      { entity: 'light.master_bedroom_master_bedroom_fan', name: 'Ceiling fan', fixture: 'fan', at: [0.55, 0.14] },
      { entity: 'light.master_bedroom_left_light', name: 'Left light', fixture: 'table', at: [0.2, 0.62] },
      { entity: 'light.master_bedroom_right_light', name: 'Right light', fixture: 'table', at: [0.86, 0.62] },
      { entity: 'light.master_bedroom_night_stand', name: 'Night stand', fixture: 'night', at: [0.06, 0.81] },
    ],
    scenes: [
      { entity: 'scene.time_to_sleep_master', name: 'Bedtime', look: 'night' },
      { entity: 'scene.time_to_play', name: 'Play', look: 'show' },
      { entity: 'scene.master_bedroom_dark', name: 'Dark', look: 'dark' },
    ],
  },
  {
    id: 'common-bath',
    name: 'Common Bath',
    short: 'Bath',
    floor: 'upstairs',
    box: { x: 682, ...UP, w: 90 },
    furniture: 'bath',
    lights: [{ entity: 'light.common_bath_recess_light', name: 'Recess light', fixture: 'recess', at: [0.5, 0] }],
    scenes: [],
  },
  {
    id: 'loft',
    name: 'Loft',
    floor: 'upstairs',
    box: { x: 778, ...UP, w: 244 },
    furniture: 'loft',
    lights: [
      { entity: 'light.smart_dimmer_switch_3_way', name: 'Recess lights', fixture: 'recess', at: [0.45, 0] },
      { entity: 'light.smart_switch_single_pole_3_way', name: 'Corridor light', fixture: 'wall', at: [0.06, 0.32] },
      { entity: 'light.loft_stair_light', name: 'Stair light', fixture: 'wall', at: [0.88, 0.5] },
      { entity: 'light.christmas_tree_light', name: 'Christmas tree', fixture: 'tree', at: [0.62, 1] },
    ],
    scenes: [
      { entity: 'scene.bright_loft', name: 'Bright', look: 'bright' },
      { entity: 'scene.dark_loft', name: 'Dark', look: 'dark' },
    ],
  },
  {
    id: 'tatan',
    name: 'Tatan’s Bedroom',
    floor: 'upstairs',
    box: { x: 1028, ...UP, w: 170 },
    furniture: 'kid',
    lights: [
      { entity: 'light.smart_wi_fi_switch', name: 'Recess light', fixture: 'recess', at: [0.5, 0] },
      { entity: 'light.tatan_bedroom_night_light', name: 'Night light', fixture: 'night', at: [0.86, 0.84] },
    ],
    scenes: [
      { entity: 'scene.tatan_reading', name: 'Reading', look: 'cosy' },
      { entity: 'scene.time_to_sleep_tatan', name: 'Bedtime', look: 'night' },
      { entity: 'scene.tatans_bedroom_dark', name: 'Dark', look: 'dark' },
    ],
  },
  {
    id: 'office',
    name: 'Office',
    floor: 'upstairs',
    box: { x: 1204, ...UP, w: 196 },
    furniture: 'office',
    lights: [
      { entity: 'light.office_recess_light', name: 'Recess light', fixture: 'recess', at: [0.5, 0] },
      { entity: 'light.office_desk_light', name: 'Desk light', fixture: 'desk', at: [0.36, 0.6] },
      { entity: 'light.office_floor_light', name: 'Floor light', fixture: 'lamp', at: [0.88, 0.36] },
    ],
    scenes: [
      { entity: 'scene.bright_office', name: 'Bright', look: 'bright' },
      { entity: 'scene.dark_office', name: 'Dark', look: 'dark' },
    ],
  },
  {
    id: 'garage',
    name: 'Garage',
    floor: 'downstairs',
    box: { x: 126, y: 588, w: 268, h: 192 },
    furniture: 'garage',
    lights: [{ entity: 'light.garage_garage_door_garage_light', name: 'Garage light', fixture: 'recess', at: [0.5, 0] }],
    scenes: [],
  },
  {
    id: 'guest',
    name: 'Guest Bedroom',
    floor: 'downstairs',
    box: { x: 400, ...DOWN, w: 206 },
    furniture: 'guest',
    lights: [
      { entity: 'light.guest_bedroom_guest_bedroom_recess_light', name: 'Recess light', fixture: 'recess', at: [0.5, 0] },
      { entity: 'light.guest_bedroom_floor_light', name: 'Floor light', fixture: 'lamp', at: [0.1, 0.36] },
      { entity: 'light.guest_bedroom_guest_bedroom_idol_lights', name: 'Idol lights', fixture: 'idol', at: [0.86, 0.56] },
    ],
    scenes: [
      { entity: 'scene.bright_guest_bedroom', name: 'Bright', look: 'bright' },
      { entity: 'scene.guest_bedroom_dark', name: 'Dark', look: 'dark' },
      { entity: 'scene.idol_lights_on', name: 'Idol on', look: 'cosy' },
      { entity: 'scene.idol_lights_off', name: 'Idol off', look: 'dark' },
    ],
  },
  {
    id: 'guest-bath',
    name: 'Guest Bath',
    short: 'Bath',
    floor: 'downstairs',
    box: { x: 612, ...DOWN, w: 84 },
    furniture: 'bath',
    lights: [{ entity: 'light.guest_bathroom_guest_bathroom_bath_light', name: 'Bath light', fixture: 'wall', at: [0.5, 0.22] }],
    scenes: [],
  },
  {
    id: 'living',
    name: 'Living Room',
    floor: 'downstairs',
    box: { x: 702, ...DOWN, w: 312 },
    furniture: 'living',
    lights: [
      { entity: 'light.living_room_recess_light', name: 'Recess lights', fixture: 'recess', at: [0.5, 0] },
      { entity: 'light.living_room_living_room_chandelier', name: 'Chandelier', fixture: 'chandelier', at: [0.5, 0.2] },
      { entity: 'light.living_room_console_light', name: 'Console light', fixture: 'table', at: [0.915, 0.58] },
      { entity: 'light.living_room_corridor_light', name: 'Corridor light', fixture: 'wall', at: [0.05, 0.3] },
      { entity: 'light.living_room_tv_decoration_light', name: 'TV light', fixture: 'strip', at: [0.32, 0.52] },
    ],
    scenes: [
      { entity: 'scene.movie_time', name: 'Movie time', look: 'show' },
      { entity: 'scene.living_room_dark', name: 'Dark', look: 'dark' },
    ],
  },
  {
    id: 'dining',
    name: 'Dining',
    floor: 'downstairs',
    box: { x: 1020, ...DOWN, w: 150 },
    furniture: 'dining',
    lights: [{ entity: 'light.tz3000_ckkbyyn6_ts0001_3', name: 'Recess lights', fixture: 'recess', at: [0.5, 0] }],
    scenes: [
      { entity: 'scene.bright_dining', name: 'Bright', look: 'bright' },
      { entity: 'scene.dining_dark', name: 'Dark', look: 'dark' },
    ],
  },
  {
    id: 'kitchen',
    name: 'Kitchen',
    floor: 'downstairs',
    box: { x: 1176, ...DOWN, w: 224 },
    furniture: 'kitchen',
    lights: [
      { entity: 'light.tz3000_ckkbyyn6_ts0001_2', name: 'Recess lights', fixture: 'recess', at: [0.5, 0] },
      { entity: 'light.tz3000_ckkbyyn6_ts0001', name: 'Pendants', fixture: 'pendant', at: [0.42, 0.3] },
      { entity: 'light.range_light', name: 'Range light', fixture: 'wall', at: [0.86, 0.38] },
    ],
    scenes: [
      { entity: 'scene.bright_kitchen', name: 'Bright', look: 'bright' },
      { entity: 'scene.kitchen_dark', name: 'Dark', look: 'dark' },
    ],
  },
  {
    id: 'outside',
    name: 'Outside',
    floor: 'outside',
    furniture: 'yard',
    // Outside, at is in drawing units.
    lights: [
      { entity: 'light.outdoor_permanent_light', name: 'Eaves lights', fixture: 'eaves', at: [0, 0] },
      { entity: 'light.outdoor_flood_lights', name: 'Flood lights', fixture: 'flood', at: [0, 0] },
      { entity: 'light.outdoor_fence_light', name: 'Fence lights', fixture: 'fence', at: [0, 0] },
      { entity: 'light.outdoor_decoration_light_2', name: 'Decoration lights', fixture: 'garland', at: [1520, 700] },
      { entity: 'light.tz3000_ckkbyyn6_ts0001_4', name: 'Front yard light', fixture: 'post', at: [62, GROUND] },
      { entity: 'light.loft_recess_light', name: 'Backyard wall light', fixture: 'wall', at: [1408, 600] },
    ],
    scenes: [],
  },
]

export const allLights = rooms.flatMap((room) => room.lights.map((light) => light.entity))

export const floors: { id: Floor; name: string }[] = [
  { id: 'upstairs', name: 'Upstairs' },
  { id: 'downstairs', name: 'Downstairs' },
  { id: 'outside', name: 'Outside' },
]

/** The part of the drawing each floor zooms to, on a phone. */
export const floorViews: Record<Floor | 'all', { x: number; y: number; w: number; h: number }> = {
  all: { x: 0, y: 90, w: VIEW.width, h: 810 },
  // Each floor's width, with the whole house's height: the house stays in
  // frame, standing on the ground, and the floor's rooms are brought up.
  upstairs: { x: 380, y: 96, w: 1040, h: 724 },
  downstairs: { x: 96, y: 96, w: 1328, h: 724 },
  outside: { x: 0, y: 90, w: VIEW.width, h: 810 },
}

/** Who is in the office, from its presence sensor: lights left on in an
 * empty room are pointed out. */
export const OFFICE_PRESENCE = 'binary_sensor.office_office_presence_sensor_occupancy'
export const WEATHER = 'weather.wardrobe_home'
export const SUN = 'sun.sun'
