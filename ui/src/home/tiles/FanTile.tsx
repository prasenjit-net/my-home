import { Fan, type LucideIcon } from 'lucide-react'
import { useCallService, useEntity } from '../hooks'
import { accents } from './color'
import { isUnavailable, nameOf, numberAttr, unavailableText } from './entity'
import Slider from './Slider'
import Tile, { type TileLayoutProps } from './Tile'

const SET_SPEED = 1

interface FanTileProps extends TileLayoutProps {
  entity: string
  name?: string
  icon?: LucideIcon
}

/** Tap to switch the fan; pick a speed below. The icon spins faster with
 * the speed. */
export default function FanTile({ entity: id, name, icon = Fan, ...layout }: FanTileProps) {
  const entity = useEntity(id)
  const callService = useCallService()
  const unavailable = isUnavailable(entity)
  const on = entity?.state === 'on'
  const percentage = numberAttr(entity, 'percentage') ?? (on ? 100 : 0)
  const step = numberAttr(entity, 'percentage_step') ?? 25
  const settable = ((numberAttr(entity, 'supported_features') ?? SET_SPEED) & SET_SPEED) !== 0
  const count = Math.round(100 / step)
  // A few speeds get a button each; many get a slider.
  const speeds = settable && count <= 6 ? Array.from({ length: count }, (_, index) => Math.round((index + 1) * step)) : []

  const toggle = () =>
    callService('fan', on ? 'turn_off' : 'turn_on', { entity_id: id }, { [id]: { state: on ? 'off' : 'on' } })
  const setSpeed = (value: number) =>
    callService('fan', 'set_percentage', { entity_id: id, percentage: value }, { [id]: { state: 'on', attributes: { percentage: value } } })

  return (
    <Tile
      {...layout}
      name={nameOf(entity, id, name)}
      icon={icon}
      iconClassName={on ? 'motion-safe:animate-spin' : undefined}
      iconStyle={on ? { animationDuration: `${Math.max(0.4, 2.4 - (percentage / 100) * 2)}s` } : undefined}
      status={unavailable ? unavailableText(entity) : on ? `On · ${Math.round(percentage)}%` : 'Off'}
      active={on}
      unavailable={unavailable}
      accent={accents.fan}
      onPress={toggle}
      pressed={on}
      pending={entity?.pending}
    >
      {settable && count > 6 && (
        <Slider
          label={`${nameOf(entity, id, name)} speed`}
          value={on ? percentage : 0}
          step={step}
          onCommit={(value) => (value === 0 ? toggle() : setSpeed(Math.round(value)))}
          format={(value) => (value < 1 ? 'Off' : `${Math.round(value)}%`)}
        />
      )}
      {speeds.length > 1 && (
        <div className="flex gap-1.5" role="group" aria-label={`${nameOf(entity, id, name)} speed`}>
          {speeds.map((speed, index) => (
            <button
              key={speed}
              type="button"
              onClick={() => setSpeed(speed)}
              aria-pressed={on && percentage >= speed}
              aria-label={`Speed ${index + 1}`}
              className="tile-button h-9 min-w-0 flex-1 px-0"
            >
              {index + 1}
            </button>
          ))}
        </div>
      )}
    </Tile>
  )
}
