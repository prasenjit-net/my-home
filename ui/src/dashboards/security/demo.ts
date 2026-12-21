import type { HassState } from '../../home/types'
import { alarms, cameras, doorbell, entries, hazards, people } from './site'

const at = new Date().toISOString()
const entity = (entity_id: string, state: string, attributes: Record<string, unknown> = {}): HassState => ({
  entity_id,
  state,
  attributes,
  last_changed: at,
  last_updated: at,
})

/** A drawn stand-in for a camera's snapshot. */
function snapshot(kind: string) {
  const extras: Record<string, string> = {
    entrance: '<rect x="20" y="52" width="70" height="20" fill="#475569"/><path d="M20 52h70M28 52v20M38 52v20M48 52v20M58 52v20M68 52v20M78 52v20" stroke="#94a3b8" stroke-width="2"/><rect x="0" y="72" width="160" height="18" fill="#57534e"/>',
    'front-yard': '<rect y="64" width="160" height="26" fill="#3f6212"/><rect y="80" width="160" height="10" fill="#57534e"/><circle cx="130" cy="44" r="16" fill="#166534"/><rect x="127" y="56" width="6" height="12" fill="#422006"/>',
    backyard: '<rect y="62" width="160" height="28" fill="#3f6212"/><path d="M0 50h160M0 60h160" stroke="#a8a29e" stroke-width="3"/><path d="M6 46v18M26 46v18M46 46v18M66 46v18M86 46v18M106 46v18M126 46v18M146 46v18" stroke="#a8a29e" stroke-width="5"/>',
    doorbell: '<rect y="66" width="160" height="24" fill="#57534e"/><path d="M70 66v-26a10 10 0 0 1 20 0v26Z" fill="#1e293b"/><circle cx="80" cy="30" r="8" fill="#1e293b"/>',
  }
  return (
    'data:image/svg+xml,' +
    encodeURIComponent(
      `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 160 90"><defs><linearGradient id="s" x2="0" y2="1"><stop offset="0" stop-color="#1e3a5f"/><stop offset="1" stop-color="#64748b"/></linearGradient></defs><rect width="160" height="90" fill="url(#s)"/>${extras[kind] ?? ''}</svg>`,
    )
  )
}

/** The states a preview can show, with ?state=: */
type Scenario = 'secure' | 'open' | 'home' | 'night' | 'away' | 'arming' | 'pending' | 'triggered' | 'leak'

const alarmState: Record<Scenario, string> = {
  secure: 'disarmed',
  open: 'disarmed',
  home: 'armed_home',
  night: 'armed_night',
  away: 'armed_away',
  arming: 'arming',
  pending: 'pending',
  triggered: 'triggered',
  leak: 'disarmed',
}

/** The next time the clock shows hours:minutes. */
function next(hours: number, minutes: number) {
  const when = new Date()
  when.setHours(hours, minutes, 0, 0)
  if (when.getTime() <= Date.now()) when.setDate(when.getDate() + 1)
  return when.toISOString()
}

/**
 * A pretend home for /d/security?demo. Add &state= one of secure (the
 * default), open, home, night, away, arming, pending, triggered or leak;
 * &ring to ring the doorbell; and &time=HH:MM for the time of day.
 */
