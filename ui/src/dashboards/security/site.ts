/**
 * The property as the Security dashboard draws it: the gate, the garage, the
 * house and the backyard, left to right, with every lock, door, window and
 * camera where it really is.
 *
 * The drawing is 1600 by 900 units, with the ground at GROUND. A point is
 * [x, y] in those units.
 */

export const VIEW = { x: 0, y: 110, w: 1600, h: 790 }
export const GROUND = 780

export const WEATHER = 'weather.wardrobe_home'
export const SUN = 'sun.sun'

export type Point = [number, number]

/** The house's outline: a two-storey body with a garage on its left and a
 * porch on its right. */
export const HOUSE = { left: 640, right: 1220, eaves: 440, peak: { x: 930, y: 300 }, floor: 610 }
export const GARAGE = { left: 360, right: 640, top: 610, door: { left: 392, right: 608, top: 660 } }
export const PORCH = { left: 1220, right: 1350, top: 640, door: { left: 1256, right: 1318, top: 672 } }
export const GATE = { left: 70, right: 290, top: 690 }
export const FENCE = { left: 1350, right: 1580, top: 726 }

export interface AlarmDef {
  entity: string
  name: string
}

/** Both alarm panels. The dashboard follows whichever is the more serious. */
export const alarms: AlarmDef[] = [
  { entity: 'alarm_control_panel.home_alarm', name: 'Home Alarm' },
  { entity: 'alarm_control_panel.alarmo', name: 'Alarmo' },
]

export type EntryKind = 'gate' | 'garage' | 'remotes' | 'door' | 'window'

export interface EntryDef {
  id: string
  entity: string
  kind: EntryKind
  name: string
  /** A shorter name, for the drawing's labels. */
  short: string
  /** Where its marker sits. */
  at: Point
  /** Sensors that report a fault with it, such as an obstruction. */
  fault?: string
  /** A window's frame, drawn open or shut. */
  frame?: { x: number; y: number; w: number; h: number }
}

export const entries: EntryDef[] = [
  { id: 'gate', entity: 'lock.entrance_gate', kind: 'gate', name: 'Entrance gate', short: 'Gate', at: [180, 650] },
  {
    id: 'garage',
    entity: 'cover.garage_garage_door_garage_door',
    kind: 'garage',
    name: 'Garage door',
    short: 'Garage',
    at: [500, 712],
    fault: 'binary_sensor.garage_garage_door_obstruction',
  },
  { id: 'remotes', entity: 'lock.garage_garage_door_lock', kind: 'remotes', name: 'Garage remotes', short: 'Remotes', at: [420, 632] },
  { id: 'backdoor', entity: 'binary_sensor.backyard_door_opening', kind: 'door', name: 'Backyard door', short: 'Back door', at: [1287, 726] },
  {
    id: 'lr-large-left',
    entity: 'binary_sensor.living_room_large_left_window_opening',
    kind: 'window',
    name: 'Living room, large left window',
    short: 'Window',
    at: [702, 690],
    frame: { x: 672, y: 646, w: 60, h: 88 },
  },
  {
    id: 'lr-large-right',
    entity: 'binary_sensor.living_room_large_right_window_opening',
    kind: 'window',
    name: 'Living room, large right window',
    short: 'Window',
    at: [776, 690],
    frame: { x: 746, y: 646, w: 60, h: 88 },
  },
  {
    id: 'lr-vanity-left',
    entity: 'binary_sensor.living_room_vanity_left_window_opening',
    kind: 'window',
    name: 'Living room, vanity left window',
    short: 'Window',
    at: [1002, 680],
    frame: { x: 984, y: 652, w: 36, h: 58 },
  },
  {
    id: 'lr-vanity-right',
    entity: 'binary_sensor.living_room_vanity_right_window_opening',
    kind: 'window',
    name: 'Living room, vanity right window',
    short: 'Window',
    at: [1050, 680],
    frame: { x: 1032, y: 652, w: 36, h: 58 },
  },
  {
    id: 'kitchen',
    entity: 'binary_sensor.kitchen_south_window_opening',
    kind: 'window',
    name: 'Kitchen window',
    short: 'Kitchen',
    at: [1150, 684],
    frame: { x: 1112, y: 648, w: 76, h: 72 },
  },
]

