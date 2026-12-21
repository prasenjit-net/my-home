import type { HassState } from '../../home/types'

const at = '2026-12-21T05:15:00Z'
const entity = (entity_id: string, state: string, attributes: Record<string, unknown>): HassState => ({
  entity_id,
  state,
  attributes,
  last_changed: at,
  last_updated: at,
})

/** A pretend home for /d/climate?demo, shaped like this home's entities:
 * downstairs heating, upstairs at rest, the office heater off, and snow. */
export const climateDemo: HassState[] = [
  entity('climate.downstairs_thermostat_t6_pro_thermostat', 'heat', {
    friendly_name: 'Downstairs Thermostat Control',
    current_temperature: 19.5,
    temperature: 21.5,
    hvac_action: 'heating',
    hvac_modes: ['off', 'heat', 'cool'],
    min_temp: 7,
    max_temp: 35,
    temperature_unit: '°C',
  }),
  entity('climate.upstairs_thermostat_t6_pro_thermostat', 'heat', {
    friendly_name: 'Upstairs Thermostat Control',
    current_temperature: 20.5,
    temperature: 20,
    hvac_action: 'idle',
    hvac_modes: ['off', 'heat', 'cool'],
    min_temp: 7,
    max_temp: 35,
    temperature_unit: '°C',
  }),
  entity('climate.smart_space_heater', 'off', {
    friendly_name: 'Smart Space Heater',
    current_temperature: 18,
    temperature: null,
    hvac_action: 'off',
    hvac_modes: ['heat_cool', 'heat', 'off'],
    min_temp: 7,
    max_temp: 35,
    target_temp_step: 1,
    temperature_unit: '°C',
  }),
  entity('sensor.office_office_presence_sensor_temperature', '17.6', {
    friendly_name: 'Office Presence Sensor Temperature',
    device_class: 'temperature',
    unit_of_measurement: '°C',
  }),
  entity('sensor.office_office_presence_sensor_humidity', '47', { friendly_name: 'Office humidity', device_class: 'humidity', unit_of_measurement: '%' }),
  entity('sensor.living_room_downstairs_thermostat_cloud_outdoor_humidity', '88', {
    friendly_name: 'Outdoor humidity',
    device_class: 'humidity',
    unit_of_measurement: '%',
  }),
  entity('weather.wardrobe_home', 'snowy', {
    friendly_name: 'Home',
    temperature: -2,
    temperature_unit: '°C',
    wind_speed: 14,
    wind_speed_unit: 'km/h',
    supported_features: 3,
  }),
  entity('sun.sun', 'below_horizon', {
    friendly_name: 'Sun',
    elevation: -22,
    azimuth: 280,
    next_rising: '2026-12-21T15:17:00Z',
    next_setting: '2026-12-22T00:49:00Z',
  }),
]
