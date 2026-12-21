import { useEntities, useHomeConnection } from '../../home/hooks'
import { isUnavailable, nameOf } from '../../home/tiles/entity'
import type { Entity } from '../../home/types'
import type { RGB } from '../scene/sky'
import { alarms, cameras, entries, hazards, people, type AlarmDef, type CameraDef, type EntryDef, type HazardDef } from './site'

/** How something reads at a glance: fine, worth knowing, needs a look, wrong,
 * or not reporting. */
export type Tone = 'ok' | 'info' | 'warn' | 'alert' | 'off'

/** Each tone's colour. */
export const toneColour: Record<Tone, RGB> = {
  ok: [120, 226, 170],
  info: [170, 196, 255],
  warn: [255, 190, 92],
  alert: [255, 92, 92],
  off: [140, 146, 160],
}

/** The alarm's mode, most serious first. */
export type Mode = 'triggered' | 'pending' | 'arming' | 'away' | 'night' | 'home' | 'disarmed'

/** The whole page's state, which sets its colours: most serious first. */
export type Level = 'offline' | 'triggered' | 'hazard' | 'pending' | 'arming' | 'away' | 'night' | 'home' | 'attention' | 'secure'

const modeRank: Mode[] = ['triggered', 'pending', 'arming', 'away', 'night', 'home', 'disarmed']

export function modeOf(state: string | undefined): Mode | undefined {
  switch (state) {
    case 'triggered':
      return 'triggered'
    case 'pending':
      return 'pending'
    case 'arming':
      return 'arming'
    case 'armed_away':
    case 'armed_vacation':
      return 'away'
    case 'armed_night':
      return 'night'
    case 'armed_home':
    case 'armed_custom_bypass':
      return 'home'
    case 'disarmed':
    case 'disarming':
      return 'disarmed'
    default:
      return undefined
  }
}

export const modeText: Record<Mode, string> = {
  triggered: 'Triggered',
  pending: 'Entry delay',
  arming: 'Arming',
  away: 'Armed away',
  night: 'Armed night',
  home: 'Armed home',
  disarmed: 'Disarmed',
}

export interface AlarmState {
  def: AlarmDef
  entity: Entity | undefined
  mode: Mode | undefined
  text: string
}

export interface EntryState {
  def: EntryDef
  entity: Entity | undefined
  tone: Tone
  /** Its state in words, such as Locked or Open. */
  text: string
  /** Open, unlocked, or on its way: not shut. */
  open: boolean
  since: Date | undefined
}

export interface HazardState {
  def: HazardDef
  text: string
}

export interface Person {
  id: string
  name: string
  home: boolean
}

export interface Security {
  level: Level
  mode: Mode
  alarms: AlarmState[]
  entries: EntryState[]
  /** Entries that need a look, most serious first. */
  issues: EntryState[]
  hazards: HazardState[]
  people: Person[]
  /** Entities the cameras report with. */
  cameraStates: Map<string, Entity | undefined>
}

const since = (entity: Entity | undefined) => {
  const at = Date.parse(entity?.last_changed ?? '')
  return Number.isFinite(at) ? new Date(at) : undefined
}

interface Context {
  armed: boolean
  away: boolean
  night: boolean
}

/** An entry's tone and words. Some matter only after dark or while armed:
 * a window open on a summer afternoon is no news. */
