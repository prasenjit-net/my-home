import type { ForecastEntry } from './media'
import { kelvinToRgb } from './tiles/color'
import type { HomeStore } from './store'
import type { HassState, ServiceData } from './types'

/** Roughly how long Home Assistant takes to report a change. */
const LATENCY_MS = 350

const asIds = (value: ServiceData['entity_id']) => (Array.isArray(value) ? value : value.split(',')).map((id) => id.trim())
const num = (value: unknown, fallback: number) => (typeof value === 'number' && Number.isFinite(value) ? value : fallback)

/**
 * Runs a page against a pretend home instead of Home Assistant, for the
 * gallery and for designing dashboards away from home. Service calls change
 * the pretend entities the way Home Assistant would, after a short delay.
 */
export function startDemo(store: HomeStore, states: HassState[]) {
  const timers = new Set<ReturnType<typeof setTimeout>>()
  const now = () => new Date().toISOString()
  const stamp = (state: HassState): HassState => ({ ...state, last_changed: now(), last_updated: now() })

  store.applySnapshot({
    build: 'demo',
    status: { configured: true, connected: true, synced: true, entities: states.length },
    states: states.map(stamp),
  })

  // A day of made-up readings for trend lines: a slow wave plus noise, the
  // same each time for the same entity.
  store.demoHistory = (id, hours) => {
    const current = Number(store.getEntity(id)?.state)
    if (!Number.isFinite(current)) return []
    let seed = [...id].reduce((sum, char) => sum + char.charCodeAt(0), 0)
    const random = () => ((seed = (seed * 16807) % 2147483647) / 2147483647)
    const end = Date.now()
    const steps = 96
    return Array.from({ length: steps }, (_, index): [number, number] => {
      const at = end - hours * 3600000 + (index / steps) * hours * 3600000
      const wave = Math.sin((index / steps) * Math.PI * 2 + seed) * 0.25
      return [at, Math.max(0, current * (1 + wave + (random() - 0.5) * 0.15))]
    })
  }

  // A forecast around the weather entity's temperature: a daily swing, the
  // same each time.
  // Activity from each entity's demo_activity attribute: a list of
  // { minutes (ago), state, event_type }.
  store.demoActivity = (ids, hours) => {
    const end = Date.now()
    return ids
      .flatMap((id) => {
        const made = store.getEntity(id)?.attributes.demo_activity
        if (!Array.isArray(made)) return []
        return made.flatMap((entry: { minutes?: unknown; state?: unknown; event_type?: unknown }) => {
          const minutes = num(entry.minutes, -1)
          if (minutes < 0 || minutes > hours * 60) return []
          const at = new Date(end - minutes * 60000).toISOString()
          return [{ entity_id: id, state: typeof entry.state === 'string' ? entry.state : at, at, ...(typeof entry.event_type === 'string' ? { event_type: entry.event_type } : {}) }]
        })
      })
      .sort((a, b) => b.at.localeCompare(a.at))
  }

  store.demoForecast = (id, kind) => {
    const weather = store.getEntity(id)
    const base = num(weather?.attributes.temperature, 8)
    const condition = weather?.state ?? 'cloudy'
    const conditions = [condition, condition, 'cloudy', 'partlycloudy', 'sunny', 'partlycloudy', condition]
    const start = new Date()
    if (kind === 'hourly') {
      start.setMinutes(0, 0, 0)
      return Array.from({ length: 24 }, (_, index): ForecastEntry => {
        const at = new Date(start.getTime() + (index + 1) * 3600000)
        const swing = -Math.cos(((at.getHours() - 3) / 24) * Math.PI * 2) * 3
        return {
          datetime: at.toISOString(),
          condition: index < 6 ? condition : conditions[Math.floor(index / 4) % conditions.length],
          temperature: Math.round((base + swing) * 10) / 10,
          apparent_temperature: Math.round((base + swing - 2.5) * 10) / 10,
          precipitation_probability: /rain|snow|pouring|lightning|hail/.test(condition) ? 70 - index * 2 : 5,
          humidity: 80,
        }
      })
    }
    start.setHours(12, 0, 0, 0)
    return Array.from({ length: 7 }, (_, index): ForecastEntry => ({
      datetime: new Date(start.getTime() + index * 86400000).toISOString(),
      condition: conditions[index % conditions.length],
      temperature: base + 4 - (index % 3),
      templow: base - 5 + (index % 2),
    }))
  }

  // Power readings drift, so live tiles and trend lines move.
  const drift = setInterval(() => {
    for (const state of states) {
      if (state.attributes.device_class !== 'power') continue
      const current = Number(store.getEntity(state.entity_id)?.state)
      if (!Number.isFinite(current)) continue
      const next = Math.max(0, current * (1 + (Math.random() - 0.5) * 0.12))
      const updated = now()
      store.applyChange({
        entity_id: state.entity_id,
        state: { ...store.getEntity(state.entity_id)!, state: next.toFixed(0), last_updated: updated, last_changed: updated },
      })
    }
  }, 5000)

  store.serviceHandler = async (domain, service, data) => {
    const { entity_id: target, ...fields } = data
    const changes = asIds(target).flatMap((id) => {
      const current = store.getEntity(id)
      if (!current) {
        throw new Error(`The demo home has no ${id}.`)
      }
      return [simulate(domain, service, fields, current), ...effects(domain, service, fields, current, (other) => store.getEntity(other))]
    })
    const timer = setTimeout(() => {
      timers.delete(timer)
      for (const next of changes) {
        if (next) {
          const updated = now()
          store.applyChange({ entity_id: next.entity_id, state: { ...next, last_updated: updated, last_changed: updated } })
        }
      }
    }, LATENCY_MS)
    timers.add(timer)
  }

  return () => {
    clearInterval(drift)
    store.serviceHandler = undefined
    store.demoHistory = undefined
    store.demoForecast = undefined
    store.demoActivity = undefined
    for (const timer of timers) {
      clearTimeout(timer)
    }
  }
}

