import { Bot, DoorClosed, DoorOpen, Lock, LockOpen, Shield, ShieldAlert, ShieldCheck, Warehouse, type LucideIcon } from 'lucide-react'
import { useEntity } from '../hooks'
import { accents, type Accent } from './color'
import { domainOf, isUnavailable, nameOf, stringAttr, unavailableText } from './entity'
import Tile, { type TileLayoutProps } from './Tile'

type Look = { text: string; accent?: Accent; icon?: LucideIcon }

// How each state of a domain reads, and whether it deserves a colour.
const looks: Record<string, Record<string, Look>> = {
  lock: {
    locked: { text: 'Locked', accent: accents.good, icon: Lock },
    unlocked: { text: 'Unlocked', accent: accents.warn, icon: LockOpen },
    open: { text: 'Open', accent: accents.warn, icon: LockOpen },
    locking: { text: 'Locking…', icon: Lock },
    unlocking: { text: 'Unlocking…', icon: LockOpen },
    jammed: { text: 'Jammed', accent: accents.bad, icon: LockOpen },
  },
  alarm_control_panel: {
    disarmed: { text: 'Disarmed', icon: Shield },
    armed_home: { text: 'Armed · home', accent: accents.good, icon: ShieldCheck },
    armed_away: { text: 'Armed · away', accent: accents.good, icon: ShieldCheck },
    armed_night: { text: 'Armed · night', accent: accents.good, icon: ShieldCheck },
    armed_vacation: { text: 'Armed · vacation', accent: accents.good, icon: ShieldCheck },
    armed_custom_bypass: { text: 'Armed', accent: accents.good, icon: ShieldCheck },
    arming: { text: 'Arming…', accent: accents.warn, icon: Shield },
    pending: { text: 'Pending…', accent: accents.warn, icon: ShieldAlert },
    triggered: { text: 'Triggered!', accent: accents.bad, icon: ShieldAlert },
  },
  cover: {
    open: { text: 'Open', accent: accents.warn, icon: DoorOpen },
    opening: { text: 'Opening…', accent: accents.warn, icon: DoorOpen },
    closing: { text: 'Closing…', accent: accents.warn, icon: DoorOpen },
    closed: { text: 'Closed', icon: DoorClosed },
  },
  vacuum: {
    cleaning: { text: 'Cleaning', accent: accents.switch, icon: Bot },
    returning: { text: 'Returning to dock', accent: accents.switch, icon: Bot },
    docked: { text: 'Docked', icon: Bot },
    idle: { text: 'Idle', icon: Bot },
    paused: { text: 'Paused', icon: Bot },
    error: { text: 'Needs attention', accent: accents.bad, icon: Bot },
  },
}

interface StateTileProps extends TileLayoutProps {
  /** Any entity: a lock, an alarm panel, a garage door, a vacuum. */
  entity: string
  name?: string
  icon?: LucideIcon
}

/**
 * Shows an entity's state without controlling it: for things worth seeing
 * at a glance but not switching from a wall, such as locks, the alarm, or
 * the garage door. Colours mark states that need a look.
 */
export default function StateTile({ entity: id, name, icon, ...layout }: StateTileProps) {
  const entity = useEntity(id)
  const unavailable = isUnavailable(entity)
  const domain = domainOf(id)
  const state = entity?.state ?? ''
  const look: Look = looks[domain]?.[state] ?? { text: state.replace(/_/g, ' ').replace(/^\w/, (first) => first.toUpperCase()) }
  const garage = domain === 'cover' && stringAttr(entity, 'device_class') === 'garage'
  return (
    <Tile
      {...layout}
      name={nameOf(entity, id, name)}
      icon={icon ?? (garage ? Warehouse : look.icon ?? Shield)}
      status={unavailable ? unavailableText(entity) : look.text}
      // Normal states, such as locked, stay calm; only those needing a look glow.
      active={Boolean(look.accent) && look.accent !== accents.good}
      unavailable={unavailable}
      accent={look.accent}
    />
  )
}