/** The front door has no contact sensor: its doorbell stands for it. */
export const FRONT_DOOR = { left: 870, right: 934, top: 664, bell: [950, 712] as Point }

export interface CameraDef {
  id: string
  name: string
  /** The camera whose snapshots the strip shows. */
  picture: string
  /** A faster or fuller picture for watching it large, when it has one. */
  live?: string
  /** On when the camera sees in the dark, by infrared. */
  dark?: string
  motion?: string
  /** An event entity for what it recognises, such as people and cars. */
  detection?: string
  mount: Point
  /** Where its view meets the ground: from, to. */
  cone: [Point, Point]
}

export const cameras: CameraDef[] = [
  {
    id: 'doorbell',
    name: 'Doorbell',
    picture: 'camera.front_door_snapshot',
    live: 'camera.entrance_doorbell_live_view',
    motion: 'binary_sensor.front_door_motion',
    detection: 'event.entrance_doorbell_motion',
    mount: FRONT_DOOR.bell,
    cone: [
      [850, 860],
      [1060, 860],
    ],
  },
  {
    id: 'entrance',
    name: 'Entrance',
    picture: 'camera.g5_bullet_high_resolution_channel',
    dark: 'binary_sensor.g5_bullet_is_dark',
    motion: 'binary_sensor.g5_bullet_motion',
    detection: 'event.entrance_entrance_smart_detection',
    mount: [372, 622],
    cone: [
      [30, 800],
      [330, 830],
    ],
  },
  {
    id: 'front-yard',
    name: 'Front yard',
    picture: 'camera.front_yard_high_resolution_channel',
    dark: 'binary_sensor.front_yard_is_dark',
    motion: 'binary_sensor.front_yard_motion',
    detection: 'event.front_yard_front_yard_smart_detection',
    mount: [652, 452],
    cone: [
      [420, 880],
      [860, 880],
    ],
  },
  {
    id: 'backyard',
    name: 'Backyard',
    picture: 'camera.backyard_high_resolution_channel',
    dark: 'binary_sensor.backyard_is_dark',
    motion: 'binary_sensor.backyard_motion',
    detection: 'event.backyard_backyard_smart_detection',
    mount: [1340, 652],
    cone: [
      [1380, 810],
      [1600, 790],
    ],
  },
]

export type HazardKind = 'leak' | 'smoke' | 'co'

export interface HazardDef {
  entity: string
  kind: HazardKind
  place: string
}

const leak = (entity: string, place: string): HazardDef => ({ entity, kind: 'leak', place })
const heard = (camera: string, place: string): HazardDef[] => [
  { entity: `binary_sensor.${camera}_smoke_alarm_detected`, kind: 'smoke', place },
  { entity: `binary_sensor.${camera}_co_alarm_detected`, kind: 'co', place },
]

/** Water on the floor, and smoke or CO alarms the cameras hear. */
export const hazards: HazardDef[] = [
  leak('binary_sensor.kitchen_water_leak_sensor', 'Kitchen'),
  leak('binary_sensor.laundry_room_water_leak_sensor', 'Laundry room'),
  leak('binary_sensor.guest_bathroom_water_leak_sensor', 'Guest bathroom'),
  leak('binary_sensor.master_bathroom_left_sink_sensor', 'Master bath, left sink'),
  leak('binary_sensor.master_bathroom_right_sink_sensor', 'Master bath, right sink'),
  leak('binary_sensor.aqara_water_leak_sensor_water_leak', 'Aqara sensor'),
  ...heard('living_room', 'Living room'),
  ...heard('entrance', 'Entrance'),
  ...heard('front_yard', 'Front yard'),
  ...heard('backyard', 'Backyard'),
]

export const people = ['person.prasenjit_purohit', 'person.srabanti_purohit', 'person.areen_purohit']

/** A ring of the doorbell changes either of these. */
export const doorbell = { event: 'event.entrance_doorbell_ding', sensor: 'binary_sensor.front_door_ding' }

/** What the activity list follows, besides the entries and alarms. */
export const activitySources = [
  doorbell.event,
  ...cameras.flatMap((camera) => (camera.detection ? [camera.detection] : [])),
  ...hazards.map((hazard) => hazard.entity),
]