function entryState(def: EntryDef, entity: Entity | undefined, fault: Entity | undefined, context: Context): Omit<EntryState, 'def' | 'entity' | 'since'> {
  if (!entity || isUnavailable(entity)) return { tone: 'off', text: entity ? 'Unavailable' : 'Not found', open: false }
  const state = entity.state
  switch (def.kind) {
    case 'gate':
      if (state === 'locked') return { tone: 'ok', text: 'Locked', open: false }
      if (state === 'jammed') return { tone: 'alert', text: 'Jammed', open: true }
      if (state === 'locking') return { tone: 'warn', text: 'Locking…', open: true }
      if (state === 'unlocking') return { tone: 'warn', text: 'Unlocking…', open: true }
      return { tone: context.armed ? 'alert' : 'warn', text: state === 'open' ? 'Open' : 'Unlocked', open: true }
    case 'garage':
      if (fault?.state === 'on') return { tone: 'alert', text: 'Blocked', open: state !== 'closed' }
      if (state === 'closed') return { tone: 'ok', text: 'Closed', open: false }
      if (state === 'opening') return { tone: 'warn', text: 'Opening…', open: true }
      if (state === 'closing') return { tone: 'warn', text: 'Closing…', open: true }
      return { tone: context.armed ? 'alert' : 'warn', text: 'Open', open: true }
    case 'remotes':
      // The garage's lock turns its remotes and keypad off. Left on by day,
      // it is worth knowing; after dark or away, worth a look.
      if (state === 'locked') return { tone: 'ok', text: 'Remotes off', open: false }
      return { tone: context.night || context.away ? 'warn' : 'info', text: 'Remotes on', open: true }
    case 'door':
      if (state === 'off') return { tone: 'ok', text: 'Closed', open: false }
      return { tone: context.armed ? 'alert' : 'warn', text: 'Open', open: true }
    case 'window':
      if (state === 'off') return { tone: 'ok', text: 'Closed', open: false }
      return { tone: context.armed ? 'alert' : context.night ? 'warn' : 'info', text: 'Open', open: true }
  }
}

const toneRank: Tone[] = ['alert', 'warn', 'info', 'ok', 'off']

const hazardText = { leak: 'Water leak', smoke: 'Smoke alarm heard', co: 'CO alarm heard' }

/** Every entity the page follows, in one list, so one hook watches them. */
const alarmIds = alarms.map((alarm) => alarm.entity)
const entryIds = entries.map((entry) => entry.entity)
const faultIds = entries.flatMap((entry) => (entry.fault ? [entry.fault] : []))
const hazardIds = hazards.map((hazard) => hazard.entity)
const cameraIds = cameras.flatMap((camera: CameraDef) => [camera.picture, camera.dark, camera.motion, camera.detection].filter((id): id is string => Boolean(id)))
const all = [...alarmIds, ...entryIds, ...faultIds, ...hazardIds, ...people, ...cameraIds]

/**
 * The property's security, live: the alarms, every lock, door and window,
 * hazards, who is home, and the page's overall level. night says whether
 * it is dark out, which changes what counts as a problem.
 */
export function useSecurity(night: boolean): Security {
  const states = useEntities(all)
  const connection = useHomeConnection()
  const byId = new Map(all.map((id, index) => [id, states[index]]))

  const alarmStates: AlarmState[] = alarms.map((def) => {
    const entity = byId.get(def.entity)
    const mode = modeOf(entity?.state)
    return { def, entity, mode, text: mode ? modeText[mode] : entity ? 'Unavailable' : 'Not found' }
  })
  const mode = modeRank.find((rank) => alarmStates.some((alarm) => alarm.mode === rank)) ?? 'disarmed'
  const context: Context = {
    armed: mode !== 'disarmed',
    away: mode === 'away',
    night,
  }

  const entryStates: EntryState[] = entries.map((def) => {
    const entity = byId.get(def.entity)
    return { def, entity, since: since(entity), ...entryState(def, entity, def.fault ? byId.get(def.fault) : undefined, context) }
  })
  const issues = entryStates
    .filter((entry) => entry.tone === 'alert' || entry.tone === 'warn')
    .sort((a, b) => toneRank.indexOf(a.tone) - toneRank.indexOf(b.tone))

  const hazardStates = hazards.filter((def) => byId.get(def.entity)?.state === 'on').map((def) => ({ def, text: `${hazardText[def.kind]} · ${def.place}` }))

  const folks = people.map((id) => {
    const entity = byId.get(id)
    return { id, name: nameOf(entity, id).split(' ')[0], home: entity?.state === 'home' }
  })

  let level: Level
  // Offline once the stream or Home Assistant is lost, not while the page
  // first connects.
  if (connection.stream === 'reconnecting' || connection.status?.connected === false) level = 'offline'
  else if (mode === 'triggered') level = 'triggered'
  else if (hazardStates.length > 0) level = 'hazard'
  else if (mode === 'pending' || mode === 'arming' || mode === 'away' || mode === 'night' || mode === 'home') level = mode
  else level = issues.length > 0 ? 'attention' : 'secure'

  return {
    level,
    mode,
    alarms: alarmStates,
    entries: entryStates,
    issues,
    hazards: hazardStates,
    people: folks,
    cameraStates: new Map(cameraIds.map((id) => [id, byId.get(id)])),
  }
}

