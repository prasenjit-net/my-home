import { BellRing, Car, Droplets, Eye, Flame, Footprints, Lock, LockOpen, Package, PawPrint, Radio, Shield, ShieldAlert, Warehouse, DoorOpen, ScanEye, type LucideIcon } from 'lucide-react'
import type { ActivityChange } from '../../home/activity'
import { modeOf, modeText, type Tone } from './securityState'
import { alarms, cameras, doorbell, entries, hazards } from './site'

interface Line {
  icon: LucideIcon
  text: string
  tone: Tone
}

const detections: Record<string, [LucideIcon, string]> = {
  person: [Footprints, 'Person'],
  face: [ScanEye, 'Face'],
  vehicle: [Car, 'Vehicle'],
  car: [Car, 'Vehicle'],
  license_plate: [Car, 'Number plate'],
  animal: [PawPrint, 'Animal'],
  pet: [PawPrint, 'Animal'],
  package: [Package, 'Package'],
  motion: [Eye, 'Motion'],
}

/** A change in words, or undefined for one not worth a line. */
function describe(change: ActivityChange): Line | undefined {
  const id = change.entity_id
  if (id === doorbell.event) return { icon: BellRing, text: 'Doorbell rang', tone: 'info' }
  const camera = cameras.find((entry) => entry.detection === id)
  if (camera) {
    const [icon, what] = detections[change.event_type ?? 'motion'] ?? detections.motion
    return { icon, text: `${what} · ${camera.name}`, tone: change.event_type === 'person' ? 'warn' : 'info' }
  }
  const alarm = alarms.find((entry) => entry.entity === id)
  if (alarm) {
    const mode = modeOf(change.state)
    if (!mode) return undefined
    return { icon: mode === 'triggered' ? ShieldAlert : Shield, text: `${alarm.name} · ${modeText[mode].toLowerCase()}`, tone: mode === 'triggered' ? 'alert' : 'info' }
  }
  const hazard = hazards.find((entry) => entry.entity === id)
  if (hazard) {
    const what = { leak: 'Water leak', smoke: 'Smoke alarm heard', co: 'CO alarm heard' }[hazard.kind]
    return { icon: hazard.kind === 'leak' ? Droplets : Flame, text: `${what} · ${hazard.place}`, tone: 'alert' }
  }
  const entry = entries.find((candidate) => candidate.entity === id)
  if (!entry) return undefined
  switch (entry.kind) {
    case 'gate':
      return change.state === 'locked' ? { icon: Lock, text: 'Gate locked', tone: 'ok' } : { icon: LockOpen, text: `Gate ${change.state}`, tone: 'warn' }
    case 'garage':
      return { icon: Warehouse, text: `Garage door ${change.state}`, tone: change.state === 'closed' ? 'ok' : 'warn' }
    case 'remotes':
      return { icon: Radio, text: `Garage remotes ${change.state === 'locked' ? 'off' : 'on'}`, tone: change.state === 'locked' ? 'ok' : 'info' }
    case 'door':
    case 'window':
      return { icon: DoorOpen, text: `${entry.name} opened`, tone: 'warn' }
  }
}

const timeFormat = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' })
const dayFormat = new Intl.DateTimeFormat(undefined, { weekday: 'short' })

function when(at: Date, now: Date) {
  const minutes = Math.round((now.getTime() - at.getTime()) / 60000)
  if (minutes < 1) return 'now'
  if (minutes < 60) return `${minutes} min ago`
  const time = timeFormat.format(at)
  return at.toDateString() === now.toDateString() ? time : `${dayFormat.format(at)} ${time}`
}

/** What happened lately, newest first: detections, the doorbell, the gate
 * and garage, doors and windows, and the alarms. */
export function ActivityList({ changes, failed, now, limit }: { changes: ActivityChange[]; failed: boolean; now: Date; limit: number }) {
  const lines = changes
    .map((change) => ({ change, line: describe(change) }))
    .filter((entry): entry is { change: ActivityChange; line: Line } => Boolean(entry.line))
    .slice(0, limit)
  return (
    <section className="security-activity" aria-labelledby="security-activity-title">
      <h2 id="security-activity-title">Last 12 hours</h2>
      {lines.length === 0 ? (
        <p className="security-empty">{failed ? 'Couldn’t load the activity.' : 'Nothing yet.'}</p>
      ) : (
        <ol>
          {lines.map(({ change, line }) => {
            const at = new Date(change.at)
            return (
              <li key={`${change.entity_id}-${change.at}`} data-tone={line.tone}>
                <line.icon aria-hidden />
                <span className="security-activity-text">{line.text}</span>
                <time dateTime={change.at}>{when(at, now)}</time>
              </li>
            )
          })}
        </ol>
      )}
    </section>
  )
}
