import { Plug, Power, type LucideIcon } from 'lucide-react'
import { useCallService, useEntity } from '../hooks'
import { accents, type Accent } from './color'
import { domainOf, isUnavailable, nameOf, stringAttr, unavailableText } from './entity'
import Tile, { type TileLayoutProps } from './Tile'

interface SwitchTileProps extends TileLayoutProps {
  /** A switch, input_boolean, or anything else with turn_on and turn_off. */
  entity: string
  name?: string
  icon?: LucideIcon
  accent?: Accent
  onText?: string
  offText?: string
}

/** Anything that is on or off: switches, smart plugs, and toggles. */
export default function SwitchTile({
  entity: id,
  name,
  icon,
  accent = accents.switch,
  onText = 'On',
  offText = 'Off',
  ...layout
}: SwitchTileProps) {
  const entity = useEntity(id)
  const callService = useCallService()
  const unavailable = isUnavailable(entity)
  const on = entity?.state === 'on'
  const toggle = () =>
    callService(domainOf(id), on ? 'turn_off' : 'turn_on', { entity_id: id }, { [id]: { state: on ? 'off' : 'on' } })
  return (
    <Tile
      {...layout}
      name={nameOf(entity, id, name)}
      icon={icon ?? (stringAttr(entity, 'device_class') === 'outlet' ? Plug : Power)}
      status={unavailable ? unavailableText(entity) : on ? onText : offText}
      active={on}
      unavailable={unavailable}
      accent={accent}
      onPress={toggle}
      pressed={on}
      pending={entity?.pending}
    />
  )
}