function simulate(domain: string, service: string, fields: Record<string, unknown>, current: HassState): HassState | null {
  const attributes = { ...current.attributes }
  const next = (state: string) => ({ ...current, state, attributes })
  const on = current.state === 'on'

  switch (`${domain}.${service}`) {
    case 'light.turn_on':
      if ('brightness_pct' in fields) attributes.brightness = Math.round((num(fields.brightness_pct, 100) / 100) * 255)
      if ('brightness' in fields) attributes.brightness = num(fields.brightness, 255)
      if ('rgb_color' in fields) attributes.rgb_color = fields.rgb_color
      if ('color_temp_kelvin' in fields) {
        attributes.color_temp_kelvin = fields.color_temp_kelvin
        // Home Assistant reports a white light's colour too.
        attributes.rgb_color = kelvinToRgb(num(fields.color_temp_kelvin, 2700))
      }
      attributes.brightness ??= 255
      return next('on')
    case 'light.turn_off':
      return next('off')
    case 'light.toggle':
      return on ? next('off') : (simulate('light', 'turn_on', {}, current) as HassState)
    case 'switch.turn_on':
    case 'input_boolean.turn_on':
    case 'fan.turn_on':
      if ('percentage' in fields) attributes.percentage = num(fields.percentage, 50)
      return next('on')
    case 'switch.turn_off':
    case 'input_boolean.turn_off':
    case 'fan.turn_off':
      return next('off')
    case 'switch.toggle':
    case 'input_boolean.toggle':
    case 'fan.toggle':
      return next(on ? 'off' : 'on')
    case 'fan.set_percentage': {
      const percentage = num(fields.percentage, 0)
      attributes.percentage = percentage
      return next(percentage > 0 ? 'on' : 'off')
    }
    case 'cover.open_cover':
      attributes.current_position = 100
      return next('open')
    case 'cover.close_cover':
      attributes.current_position = 0
      return next('closed')
    case 'cover.stop_cover':
      return next(num(attributes.current_position, 0) > 0 ? 'open' : 'closed')
    case 'cover.set_cover_position': {
      const position = num(fields.position, 0)
      attributes.current_position = position
      return next(position > 0 ? 'open' : 'closed')
    }
    case 'climate.set_temperature': {
      if ('temperature' in fields) attributes.temperature = num(fields.temperature, num(attributes.temperature, 20))
      const mode = typeof fields.hvac_mode === 'string' ? fields.hvac_mode : current.state
      attributes.hvac_action = climateAction(mode, attributes)
      return next(mode)
    }
    case 'climate.set_hvac_mode': {
      const mode = String(fields.hvac_mode)
      // A thermostat turned on from off picks up a setpoint.
      if (mode !== 'off' && typeof attributes.temperature !== 'number' && attributes.target_temp_low === undefined) {
        attributes.temperature = Math.round(num(attributes.current_temperature, 20))
      }
      attributes.hvac_action = climateAction(mode, attributes)
      return next(mode)
    }
    case 'media_player.media_play_pause':
      return next(current.state === 'playing' ? 'paused' : 'playing')
    case 'media_player.media_play':
      return next('playing')
    case 'media_player.media_pause':
      return next('paused')
    case 'media_player.media_next_track':
    case 'media_player.media_previous_track':
      return next(current.state)
    case 'media_player.volume_set':
      attributes.volume_level = num(fields.volume_level, 0.5)
      return next(current.state)
    case 'media_player.volume_mute':
      attributes.is_volume_muted = Boolean(fields.is_volume_muted)
      return next(current.state)
    case 'scene.turn_on':
      return { ...current, state: new Date().toISOString() }
    case 'script.turn_on':
    case 'script.turn_off':
      // A pretend script finishes at once.
      return next('off')
    default:
      throw new Error(`The demo home does not simulate ${domain}.${service}.`)
  }
}

