import { CheckCircle2, type LucideIcon } from 'lucide-react'
import { useEntities } from '../hooks'
import { accents, type Accent } from './color'
import { isUnavailable, nameOf } from './entity'
import Tile, { type TileLayoutProps } from './Tile'

type Watched = string | { entity: string; name: string }

interface WatchTileProps extends TileLayoutProps {
  name: string
  /** Binary sensors to watch, with optional short names. */
  entities: Watched[]
  icon?: LucideIcon
  /** Shown while none is on, such as "All dry". */
  okText?: string
  accent?: Accent
}

/**
 * Many sensors in one tile, such as every leak sensor in the house. It says
 * "All dry" until one turns on, then names it and turns red.
 */
export default function WatchTile({ name, entities, icon = CheckCircle2, okText = 'All clear', accent = accents.bad, ...layout }: WatchTileProps) {
  const ids = entities.map((item) => (typeof item === 'string' ? item : item.entity))
  const states = useEntities(ids)
  const label = (index: number) => {
    const item = entities[index]
    return typeof item === 'string' ? nameOf(states[index], item) : item.name
  }
  const alerting = states.flatMap((state, index) => (state?.state === 'on' ? [label(index)] : []))
  const offline = states.filter((state) => isUnavailable(state)).length
  const status =
    alerting.length > 0
      ? alerting.join(', ')
      : offline > 0
        ? `${okText} · ${offline} of ${ids.length} offline`
        : `${okText} · ${ids.length} sensors`
  return <Tile {...layout} name={name} icon={icon} status={status} active={alerting.length > 0} accent={accent} />
}
