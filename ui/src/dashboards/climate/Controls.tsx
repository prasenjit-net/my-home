import { CircleCheck, Droplets, Fan, Flame, House, Power, Snowflake, SunSnow, ThermometerSun, TriangleAlert, type LucideIcon } from 'lucide-react'
import { useEntity } from '../../home/hooks'
import { formatNumber, isUnavailable } from '../../home/tiles/entity'
import { Minus, Plus } from 'lucide-react'
import { useSetMode, useSetpoint, type ZoneState } from './zones'

const modes: Record<string, [string, LucideIcon]> = {
  heat: ['Heat', Flame],
  cool: ['Cool', Snowflake],
  heat_cool: ['Auto', SunSnow],
  auto: ['Auto', ThermometerSun],
  dry: ['Dry', Droplets],
  fan_only: ['Fan', Fan],
  off: ['Off', Power],
}

/** A zone's modes, as round buttons: large, or small under a twin dial. */
export function ModeOrbs({ state, small = false }: { state: ZoneState; small?: boolean }) {
  const setMode = useSetMode(state.zone.entity)
  if (state.modes.length === 0) return null
  return (
    <div className="climate-modes" data-small={small} role="group" aria-label={`${state.zone.name} mode`}>
      {state.modes.map((mode) => {
        const [label, Icon] = modes[mode]
        const active = state.mode === mode
        return (
          <button
            key={mode}
            type="button"
            className="climate-orb"
            data-mode={mode}
            aria-pressed={active}
            disabled={!state.available || state.entity?.pending}
            onClick={() => !active && setMode(mode)}
          >
            <Icon aria-hidden />
            <span>{label}</span>
          </button>
        )
      })}
    </div>
  )
}

const zoneStatus = (state: ZoneState) => {
  switch (state.activity) {
    case 'heating':
      return state.target !== undefined ? `Heating to ${formatNumber(state.target)}°` : 'Heating'
    case 'cooling':
      return state.target !== undefined ? `Cooling to ${formatNumber(state.target)}°` : 'Cooling'
    case 'fan':
      return 'Fan'
    case 'on':
      return state.target !== undefined ? `Set to ${formatNumber(state.target)}°` : 'Idle'
    case 'off':
      return 'Off'
    default:
      return 'Unavailable'
  }
}

/** Every zone, its room's temperature, and what it is doing. Tapping one
 * puts it on the dial. */
export function ZoneTray({ states, selected, onSelect }: { states: ZoneState[]; selected: string; onSelect: (id: string) => void }) {
  return (
    <section className="climate-zones" aria-label="Zones">
      <h2 className="climate-zones-title">
        <House aria-hidden />
        Zones
      </h2>
      <div className="climate-zones-list">
        {states.map((state) => {
          const Icon = state.zone.icon
          return (
            <button
              key={state.zone.id}
              type="button"
              className="climate-zone"
              data-activity={state.activity}
              aria-pressed={state.zone.id === selected}
              onClick={() => onSelect(state.zone.id)}
            >
              <Icon className="climate-zone-icon" aria-hidden />
              <span className="climate-zone-name">{state.zone.name}</span>
              <span className="climate-zone-temperature">{state.current !== undefined ? `${formatNumber(state.current)}°` : '–'}</span>
              <span className="climate-zone-status">{zoneStatus(state)}</span>
            </button>
          )
        })}
      </div>
    </section>
  )
}

/** The setpoint, in a bubble off the dial's shoulder. */
export function TargetBubble({ state, value, changing }: { state: ZoneState; value: number | undefined; changing: boolean }) {
  const ranged = value === undefined && state.low !== undefined && state.high !== undefined
  return (
    <div className="climate-target" data-changing={changing} data-activity={state.activity}>
      <p className="climate-target-label">{ranged ? 'Range' : 'Target'}</p>
      <p className="climate-target-value">
        {!state.available ? '–' : state.mode === 'off' ? 'Off' : ranged ? `${formatNumber(state.low!)}–${formatNumber(state.high!)}°` : value !== undefined ? `${formatNumber(value)}°` : '–'}
      </p>
    </div>
  )
}

/** Whether every zone can be reached, what they are doing, and the
 * humidity in and out. */