export function securityDemo(): HassState[] {
  const search = new URLSearchParams(window.location.search)
  const asked = search.get('state') as Scenario | null
  const scenario: Scenario = asked && asked in alarmState ? asked : 'secure'
  const away = scenario === 'away'

  const open = new Set<string>()
  if (scenario === 'open') open.add('gate').add('kitchen').add('remotes')
  if (scenario === 'night') open.add('lr-vanity-right')
  if (scenario === 'triggered' || scenario === 'pending') open.add('backdoor')

  const entryStates = entries.map((def) => {
    const isOpen = open.has(def.id)
    switch (def.kind) {
      case 'gate':
      case 'remotes':
        return entity(def.entity, isOpen ? 'unlocked' : 'locked', { friendly_name: def.name })
      case 'garage':
        return entity(def.entity, isOpen ? 'open' : 'closed', { friendly_name: def.name, device_class: 'garage' })
      default:
        return entity(def.entity, isOpen ? 'on' : 'off', { friendly_name: def.name, device_class: 'opening' })
    }
  })

  const minutesAgo = (minutes: number) => new Date(Date.now() - minutes * 60000).toISOString()
  const cameraStates = cameras.flatMap((camera) => [
    entity(camera.picture, 'recording', { friendly_name: camera.name, entity_picture: snapshot(camera.id) }),
    ...(camera.live ? [entity(camera.live, 'idle', { friendly_name: `${camera.name} live`, entity_picture: snapshot(camera.id) })] : []),
    ...(camera.dark ? [entity(camera.dark, 'off')] : []),
    ...(camera.motion ? [entity(camera.motion, 'off', { device_class: 'motion' })] : []),
  ])
  // The entrance saw someone a moment ago; the activity tells the rest.
  const detections: Record<string, { state: string; event_type: string; demo_activity: unknown[] }> = {
    'event.entrance_entrance_smart_detection': {
      state: minutesAgo(1),
      event_type: 'person',
      demo_activity: [
        { minutes: 1, event_type: 'person' },
        { minutes: 95, event_type: 'vehicle' },
        { minutes: 260, event_type: 'person' },
      ],
    },
    'event.front_yard_front_yard_smart_detection': {
      state: minutesAgo(48),
      event_type: 'vehicle',
      demo_activity: [
        { minutes: 48, event_type: 'vehicle' },
        { minutes: 190, event_type: 'animal' },
      ],
    },
    'event.backyard_backyard_smart_detection': { state: minutesAgo(400), event_type: 'animal', demo_activity: [{ minutes: 400, event_type: 'animal' }] },
    'event.entrance_doorbell_motion': { state: minutesAgo(130), event_type: 'motion', demo_activity: [] },
  }

  const alarm = alarmState[scenario]
  const alarmActivity = (state: string) =>
    state === 'disarmed'
      ? [
          { minutes: 600, state: 'armed_night' },
          { minutes: 420, state: 'disarmed' },
        ]
      : [{ minutes: 2, state }]
  // Clear by day, a clear night after dark, at the preview's time.
  const [hours] = (search.get('time') ?? `${new Date().getHours()}:00`).split(':').map(Number)
  const daylight = hours >= 7 && hours < 17
  return [
    ...alarms.map((def, index) =>
      entity(def.entity, index === 0 ? alarm : alarm === 'triggered' || alarm === 'pending' ? 'disarmed' : alarm, {
        friendly_name: def.name,
        demo_activity: alarmActivity(index === 0 ? alarm : alarm === 'triggered' || alarm === 'pending' ? 'disarmed' : alarm),
      }),
    ),
    ...entryStates.map((state) => {
      const activity: Record<string, unknown[]> = {
        'lock.entrance_gate': [
          { minutes: 70, state: 'unlocked' },
          { minutes: 66, state: 'locked' },
        ],
        'cover.garage_garage_door_garage_door': [
          { minutes: 125, state: 'open' },
          { minutes: 121, state: 'closed' },
        ],
        'binary_sensor.kitchen_south_window_opening': scenario === 'open' ? [{ minutes: 35, state: 'on' }] : [],
        'binary_sensor.backyard_door_opening': open.has('backdoor') ? [{ minutes: 1, state: 'on' }] : [],
      }
      return { ...state, attributes: { ...state.attributes, demo_activity: activity[state.entity_id] ?? [] } }
    }),
    entity('binary_sensor.garage_garage_door_obstruction', 'off', { device_class: 'problem' }),
    ...hazards.map((def) => entity(def.entity, scenario === 'leak' && def.entity === 'binary_sensor.laundry_room_water_leak_sensor' ? 'on' : 'off', { friendly_name: def.place })),
    ...people.map((id, index) => {
      const name = ['Prasenjit', 'Srabanti', 'Areen'][index]
      return entity(id, away || (scenario === 'secure' && index === 0) ? 'not_home' : 'home', { friendly_name: `${name} Purohit` })
    }),
    ...cameraStates,
    ...Object.entries(detections).map(([id, detection]) => entity(id, detection.state, { event_type: detection.event_type, demo_activity: detection.demo_activity })),
    entity(doorbell.event, minutesAgo(310), { event_type: 'ding', demo_activity: [{ minutes: 310, event_type: 'ding' }] }),
    entity(doorbell.sensor, 'off'),
    entity('sun.sun', daylight ? 'above_horizon' : 'below_horizon', { friendly_name: 'Sun', next_rising: next(7, 18), next_setting: next(16, 49) }),
    entity('weather.wardrobe_home', daylight ? 'sunny' : 'clear-night', {
      friendly_name: 'Home',
      temperature: 41,
      temperature_unit: '°F',
      apparent_temperature: 36,
      humidity: 70,
      wind_speed: 6,
      wind_speed_unit: 'mph',
    }),
  ]
}
