import { useRef, type KeyboardEvent, type PointerEvent } from 'react'
import clsx from 'clsx'
import { Flame, Minus, Plus, Power, Snowflake, Thermometer, Wind } from 'lucide-react'
import { formatNumber } from '../../home/tiles/entity'
import { mix, rgb, type RGB } from '../scene/sky'
import type { useSetpoint, ZoneState } from './zones'

const START = 135
const SWEEP = 270
const SEGMENTS = 54
const SIZE = 300
const CENTER = SIZE / 2
const RADIUS = 128

/** Cold blue through a pale gold to a hot orange, along the arc. */
const ramp: [number, RGB][] = [
  [0, [84, 176, 255]],
  [0.5, [255, 218, 150]],
  [0.8, [255, 150, 66]],
  [1, [255, 96, 64]],
]

function colourAt(t: number): RGB {
  const index = Math.max(1, ramp.findIndex(([at]) => at >= t))
  const [a, from] = ramp[index - 1]
  const [b, to] = ramp[index]
  return mix(from, to, (t - a) / (b - a || 1))
}

const point = (degrees: number, radius = RADIUS) => {
  const radians = (degrees * Math.PI) / 180
  return [CENTER + radius * Math.cos(radians), CENTER + radius * Math.sin(radians)] as const
}

function arc(from: number, to: number) {
  const [x1, y1] = point(from)
  const [x2, y2] = point(to)
  return `M ${x1} ${y1} A ${RADIUS} ${RADIUS} 0 ${to - from > 180 ? 1 : 0} 1 ${x2} ${y2}`
}

const actionText: Record<string, string> = {
  heating: 'Heating',
  cooling: 'Cooling',
  fan: 'Fan',
  on: 'Idle',
  off: 'Off',
  unavailable: 'Unavailable',
}

/** The span the dial shows: a home's comfortable temperatures, within what
 * the device accepts, and wide enough for its current readings. */
function rangeOf(state: ZoneState) {
  const fahrenheit = state.unit.includes('F')
  let low = Math.max(state.min, fahrenheit ? 50 : 10)
  let high = Math.min(state.max, fahrenheit ? 86 : 30)
  for (const value of [state.target, state.low, state.high]) {
    if (value === undefined) continue
    low = Math.min(low, value)
    high = Math.max(high, value)
  }
  return high > low ? { low, high } : { low: state.min, high: state.max }
}

interface DialProps {
  state: ZoneState
  setpoint: ReturnType<typeof useSetpoint>
}

/** The selected zone's thermostat: the room's temperature in the middle,
 * the setpoint on the arc, dragged or stepped with − and +. */
