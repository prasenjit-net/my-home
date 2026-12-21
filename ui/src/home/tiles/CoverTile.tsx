import { Blinds, ChevronDown, ChevronUp, DoorClosed, DoorOpen, Square, Warehouse, type LucideIcon } from 'lucide-react'
import { useCallService, useEntity } from '../hooks'
import { accents } from './color'
import { isUnavailable, nameOf, numberAttr, stringAttr, supports, unavailableText } from './entity'
import Slider from './Slider'
import Tile, { type TileLayoutProps } from './Tile'

// CoverEntityFeature in Home Assistant.
const OPEN = 1
const CLOSE = 2
const SET_POSITION = 4
const STOP = 8

const stateText: Record<string, string> = { open: 'Open', closed: 'Closed', opening: 'Opening…', closing: 'Closing…' }

interface CoverTileProps extends TileLayoutProps {
  entity: string
  name?: string
  icon?: LucideIcon
  /** Hide the position slider even when the cover supports one. */
  noSlider?: boolean
}

/**
 * Blinds, shades, and garage doors. There is no tap-to-toggle: a cover
 * moves only from its own buttons, so a stray tap cannot open the garage.
 */
export default function CoverTile({ entity: id, name, icon, noSlider = false, ...layout }: CoverTileProps) {
  const entity = useEntity(id)
  const callService = useCallService()
  const unavailable = isUnavailable(entity)
  const state = entity?.state ?? 'closed'
  const position = numberAttr(entity, 'current_position')
  const deviceClass = stringAttr(entity, 'device_class')
  const moving = state === 'opening' || state === 'closing'
  const label = nameOf(entity, id, name)

  const call = (service: string, expected?: string, extra: Record<string, unknown> = {}) =>
    callService('cover', service, { entity_id: id, ...extra }, expected ? { [id]: { state: expected } } : undefined)
  const move = (value: number) =>
    callService(
      'cover',
      'set_cover_position',
      { entity_id: id, position: value },
      { [id]: { state: value > (position ?? 0) ? 'opening' : 'closing', attributes: { current_position: value } } },
    )

  const defaultIcon = deviceClass === 'garage' ? Warehouse : deviceClass === 'door' || deviceClass === 'gate' ? (state === 'closed' ? DoorClosed : DoorOpen) : Blinds
  const status = unavailable
    ? unavailableText(entity)
    : position !== undefined && state === 'open' && position < 100
      ? `${position}% open`
      : (stateText[state] ?? state)

  return (
    <Tile
      {...layout}
      name={label}
      icon={icon ?? defaultIcon}
      status={status}
      active={state !== 'closed'}
      unavailable={unavailable}
      accent={accents.cover}
      pending={entity?.pending || moving}
    >
      {position !== undefined && supports(entity, SET_POSITION) && !noSlider && (
        <Slider label={`${label} position`} value={position} min={0} onCommit={move} format={(value) => `${Math.round(value)}% open`} />
      )}
      <div className="flex gap-1.5">
        {supports(entity, OPEN) && (
          <button type="button" className="tile-button flex-1" onClick={() => call('open_cover', 'opening')} aria-label={`Open ${label}`} disabled={state === 'open' && position === 100}>
            <ChevronUp className="h-5 w-5" />
          </button>
        )}
        {supports(entity, STOP) && (
          <button type="button" className="tile-button flex-1" onClick={() => call('stop_cover')} aria-label={`Stop ${label}`}>
            <Square className="h-3.5 w-3.5 fill-current" />
          </button>
        )}
        {supports(entity, CLOSE) && (
          <button type="button" className="tile-button flex-1" onClick={() => call('close_cover', 'closing')} aria-label={`Close ${label}`} disabled={state === 'closed'}>
            <ChevronDown className="h-5 w-5" />
          </button>
        )}
      </div>
    </Tile>
  )
}
