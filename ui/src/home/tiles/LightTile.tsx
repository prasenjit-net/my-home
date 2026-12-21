import { Lightbulb, type LucideIcon } from 'lucide-react'
import { useCallService, useEntity } from '../hooks'
import { lightAccent } from './color'
import { isUnavailable, listAttr, nameOf, numberAttr, unavailableText } from './entity'
import Slider from './Slider'
import Tile, { type TileLayoutProps } from './Tile'

interface LightTileProps extends TileLayoutProps {
  entity: string
  name?: string
  icon?: LucideIcon
  /** Hide the brightness slider even when the light dims. */
  noSlider?: boolean
}

/** Tap to switch the light; drag to dim. The tile glows in the light's own
 * colour. */
export default function LightTile({ entity: id, name, icon = Lightbulb, noSlider = false, ...layout }: LightTileProps) {
  const entity = useEntity(id)
  const callService = useCallService()
  const unavailable = isUnavailable(entity)
  const on = entity?.state === 'on'
  const brightness = numberAttr(entity, 'brightness')
  const percent = brightness === undefined ? undefined : Math.max(1, Math.round((brightness / 255) * 100))
  const modes = listAttr(entity, 'supported_color_modes')
  const dims = modes.length > 0 ? modes.some((mode) => mode !== 'onoff') : brightness !== undefined

  const toggle = () =>
    callService('light', on ? 'turn_off' : 'turn_on', { entity_id: id }, { [id]: { state: on ? 'off' : 'on' } })
  const dim = (value: number) =>
    value === 0
      ? callService('light', 'turn_off', { entity_id: id }, { [id]: { state: 'off' } })
      : callService(
      'light',
      'turn_on',
      { entity_id: id, brightness_pct: value },
      { [id]: { state: 'on', attributes: { brightness: Math.round((value / 100) * 255) } } },
    )

  const status = unavailable ? unavailableText(entity) : on ? (percent !== undefined ? `On · ${percent}%` : 'On') : 'Off'
  return (
    <Tile
      {...layout}
      name={nameOf(entity, id, name)}
      icon={icon}
      status={status}
      active={on}
      unavailable={unavailable}
      accent={lightAccent(entity)}
      onPress={toggle}
      pressed={on}
      pending={entity?.pending}
    >
      {dims && !noSlider && (
        <Slider
          label={`${nameOf(entity, id, name)} brightness`}
          value={on ? (percent ?? 100) : 0}
          min={0}
          onCommit={dim}
          format={(value) => (value < 1 ? 'Off' : `${Math.round(value)}%`)}
        />
      )}
    </Tile>
  )
}
