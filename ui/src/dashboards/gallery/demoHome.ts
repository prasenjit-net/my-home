import type { HassState } from '../../home/types'

const at = '2026-12-01T18:00:00Z'
const entity = (entity_id: string, state: string, attributes: Record<string, unknown>): HassState => ({
  entity_id,
  state,
  attributes,
  last_changed: at,
  last_updated: at,
})

/** A pretend home for the gallery, shaped like Home Assistant's states. */
export const demoHome: HassState[] = [
  entity('light.living_room_ceiling', 'on', { friendly_name: 'Ceiling', brightness: 191, color_temp_kelvin: 2700, supported_color_modes: ['color_temp'] }),
  entity('light.living_room_lamp', 'on', { friendly_name: 'Floor lamp', brightness: 120, rgb_color: [255, 96, 140], supported_color_modes: ['rgb'] }),
  entity('light.kitchen_island', 'off', { friendly_name: 'Kitchen island', supported_color_modes: ['brightness'] }),
  entity('light.hallway', 'off', { friendly_name: 'Hallway', supported_color_modes: ['onoff'] }),
  entity('light.porch', 'unavailable', { friendly_name: 'Porch' }),

  entity('switch.coffee_machine', 'on', { friendly_name: 'Coffee machine', device_class: 'outlet' }),
  entity('input_boolean.guest_mode', 'off', { friendly_name: 'Guest mode' }),
  entity('fan.bedroom', 'on', { friendly_name: 'Bedroom fan', percentage: 50, percentage_step: 25, supported_features: 1 }),

  entity('climate.living_room', 'heat', {
    friendly_name: 'Thermostat',
    current_temperature: 20.5,
    temperature: 21.5,
    hvac_action: 'heating',
    hvac_modes: ['off', 'heat', 'cool', 'heat_cool'],
    min_temp: 7,
    max_temp: 30,
    target_temp_step: 0.5,
  }),

  entity('cover.living_room_blinds', 'open', { friendly_name: 'Blinds', device_class: 'blind', current_position: 60, supported_features: 15 }),
  entity('cover.garage_door', 'closed', { friendly_name: 'Garage door', device_class: 'garage', supported_features: 3 }),

  entity('media_player.living_room_speaker', 'playing', {
    friendly_name: 'Living room',
    media_title: 'Clair de Lune',
    media_artist: 'Claude Debussy',
    app_name: 'Spotify',
    volume_level: 0.35,
    is_volume_muted: false,
    supported_features: 1 | 4 | 8 | 16 | 32 | 16384,
  }),

  entity('sensor.living_room_temperature', '20.5', { friendly_name: 'Temperature', device_class: 'temperature', unit_of_measurement: '°C' }),
  entity('sensor.living_room_humidity', '46', { friendly_name: 'Humidity', device_class: 'humidity', unit_of_measurement: '%' }),
  entity('sensor.living_room_co2', '1180', { friendly_name: 'CO₂', device_class: 'carbon_dioxide', unit_of_measurement: 'ppm' }),
  entity('sensor.house_power', '1240', { friendly_name: 'House power', device_class: 'power', unit_of_measurement: 'W' }),
  entity('binary_sensor.front_door', 'off', { friendly_name: 'Front door', device_class: 'door' }),
  entity('binary_sensor.back_door', 'on', { friendly_name: 'Back door', device_class: 'door' }),
  entity('binary_sensor.hallway_motion', 'on', { friendly_name: 'Hallway motion', device_class: 'motion' }),

  entity('scene.movie_night', at, { friendly_name: 'Movie night' }),
  entity('scene.good_morning', at, { friendly_name: 'Good morning' }),
  entity('scene.all_off', 'unknown', { friendly_name: 'Everything off' }),

  entity('lock.front_gate', 'locked', { friendly_name: 'Front gate' }),
  entity('alarm_control_panel.home', 'armed_home', { friendly_name: 'Alarm' }),
  entity('vacuum.downstairs', 'cleaning', { friendly_name: 'Robot vacuum' }),
  entity('binary_sensor.kitchen_leak', 'off', { friendly_name: 'Kitchen leak', device_class: 'moisture' }),
  entity('binary_sensor.laundry_leak', 'off', { friendly_name: 'Laundry leak', device_class: 'moisture' }),
  entity('binary_sensor.bathroom_leak', 'unavailable', { friendly_name: 'Bathroom leak', device_class: 'moisture' }),
  entity('sensor.solar_power', '3150', { friendly_name: 'Solar', device_class: 'power', unit_of_measurement: 'W' }),
  entity('camera.porch', 'recording', {
    friendly_name: 'Porch',
    // A drawn stand-in for a snapshot: the demo has no cameras.
    entity_picture:
      'data:image/svg+xml,' +
      encodeURIComponent(
        '<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 160 90"><defs><linearGradient id="s" x2="0" y2="1"><stop offset="0" stop-color="#1e3a5f"/><stop offset="1" stop-color="#0b1220"/></linearGradient></defs><rect width="160" height="90" fill="url(#s)"/><rect y="62" width="160" height="28" fill="#14532d"/><path d="M58 62V40l22-16 22 16v22Z" fill="#334155"/><rect x="74" y="46" width="12" height="16" fill="#fbbf24"/></svg>',
      ),
  }),

  entity('weather.home', 'partlycloudy', { friendly_name: 'Home', temperature: 14 }),
  entity('person.alex', 'home', { friendly_name: 'Alex Rivera' }),
  entity('person.sam', 'not_home', { friendly_name: 'Sam Chen' }),
]
