import { Droplets, Flame, Moon, Plane, Shield, ShieldAlert, ShieldCheck, ShieldEllipsis, ShieldHalf, WifiOff, type LucideIcon } from 'lucide-react'
import { DoorClosed } from 'lucide-react'
import EntryIcon from './EntryIcon'
import type { EntryState, HazardState, Level, Person, Security } from './securityState'

const levelIcon: Record<Level, LucideIcon> = {
  offline: WifiOff,
  triggered: ShieldAlert,
  hazard: ShieldAlert,
  pending: ShieldEllipsis,
  arming: ShieldEllipsis,
  away: Plane,
  night: Moon,
  home: ShieldHalf,
  attention: Shield,
  secure: ShieldCheck,
}

/** The headline: the level in a word or two, and a line under it. */
export function Status({ security, title, detail }: { security: Security; title: string; detail: string }) {
  const Icon = levelIcon[security.level]
  return (
    <div className="security-status" data-level={security.level} role="status" aria-live="polite">
      <span className="security-status-icon">
        <Icon aria-hidden />
      </span>
      <div className="security-status-text">
        <h2>{title}</h2>
        <p>{detail}</p>
      </div>
    </div>
  )
}

/** Each alarm panel's mode, and who is home. */
export function Badges({ security }: { security: Security }) {
  const home = security.people.filter((person) => person.home)
  return (
    <div className="security-badges">
      {security.alarms.map((alarm) => (
        <span key={alarm.def.entity} className="security-badge" data-mode={alarm.mode ?? 'unknown'}>
          <Shield aria-hidden />
          <span>
            {alarm.def.name} <b>{alarm.text}</b>
          </span>
        </span>
      ))}
      <People people={security.people} home={home} />
    </div>
  )
}

function People({ people, home }: { people: Person[]; home: Person[] }) {
  const label = home.length === 0 ? 'Everyone out' : home.length === people.length ? 'Everyone home' : `${home.length} home`
  return (
    <span className="security-badge security-people" title={people.map((person) => `${person.name}: ${person.home ? 'home' : 'away'}`).join(', ')}>
      <span className="security-faces" aria-hidden>
        {people.map((person) => (
          <span key={person.id} data-home={person.home}>
            {person.name.slice(0, 1)}
          </span>
        ))}
      </span>
      <span>{label}</span>
    </span>
  )
}

const timeFormat = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' })

function sinceText(since: Date | undefined, now: Date) {
  if (!since) return undefined
  const minutes = Math.round((now.getTime() - since.getTime()) / 60000)
  if (minutes < 1) return 'just now'
  if (minutes < 60) return `${minutes} min`
  if (since.toDateString() === now.toDateString()) return `since ${timeFormat.format(since)}`
  return undefined
}

/** Every way in: the gate and garage one by one, the back door, and the
 * windows together unless one is open. */
export function EntryList({ entries, selected, now, onSelect }: { entries: EntryState[]; selected: string | undefined; now: Date; onSelect: (id: string) => void }) {
  const windows = entries.filter((entry) => entry.def.kind === 'window')
  const shown = entries.filter((entry) => entry.def.kind !== 'window' || entry.open || entry.tone === 'off' || entry.def.id === selected)
  const quiet = windows.filter((entry) => !shown.includes(entry))
  return (
    <section className="security-entries" aria-labelledby="security-entries-title">
      <h2 id="security-entries-title">Ways in</h2>
      <ul>
        {shown.map((entry) => {
          return (
            <li key={entry.def.id}>
              <button type="button" className="security-entry" data-tone={entry.tone} data-selected={selected === entry.def.id} onClick={() => onSelect(entry.def.id)}>
                <span className="security-entry-icon">
                  <EntryIcon entry={entry} aria-hidden />
                </span>
                <span className="security-entry-name">{entry.def.name}</span>
                <span className="security-entry-state">
                  {entry.text}
                  {entry.open && sinceText(entry.since, now) && <small>{sinceText(entry.since, now)}</small>}
                </span>
              </button>
            </li>
          )
        })}
        {quiet.length > 0 && (
          <li>
            <div className="security-entry" data-tone="ok">
              <span className="security-entry-icon">
                <DoorClosed aria-hidden />
              </span>
              <span className="security-entry-name">{quiet.length === windows.length ? 'Windows' : 'Other windows'}</span>
              <span className="security-entry-state">{quiet.length === 1 ? 'Closed' : `${quiet.length} closed`}</span>
            </div>
          </li>
        )}
      </ul>
    </section>
  )
}

/** Every hazard, when there is more than the one the headline names. */
export function Hazards({ hazards }: { hazards: HazardState[] }) {
  if (hazards.length < 2) return null
  return (
    <ul className="security-hazards" role="alert">
      {hazards.map((hazard) => {
        const Icon = hazard.def.kind === 'leak' ? Droplets : Flame
        return (
          <li key={hazard.def.entity}>
            <Icon aria-hidden />
            {hazard.text}
          </li>
        )
      })}
    </ul>
  )
}

export interface Notice {
  id: string
  icon: LucideIcon
  text: string
  tone: 'ok' | 'warn' | 'info'
}

/** Things worth knowing now: the lock-up check at dusk, and the alarm left
 * off when it might be wanted. Read only: the page changes nothing. */
export function Notices({ notices }: { notices: Notice[] }) {
  if (notices.length === 0) return null
  return (
    <div className="security-notices" role="status">
      {notices.map((notice) => (
        <p key={notice.id} className="security-notice" data-tone={notice.tone}>
          <notice.icon aria-hidden />
          <span>{notice.text}</span>
        </p>
      ))}
    </div>
  )
}