/** How long a camera's cone stays bright after it sees something. */
const RECENT_MS = 2 * 60000

/** Cameras that see motion now, or recognised something in the last two
 * minutes. */
export function activeCameras(states: Map<string, Entity | undefined>, now: number): Set<string> {
  const active = cameras.filter((camera) => {
    if (camera.motion && states.get(camera.motion)?.state === 'on') return true
    const at = camera.detection ? Date.parse(states.get(camera.detection)?.state ?? '') : Number.NaN
    return Number.isFinite(at) && now - at < RECENT_MS && now - at > -60000
  })
  return new Set(active.map((camera) => camera.id))
}

/** Whether a camera's picture is in night vision: its own sensor says so,
 * or, for cameras without one, it is dark out. */
export function infrared(camera: CameraDef, states: Map<string, Entity | undefined>, night: number) {
  return camera.dark ? states.get(camera.dark)?.state === 'on' : night > 0.6
}

/** An entry's state as a phrase, such as "Kitchen window open". */
export function openPhrase(entry: EntryState) {
  if (entry.def.kind === 'remotes') return `Garage remotes ${entry.open ? 'on' : 'off'}`
  return `${entry.def.name} ${entry.text.replace('…', '').toLowerCase()}`
}

/** The page's headline and the line under it. */
export function summary(security: Security): { title: string; detail: string } {
  const { level, issues, hazards: found, alarms: panels, entries: all } = security
  const more = (count: number) => (count > 0 ? ` (+${count} more)` : '')
  const openings = all.filter((entry) => entry.def.kind === 'door' || entry.def.kind === 'window')
  const shut = openings.filter((entry) => entry.tone === 'ok').length
  const gate = all.find((entry) => entry.def.kind === 'gate')
  const garage = all.find((entry) => entry.def.kind === 'garage')
  const quiet = [
    gate && `Gate ${gate.text.toLowerCase()}`,
    garage && `garage ${garage.text.toLowerCase()}`,
    shut === openings.length ? 'doors and windows shut' : `${shut} of ${openings.length} doors and windows shut`,
  ]
    .filter(Boolean)
    .join(' · ')
  const issueLine = issues.length > 0 ? `${openPhrase(issues[0])}${more(issues.length - 1)}` : quiet
  switch (level) {
    case 'offline':
      return { title: 'Offline', detail: 'Home Assistant isn’t answering. What you see may be out of date.' }
    case 'triggered': {
      const which = panels.filter((panel) => panel.mode === 'triggered').map((panel) => panel.def.name)
      return { title: 'Alarm', detail: [`${which.join(' and ')} triggered`, issues[0] && openPhrase(issues[0])].filter(Boolean).join(' · ') }
    }
    case 'hazard':
      return { title: found[0].text + more(found.length - 1), detail: issueLine }
    case 'pending':
      return { title: 'Entry delay', detail: 'Disarm now, or the alarm sounds' }
    case 'arming':
      return { title: 'Arming', detail: issueLine }
    case 'away':
      return { title: 'Armed · Away', detail: issueLine }
    case 'night':
      return { title: 'Armed · Night', detail: issueLine }
    case 'home':
      return { title: 'Armed · Home', detail: issueLine }
    case 'attention':
      return { title: openPhrase(issues[0]).replace(/^./, (first) => first.toUpperCase()) + more(issues.length - 1), detail: 'Alarm off · ' + quiet }
    case 'secure':
      return { title: 'All secure', detail: 'Alarm off · ' + quiet }
  }
}
