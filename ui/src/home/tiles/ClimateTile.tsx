import { useEffect, useRef, useState } from 'react'
import { Flame, Minus, Plus, Snowflake, Thermometer, Wind, type LucideIcon } from 'lucide-react'
import { useCallService, useEntity } from '../hooks'
import { accents } from './color'
import { formatNumber, isUnavailable, listAttr, nameOf, numberAttr, stringAttr, unavailableText } from './entity'
import Tile, { type TileLayoutProps } from './Tile'

/** Taps on − and + within this long become one change. */
const SETPOINT_SETTLE_MS = 900

const modeLabels: Record<string, string> = {
  off: 'Off',
  heat: 'Heat',
  cool: 'Cool',
  heat_cool: 'Auto',
  auto: 'Auto',
  dry: 'Dry',
  fan_only: 'Fan',
}

const actionText: Record<string, string> = {
  heating: 'Heating',
  cooling: 'Cooling',
  drying: 'Drying',
  fan: 'Fan',
  idle: 'Idle',
  off: 'Off',
  preheating: 'Preheating',
}

interface ClimateTileProps extends TileLayoutProps {
  entity: string
  name?: string
  /** Modes to offer, from those the thermostat supports. Default: all. */
  modes?: string[]
}

/** Room temperature at a glance, the setpoint with − and +, and the modes
 * the thermostat offers. */
export default function ClimateTile({ entity: id, name, modes, span = 2, ...layout }: ClimateTileProps) {
  const entity = useEntity(id)
  const callService = useCallService()
  const unavailable = isUnavailable(entity)
  const mode = entity?.state ?? 'off'
  const action = stringAttr(entity, 'hvac_action')
  const current = numberAttr(entity, 'current_temperature')
  const target = numberAttr(entity, 'temperature')
  const low = numberAttr(entity, 'target_temp_low')
  const high = numberAttr(entity, 'target_temp_high')
  const step = numberAttr(entity, 'target_temp_step') ?? 0.5
  const min = numberAttr(entity, 'min_temp') ?? 7
  const max = numberAttr(entity, 'max_temp') ?? 35
  const available = listAttr(entity, 'hvac_modes').filter((option) => option in modeLabels && (!modes || modes.includes(option)))

  // A setpoint being tapped up or down, not yet sent.
  const [draft, setDraft] = useState<number>()
  const settle = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(settle.current), [])
  const shownTarget = draft ?? target
  const nudge = (direction: 1 | -1) => {
    const start = draft ?? target
    if (start === undefined) return
    const next = Math.min(max, Math.max(min, Math.round((start + direction * step) / step) * step))
    setDraft(next)
    clearTimeout(settle.current)
    settle.current = setTimeout(() => {
      setDraft(undefined)
      void callService('climate', 'set_temperature', { entity_id: id, temperature: next }, { [id]: { attributes: { temperature: next } } })
    }, SETPOINT_SETTLE_MS)
  }
  const setMode = (next: string) =>
    callService('climate', 'set_hvac_mode', { entity_id: id, hvac_mode: next }, { [id]: { state: next } })

  const heating = action === 'heating' || action === 'preheating' || (!action && mode === 'heat')
  const cooling = action === 'cooling' || (!action && mode === 'cool')
  const accent = heating ? accents.heating : cooling ? accents.cooling : mode === 'off' ? accents.neutral : accents.climate
  const icon: LucideIcon = heating ? Flame : cooling ? Snowflake : mode === 'fan_only' ? Wind : Thermometer
  const goal =
    mode === 'off'
      ? 'Off'
      : shownTarget !== undefined
        ? `${actionText[action ?? ''] ?? modeLabels[mode] ?? mode} · to ${formatNumber(shownTarget)}°`
        : low !== undefined && high !== undefined
          ? `${modeLabels[mode] ?? mode} · ${formatNumber(low)}–${formatNumber(high)}°`
          : (modeLabels[mode] ?? mode)

  return (
    <Tile
      {...layout}
      span={span}
      name={nameOf(entity, id, name)}
      icon={icon}
      status={unavailable ? unavailableText(entity) : goal}
      corner={
        current !== undefined && (
          <span className="text-4xl">
            {formatNumber(current)}
            <span className="text-slate-500">°</span>
          </span>
        )
      }
      active={mode !== 'off' && (heating || cooling)}
      unavailable={unavailable}
      accent={accent}
      pending={entity?.pending || draft !== undefined}
    >
      <div className="flex flex-wrap items-center justify-between gap-2">
        {target !== undefined && mode !== 'off' ? (
          <div className="flex items-center gap-2">
            <button type="button" className="tile-button" onClick={() => nudge(-1)} aria-label="Lower the setpoint" disabled={(shownTarget ?? min) <= min}>
              <Minus className="h-4 w-4" />
            </button>
            <span className="w-16 text-center font-display text-2xl font-light tabular-nums" aria-live="polite">
              {formatNumber(shownTarget ?? target)}°
            </span>
            <button type="button" className="tile-button" onClick={() => nudge(1)} aria-label="Raise the setpoint" disabled={(shownTarget ?? max) >= max}>
              <Plus className="h-4 w-4" />
            </button>
          </div>
        ) : (
          <span />
        )}
        {available.length > 1 && (
          <div className="flex flex-wrap gap-1.5" role="group" aria-label="Mode">
            {available.map((option) => (
              <button key={option} type="button" className="tile-button h-9" aria-pressed={mode === option} onClick={() => setMode(option)}>
                {modeLabels[option]}
              </button>
            ))}
          </div>
        )}
      </div>
    </Tile>
  )
}