export function StatusPill({ states, outdoorHumidity, indoorHumidity }: { states: ZoneState[]; outdoorHumidity: string; indoorHumidity: string }) {
  const outdoor = useEntity(outdoorHumidity)
  const indoor = useEntity(indoorHumidity)
  const missing = states.filter((state) => !state.available)
  const heating = states.filter((state) => state.activity === 'heating').length
  const cooling = states.filter((state) => state.activity === 'cooling').length
  const working = [heating && `${heating} heating`, cooling && `${cooling} cooling`].filter(Boolean)
  const resting = states.length - missing.length - heating - cooling
  const summary =
    missing.length > 0
      ? `${missing.map((state) => state.zone.name).join(' and ')} ${missing.length === 1 ? 'is' : 'are'} unreachable`
      : [...working, resting > 0 && `${resting} at rest`].filter(Boolean).join(' · ')
  const humidity = (entity: ReturnType<typeof useEntity>) =>
    isUnavailable(entity) || !Number.isFinite(Number(entity!.state)) ? undefined : `${formatNumber(Number(entity!.state), 0)}%`
  const outside = humidity(outdoor)
  const inside = humidity(indoor)
  return (
    <section className="climate-status" data-ok={missing.length === 0} aria-label="Status">
      <div className="climate-status-main">
        {missing.length === 0 ? <CircleCheck className="climate-status-icon" aria-hidden /> : <TriangleAlert className="climate-status-icon" aria-hidden />}
        <div>
          <p className="climate-status-title">{missing.length === 0 ? 'All zones online' : 'Needs a look'}</p>
          <p className="climate-status-detail">{summary}</p>
        </div>
      </div>
      {(outside || inside) && (
        <p className="climate-status-humidity">
          <Droplets aria-hidden />
          {inside && <span>Office {inside}</span>}
          {outside && <span>Outside {outside}</span>}
        </p>
      )}
    </section>
  )
}

const dateFormat = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
const timeFormat = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' })

export function Header({ now }: { now: Date }) {
  return (
    <header className="climate-header">
      <House className="climate-header-icon" aria-hidden />
      <h1>Climate</h1>
      <span className="climate-header-rule" aria-hidden />
      <p>
        <time dateTime={now.toISOString()}>
          {dateFormat.format(now)}
          <span className="climate-header-time">{timeFormat.format(now)}</span>
        </time>
      </p>
    </header>
  )
}

/** A zone too small for a dial, such as a space heater: its room, its
 * setpoint with − and +, and its modes, in one capsule. */
export function ZoneCapsule({ state }: { state: ZoneState }) {
  const setpoint = useSetpoint(state)
  const setMode = useSetMode(state.zone.entity)
  const Icon = state.zone.icon
  const settable = state.available && state.mode !== 'off' && setpoint.shown !== undefined
  return (
    <section className="climate-capsule" data-activity={state.activity} aria-label={state.zone.name}>
      <div className="climate-capsule-head">
        <Icon className="climate-capsule-icon" aria-hidden />
        <div>
          <p className="climate-capsule-name">{state.zone.name}</p>
          <p className="climate-capsule-status">{zoneStatus(state)}</p>
        </div>
        <p className="climate-capsule-temperature">{state.current !== undefined ? `${formatNumber(state.current)}°` : '–'}</p>
      </div>
      <div className="climate-capsule-controls">
        <div className="climate-capsule-setpoint" data-changing={setpoint.dirty}>
          <button type="button" className="climate-orb-small" onClick={() => setpoint.nudge(-1)} disabled={!settable || (setpoint.shown ?? 0) <= state.min} aria-label={`Lower the ${state.zone.name} setpoint`}>
            <Minus aria-hidden />
          </button>
          <span aria-live="polite">{settable ? `${formatNumber(setpoint.shown!)}°` : state.mode === 'off' ? 'Off' : '–'}</span>
          <button type="button" className="climate-orb-small" onClick={() => setpoint.nudge(1)} disabled={!settable || (setpoint.shown ?? 0) >= state.max} aria-label={`Raise the ${state.zone.name} setpoint`}>
            <Plus aria-hidden />
          </button>
        </div>
        <div className="climate-capsule-modes" role="group" aria-label={`${state.zone.name} mode`}>
          {state.modes.map((mode) => {
            const [label, ModeIcon] = modes[mode]
            const active = state.mode === mode
            return (
              <button
                key={mode}
                type="button"
                className="climate-chip"
                data-mode={mode}
                aria-pressed={active}
                aria-label={label}
                title={label}
                disabled={!state.available || state.entity?.pending}
                onClick={() => !active && setMode(mode)}
              >
                <ModeIcon aria-hidden />
              </button>
            )
          })}
        </div>
      </div>
    </section>
  )
}
