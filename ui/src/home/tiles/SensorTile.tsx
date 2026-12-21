import {
  Activity,
  BatteryMedium,
  DoorClosed,
  DoorOpen,
  Droplets,
  Gauge,
  Leaf,
  Sun,
  Thermometer,
  Wind,
  Zap,
  type LucideIcon,
} from 'lucide-react'
import { useEntity } from '../hooks'
import { useNow, useTrend } from '../trend'
import Sparkline from './Sparkline'
import { accents, type Accent } from './color'
import { domainOf, formatNumber, isUnavailable, nameOf, stringAttr, unavailableText } from './entity'
import Tile, { type TileLayoutProps } from './Tile'

export type Tone = 'good' | 'warn' | 'bad'

const numericIcons: Record<string, LucideIcon> = {
  temperature: Thermometer,
  humidity: Droplets,
  moisture: Droplets,
  power: Zap,
  energy: Zap,
  current: Zap,
  voltage: Zap,
  battery: BatteryMedium,
  illuminance: Sun,
  carbon_dioxide: Wind,
  pm25: Wind,
  pm10: Wind,
  volatile_organic_compounds: Leaf,
  pressure: Gauge,
  atmospheric_pressure: Gauge,
}

// What on and off mean for each kind of binary sensor, and what "on" looks like.
const binaryKinds: Record<string, { on: string; off: string; icon: [LucideIcon, LucideIcon]; accent: Accent }> = {
  door: { on: 'Open', off: 'Closed', icon: [DoorOpen, DoorClosed], accent: accents.warn },
  window: { on: 'Open', off: 'Closed', icon: [DoorOpen, DoorClosed], accent: accents.warn },
  garage_door: { on: 'Open', off: 'Closed', icon: [DoorOpen, DoorClosed], accent: accents.warn },
  opening: { on: 'Open', off: 'Closed', icon: [DoorOpen, DoorClosed], accent: accents.warn },
  motion: { on: 'Motion', off: 'Clear', icon: [Activity, Activity], accent: accents.scene },
  occupancy: { on: 'Occupied', off: 'Clear', icon: [Activity, Activity], accent: accents.scene },
  presence: { on: 'Home', off: 'Away', icon: [Activity, Activity], accent: accents.scene },
  moisture: { on: 'Wet', off: 'Dry', icon: [Droplets, Droplets], accent: accents.bad },
  smoke: { on: 'Smoke!', off: 'Clear', icon: [Wind, Wind], accent: accents.bad },
  battery: { on: 'Low', off: 'OK', icon: [BatteryMedium, BatteryMedium], accent: accents.bad },
}

interface SensorTileProps extends TileLayoutProps {
  /** A sensor or binary_sensor. */
  entity: string
  name?: string
  icon?: LucideIcon
  /** Decimal places for numbers. Default 1. */
  precision?: number
  /** Colours the tile from the value, such as warn above 1000 ppm. */
  tone?: (value: number) => Tone | undefined
  /** Draw the last this-many hours as a line behind the reading. */
  trend?: number
  /** The colour of the trend line while the tile is not toned. */
  accent?: Accent
}

/** A reading, large: a temperature, power draw, or an open door. */
export default function SensorTile({ entity: id, name, icon, precision = 1, tone, trend, accent, ...layout }: SensorTileProps) {
  const entity = useEntity(id)
  const unavailable = isUnavailable(entity)
  const deviceClass = stringAttr(entity, 'device_class') ?? ''
  const label = nameOf(entity, id, name)

  if (domainOf(id) === 'binary_sensor') {
    const kind = binaryKinds[deviceClass] ?? { on: 'On', off: 'Off', icon: [Activity, Activity], accent: accents.warn }
    const on = entity?.state === 'on'
    return (
      <Tile
        {...layout}
        name={label}
        icon={icon ?? kind.icon[on ? 0 : 1]}
        status={unavailable ? unavailableText(entity) : on ? kind.on : kind.off}
        active={on}
        unavailable={unavailable}
        accent={kind.accent}
      />
    )
  }

  return <NumericTile {...layout} id={id} label={label} icon={icon ?? numericIcons[deviceClass] ?? Gauge} precision={precision} tone={tone} trend={trend} accent={accent} />
}

interface NumericTileProps extends TileLayoutProps {
  id: string
  label: string
  icon: LucideIcon
  precision: number
  tone?: (value: number) => Tone | undefined
  trend?: number
  accent?: Accent
}

function NumericTile({ id, label, icon, precision, tone, trend, accent, ...layout }: NumericTileProps) {
  const entity = useEntity(id)
  const unavailable = isUnavailable(entity)
  const unit = stringAttr(entity, 'unit_of_measurement')
  const value = entity ? Number(entity.state) : NaN
  const numeric = !unavailable && entity?.state.trim() !== '' && Number.isFinite(value)
  const level = numeric && tone ? tone(value) : undefined
  return (
    <Tile
      {...layout}
      name={label}
      icon={icon}
      status={unavailable ? unavailableText(entity) : level === 'bad' ? 'High' : level === 'warn' ? 'Elevated' : undefined}
      backdrop={trend ? <Trend id={id} hours={trend} /> : undefined}
      corner={
        !unavailable && (
          <span className="text-2xl sm:text-3xl">
            {numeric ? formatNumber(value, precision) : entity?.state}
            {unit && <span className="ml-0.5 text-sm text-slate-400 sm:text-base">{unit}</span>}
          </span>
        )
      }
      active={level !== undefined}
      unavailable={unavailable}
      accent={level ? accents[level] : accent}
    />
  )
}

function Trend({ id, hours }: { id: string; hours: number }) {
  const now = useNow(60000)
  return <Sparkline points={useTrend(id, hours, now)} now={now} />
}