export default function Dial({ state, setpoint }: DialProps) {
  const ring = useRef<HTMLDivElement>(null)
  const dragging = useRef(false)
  const { low, high } = rangeOf(state)
  const toT = (value: number) => Math.min(1, Math.max(0, (value - low) / (high - low)))
  const angleOf = (value: number) => START + SWEEP * toT(value)

  const shown = setpoint.shown
  const ranged = shown === undefined && state.low !== undefined && state.high !== undefined
  const settable = state.available && state.mode !== 'off' && shown !== undefined
  const off = !state.available || state.mode === 'off'
  const from = ranged ? toT(state.low!) : 0
  const to = ranged ? toT(state.high!) : shown !== undefined ? toT(shown) : 0

  const valueAt = (event: PointerEvent) => {
    const box = ring.current!.getBoundingClientRect()
    const x = ((event.clientX - box.left) / box.width) * SIZE - CENTER
    const y = ((event.clientY - box.top) / box.height) * SIZE - CENTER
    const distance = Math.hypot(x, y)
    let relative = ((Math.atan2(y, x) * 180) / Math.PI - START + 720) % 360
    // In the gap at the bottom: the nearer end.
    if (relative > SWEEP) relative = relative > SWEEP + (360 - SWEEP) / 2 ? 0 : SWEEP
    return { value: low + (relative / SWEEP) * (high - low), distance }
  }
  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (!settable) return
    const { value, distance } = valueAt(event)
    // Only the ring moves the setpoint, not a tap on the numbers.
    if (distance < RADIUS - 42 || distance > RADIUS + 30) return
    dragging.current = true
    event.currentTarget.setPointerCapture(event.pointerId)
    setpoint.set(value, false)
  }
  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    if (dragging.current) setpoint.set(valueAt(event).value, false)
  }
  const onPointerUp = (event: PointerEvent<HTMLDivElement>) => {
    if (!dragging.current) return
    dragging.current = false
    setpoint.set(valueAt(event).value, true)
  }
  const onKeyDown = (event: KeyboardEvent) => {
    if (!settable) return
    if (event.key === 'ArrowUp' || event.key === 'ArrowRight') setpoint.nudge(1)
    else if (event.key === 'ArrowDown' || event.key === 'ArrowLeft') setpoint.nudge(-1)
    else return
    event.preventDefault()
  }

  const Icon = state.activity === 'heating' ? Flame : state.activity === 'cooling' ? Snowflake : state.activity === 'fan' ? Wind : off ? Power : Thermometer
  const ZoneIcon = state.zone.icon
  const segments = Array.from({ length: SEGMENTS }, (_, index) => {
    const t0 = index / SEGMENTS
    const t1 = (index + 1) / SEGMENTS
    return {
      index,
      t0,
      t1,
      active: !off && t1 > from + 0.0001 && t0 < to - 0.0001,
      colour: off ? ([170, 180, 200] as RGB) : colourAt((t0 + t1) / 2),
    }
  })
  const knob = shown !== undefined ? point(angleOf(shown)) : undefined
  const tick = state.current !== undefined ? point(angleOf(state.current), RADIUS - 24) : undefined
  const knobColour = shown !== undefined ? colourAt(toT(shown)) : ([200, 210, 230] as RGB)

  return (
    <div className="climate-dial" data-activity={state.activity}>
      <svg viewBox={`0 0 ${SIZE} ${SIZE}`} className="climate-dial-ring" aria-hidden>
        <defs>
          <filter id="climate-knob-glow" x="-100%" y="-100%" width="300%" height="300%">
            <feGaussianBlur stdDeviation="6" />
          </filter>
        </defs>
        <path d={arc(START, START + SWEEP)} fill="none" stroke="rgb(255 255 255 / 0.1)" strokeWidth="22" strokeLinecap="round" />
        {/* Segments overlap a little to close the seams; each group fades
            as one, so the overlaps do not show as stripes. */}
        {[false, true].map((active) => (
          <g key={String(active)} opacity={active ? 1 : off ? 0.18 : 0.28}>
            {segments.filter((segment) => segment.active === active).map((segment) => (
              <path
                key={segment.index}
                d={arc(START + SWEEP * segment.t0, START + SWEEP * segment.t1 + (segment.index === SEGMENTS - 1 ? 0 : 0.8))}
                fill="none"
                stroke={rgb(segment.colour)}
                strokeWidth={14}
                strokeLinecap={segment.index === 0 || segment.index === SEGMENTS - 1 ? 'round' : 'butt'}
              />
            ))}
          </g>
        ))}
        {tick && (
          <circle cx={tick[0]} cy={tick[1]} r="4" fill="white" opacity={0.75}>
            <title>Room</title>
          </circle>
        )}
        {knob && settable && (
          <>
            <circle cx={knob[0]} cy={knob[1]} r="16" fill={rgb(knobColour)} opacity="0.8" filter="url(#climate-knob-glow)" />
            <circle cx={knob[0]} cy={knob[1]} r="13" fill="white" />
            <circle cx={knob[0]} cy={knob[1]} r="5" fill={rgb(knobColour)} />
          </>
        )}
      </svg>

      {/* Catches drags on the ring. It claims the touch, so a drag there
          moves the setpoint; the face above it lets a swipe through to
          the carousel. */}
      <div
        ref={ring}
        className={clsx('climate-dial-hit', settable && 'cursor-grab active:cursor-grabbing')}
        onPointerDown={onPointerDown}
        onPointerMove={onPointerMove}
        onPointerUp={onPointerUp}
        onPointerCancel={onPointerUp}
        aria-hidden
      />
      <div
        className="climate-dial-face"
        role="slider"
        tabIndex={settable ? 0 : -1}
        aria-label={`${state.zone.name} setpoint`}
        aria-valuemin={low}
        aria-valuemax={high}
        aria-valuenow={shown}
        aria-valuetext={shown !== undefined ? `${formatNumber(shown)}${state.unit}` : actionText[state.activity]}
        aria-disabled={!settable}
        onKeyDown={onKeyDown}
      >
        <ZoneIcon className="climate-dial-icon" aria-hidden />
        <p className="climate-dial-temperature">
          {state.current !== undefined ? formatNumber(state.current) : '–'}
          <span>°</span>
        </p>
        <p className="climate-dial-name">{state.zone.name}</p>
        <p className="climate-dial-action">
          <Icon aria-hidden />
          {ranged && state.activity !== 'off' ? `${actionText[state.activity]} · ${formatNumber(state.low!)}–${formatNumber(state.high!)}°` : actionText[state.activity]}
        </p>
      </div>

      <div className="climate-dial-steps">
        <button type="button" className="climate-orb-small" onClick={() => setpoint.nudge(-1)} disabled={!settable || (shown ?? 0) <= state.min} aria-label="Lower the setpoint">
          <Minus aria-hidden />
        </button>
        <button type="button" className="climate-orb-small" onClick={() => setpoint.nudge(1)} disabled={!settable || (shown ?? 0) >= state.max} aria-label="Raise the setpoint">
          <Plus aria-hidden />
        </button>
      </div>
    </div>
  )
}
