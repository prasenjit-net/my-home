import { useEntities } from '../hooks'
import { formatNumber } from './entity'

interface RoomSummaryProps {
  /** Lights to count. */
  lights?: string[]
  /** A temperature sensor or climate entity. */
  temperature?: string
}

/** "2 lights on · 21.5°", for beside a room's title. */
export default function RoomSummary({ lights = [], temperature }: RoomSummaryProps) {
  const states = useEntities(lights)
  const [thermometer] = useEntities(temperature ? [temperature] : [])
  const on = states.filter((light) => light?.state === 'on').length
  const raw = thermometer?.attributes.current_temperature ?? thermometer?.state
  const degrees = typeof raw === 'number' ? raw : Number(raw)
  const parts = [
    lights.length > 0 && (on === 0 ? 'Lights off' : `${on} light${on === 1 ? '' : 's'} on`),
    temperature && Number.isFinite(degrees) && raw !== '' && `${formatNumber(degrees)}°`,
  ].filter(Boolean)
  return <span>{parts.join(' · ')}</span>
}