/**
 * What a pretend scene or script does to other entities. Give it a
 * demo_states attribute: entity IDs to the state and attributes they take.
 * A script run with variables takes demo_states_by_variables instead, keyed
 * by the variables as JSON, such as {"turn_on":false}.
 */
function effects(
  domain: string,
  service: string,
  fields: Record<string, unknown>,
  current: HassState,
  find: (id: string) => HassState | undefined,
): HassState[] {
  if (`${domain}.${service}` !== 'scene.turn_on' && `${domain}.${service}` !== 'script.turn_on') return []
  type Targets = Record<string, { state?: string; attributes?: Record<string, unknown> }>
  const byVariables = current.attributes.demo_states_by_variables as Record<string, Targets> | undefined
  const targets = (fields.variables !== undefined && byVariables ? byVariables[JSON.stringify(fields.variables)] : current.attributes.demo_states) as
    | Targets
    | undefined
  return Object.entries(targets ?? {}).flatMap(([id, target]) => {
    const other = find(id)
    return other ? [{ ...other, state: target.state ?? other.state, attributes: { ...other.attributes, ...target.attributes } }] : []
  })
}

/** What a pretend thermostat would be doing in a mode, from its room and
 * setpoint. */
function climateAction(mode: string, attributes: Record<string, unknown>) {
  const temperature = num(attributes.temperature, 20)
  const room = num(attributes.current_temperature, 20)
  if (mode === 'off') return 'off'
  if ((mode === 'heat' || mode === 'heat_cool' || mode === 'auto') && room < temperature) return 'heating'
  if ((mode === 'cool' || mode === 'heat_cool' || mode === 'auto') && room > temperature) return 'cooling'
  if (mode === 'fan_only') return 'fan'
  return 'idle'
}
