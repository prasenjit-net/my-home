import { useEffect, useRef, useState, type CSSProperties } from 'react'
import clsx from 'clsx'
import {
  Check,
  Fan,
  Fence,
  Flame,
  Flashlight,
  Lamp,
  LampCeiling,
  LampDesk,
  LampFloor,
  LampWallDown,
  Lightbulb,
  LightbulbOff,
  MoonStar,
  Power,
  Sparkles,
  TreePine,
  Tv,
  X,
  type LucideIcon,
} from 'lucide-react'
import { kelvinToRgb } from '../../home/tiles/color'
import Slider from '../../home/tiles/Slider'
import { mix, rgb, type RGB } from '../scene/sky'
import type { LightActions, LightState, RoomState } from './lightState'
import { usePress } from './press'
import { floors, type Fixture, type Floor, type SceneDef } from './rooms'
import type { ShortcutNow } from './shortcuts'

const fixtureIcons: Record<Fixture, LucideIcon> = {
  recess: LampCeiling,
  pendant: LampCeiling,
  chandelier: Sparkles,
  fan: Fan,
  lamp: LampFloor,
  table: Lamp,
  desk: LampDesk,
  strip: Tv,
  night: MoonStar,
  tree: TreePine,
  idol: Flame,
  wall: LampWallDown,
  eaves: Sparkles,
  flood: Flashlight,
  fence: Fence,
  post: LampFloor,
  garland: Sparkles,
}

/** A colour as the "r g b" triple CSS reads from --glow. */
const triple = ([r, g, b]: RGB) => `${Math.round(r)} ${Math.round(g)} ${Math.round(b)}`
const glowStyle = (colour: RGB) => ({ '--glow': triple(mix(colour, [255, 255, 255], 0.15)) }) as CSSProperties

const HOLD_MS = 900

/** One shortcut. The ones that change the whole house run on a long hold,
 * shown filling round the orb; a tap only says so. */
function ShortcutOrb({ entry, onRun }: { entry: ShortcutNow; onRun: () => Promise<boolean> }) {
  const { shortcut, way, suggested } = entry
  const [status, setStatus] = useState<'idle' | 'hint' | 'running' | 'done'>('idle')
  const reset = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(reset.current), [])
  const show = (next: typeof status, ms: number) => {
    setStatus(next)
    clearTimeout(reset.current)
    reset.current = setTimeout(() => setStatus('idle'), ms)
  }
  const run = () => {
    setStatus('running')
    void onRun().then((ok) => (ok ? show('done', 1800) : setStatus('idle')))
  }
  const { handlers, holding } = usePress(shortcut.hold ? { onTap: () => show('hint', 2200), onHold: run, holdMs: HOLD_MS } : { onTap: run })
  const Icon = status === 'done' ? Check : way.icon
  const line = status === 'hint' ? 'Hold to run' : status === 'done' ? 'Done' : suggested ? 'Now' : shortcut.hold ? 'Hold' : undefined
  return (
    <button
      type="button"
      className="lights-shortcut"
      data-suggested={suggested}
      data-holding={holding}
      data-status={status}
      data-kind={way.call.kind}
      style={{ '--hold': `${HOLD_MS}ms` } as CSSProperties}
      aria-label={`${way.name}${shortcut.detail ? `: ${shortcut.detail}` : ''}${shortcut.hold ? '. Hold to run.' : ''}`}
      title={shortcut.detail}
      {...handlers}
    >
      <span className="lights-shortcut-orb">
        <Icon aria-hidden />
        {shortcut.hold && <span className="lights-shortcut-ring" aria-hidden />}
      </span>
      <span className="lights-shortcut-text">
        <span className="lights-shortcut-name">{way.name}</span>
        {line && <span className="lights-shortcut-line">{line}</span>}
      </span>
    </button>
  )
}

export function Shortcuts({ entries, actions }: { entries: ShortcutNow[]; actions: LightActions }) {
  return (
    <nav className="lights-shortcuts" aria-label="Shortcuts">
      {entries.map((entry) => (
        <ShortcutOrb key={entry.shortcut.id} entry={entry} onRun={() => actions.run(entry.way.call)} />
      ))}
    </nav>
  )
}

/** How many lights are on, and where. Opens the list of them. */
export function StatusPill({ rooms, open, onOpen }: { rooms: RoomState[]; open: boolean; onOpen: () => void }) {
  const lit = rooms.filter((state) => state.on.length > 0)
  const count = lit.reduce((sum, state) => sum + state.on.length, 0)
  const unavailable = rooms.reduce((sum, state) => sum + state.lights.filter((light) => light.unavailable).length, 0)
  return (
    <button type="button" className="lights-status lights-glass" aria-expanded={open} onClick={onOpen}>
      <span className="lights-status-icon" data-on={count > 0}>
        {count > 0 ? <Lightbulb aria-hidden /> : <LightbulbOff aria-hidden />}
      </span>
      <span>
        <strong>{count > 0 ? `${count} ${count === 1 ? 'light' : 'lights'} on` : 'All lights off'}</strong>
        <small>
          {count > 0 ? `${lit.length} ${lit.length === 1 ? 'place' : 'places'}` : 'Every room dark'}
          {unavailable > 0 && ` · ${unavailable} not responding`}
        </small>
      </span>
    </button>
  )
}

export interface Nudge {
  id: string
  icon: LucideIcon
  text: string
  action: string
  run: () => Promise<boolean>
}

/** Things worth a tap now: dusk with the outside dark, or lights on in a
 * room nobody is in. */
export function Nudges({ nudges }: { nudges: Nudge[] }) {
  const [done, setDone] = useState<string[]>([])
  const shown = nudges.filter((nudge) => !done.includes(nudge.id))
  if (shown.length === 0) return null
  return (
    <div className="lights-nudges" role="status">
      {shown.map((nudge) => (
        <div key={nudge.id} className="lights-nudge lights-glass">
          <nudge.icon aria-hidden />
          <span>{nudge.text}</span>
          <button
            type="button"
            onClick={() => {
              void nudge.run().then((ok) => ok && setDone((list) => [...list, nudge.id]))
            }}
          >
            {nudge.action}
          </button>
        </div>
      ))}
    </div>
  )
}

const swatches: RGB[] = [
  [255, 64, 64],
  [255, 140, 26],
  [255, 214, 10],
  [52, 199, 89],
  [48, 176, 199],
  [10, 132, 255],
  [140, 92, 255],
  [255, 55, 155],
]

function kelvinScale(min: number, max: number) {
  const stops = Array.from({ length: 6 }, (_, index) => rgb(kelvinToRgb(min + ((max - min) * index) / 5)))
  return `linear-gradient(90deg, ${stops.join(', ')})`
}

/** One light: switch it, and dim it, change its white, or its colour, when
 * it can. */
function LightRow({ light, actions }: { light: LightState; actions: LightActions }) {
  const Icon = fixtureIcons[light.def.fixture]
  const percent = Math.round(((light.level - 0.2) / 0.8) * 100)
  const status = light.unavailable ? 'Not responding' : light.on ? (light.dims ? `${Math.max(1, percent)}%` : 'On') : 'Off'
  return (
    <li className="lights-row" data-on={light.on} data-unavailable={light.unavailable} style={glowStyle(light.colour)}>
      <div className="lights-row-head">
        <span className="lights-row-icon">
          <Icon aria-hidden />
        </span>
        <span className="lights-row-name">
          {light.def.name}
          <small>{status}</small>
        </span>
        <button
          type="button"
          role="switch"
          aria-checked={light.on}
          aria-label={light.def.name}
          className="lights-switch"
          disabled={light.unavailable}
          data-pending={light.entity?.pending}
          onClick={() => void actions.toggle(light)}
        >
          <span />
        </button>
      </div>
      {light.on && light.dims && (
        <div className="lights-row-controls">
          <Slider
            label={`${light.def.name} brightness`}
            value={Math.max(1, percent)}
            min={0}
            onCommit={(value) => void actions.brightness(light, value)}
            format={(value) => (value < 1 ? 'Off' : `${Math.round(value)}%`)}
            accent={triple(mix(light.colour, [255, 255, 255], 0.1))}
          />
          {light.temperature && (
            <Slider
              label={`${light.def.name} white`}
              value={light.temperature.value ?? Math.round((light.temperature.min + light.temperature.max) / 2)}
              min={light.temperature.min}
              max={light.temperature.max}
              step={100}
              scale={kelvinScale(light.temperature.min, light.temperature.max)}
              onCommit={(value) => void actions.temperature(light, value)}
              format={(value) => (value < 3300 ? 'Warm' : value < 5000 ? 'Neutral' : 'Cool')}
            />
          )}
          {light.coloured && (
            <div className="lights-swatches" role="group" aria-label={`${light.def.name} colour`}>
              {swatches.map((swatch) => (
                <button
                  key={swatch.join()}
                  type="button"
                  aria-label={`Colour ${swatch.join(', ')}`}
                  style={{ background: rgb(swatch) }}
                  onClick={() => void actions.colour(light, swatch)}
                />
              ))}
            </div>
          )}
        </div>
      )}
    </li>
  )
}

const lookIcons: Record<SceneDef['look'], LucideIcon> = {
  bright: Lightbulb,
  dark: LightbulbOff,
  night: MoonStar,
  cosy: Lamp,
  show: Sparkles,
}

/** A room's lights, one by one, and its scenes. */
export function RoomPanel({ state, actions, onClose }: { state: RoomState; actions: LightActions; onClose: () => void }) {
  const { room } = state
  const lit = state.on.length > 0
  return (
    <section className="lights-panel lights-glass" aria-label={`${room.name} lights`} style={glowStyle(state.colour)} data-lit={lit}>
      <header className="lights-panel-head">
        <span className="lights-panel-dot" aria-hidden />
        <div>
          <h2>{room.name}</h2>
          <p>{lit ? `${state.on.length} of ${state.lights.length} on` : 'All off'}</p>
        </div>
        <button type="button" className="lights-panel-power" data-on={lit} onClick={() => void actions.room(state)} aria-label={lit ? `Turn off ${room.name}` : `Turn on ${room.name}`}>
          <Power aria-hidden />
          {lit ? 'All off' : 'All on'}
        </button>
        <button type="button" className="lights-panel-close" onClick={onClose} aria-label="Close">
          <X aria-hidden />
        </button>
      </header>
      {room.scenes.length > 0 && (
        <div className="lights-scenes" role="group" aria-label={`${room.name} scenes`}>
          {room.scenes.map((scene) => {
            const Icon = lookIcons[scene.look]
            return (
              <SceneChip key={scene.entity} name={scene.name} icon={Icon} look={scene.look} onRun={() => actions.scene(scene.entity)} />
            )
          })}
        </div>
      )}
      <ul className="lights-rows">
        {state.lights.map((light) => (
          <LightRow key={light.def.entity} light={light} actions={actions} />
        ))}
      </ul>
    </section>
  )
}

function SceneChip({ name, icon: Icon, look, onRun }: { name: string; icon: LucideIcon; look: string; onRun: () => Promise<boolean> }) {
  const [done, setDone] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  useEffect(() => () => clearTimeout(timer.current), [])
  return (
    <button
      type="button"
      className="lights-scene"
      data-look={look}
      data-done={done}
      onClick={() => {
        void onRun().then((ok) => {
          if (!ok) return
          setDone(true)
          clearTimeout(timer.current)
          timer.current = setTimeout(() => setDone(false), 1600)
        })
      }}
    >
      {done ? <Check aria-hidden /> : <Icon aria-hidden />}
      {name}
    </button>
  )
}

/** Every light that is on, by room, to find and switch off. */
export function OnPanel({ rooms, actions, onClose, onRoom }: { rooms: RoomState[]; actions: LightActions; onClose: () => void; onRoom: (id: string) => void }) {
  const lit = rooms.filter((state) => state.on.length > 0)
  return (
    <section className="lights-panel lights-glass" aria-label="Lights that are on">
      <header className="lights-panel-head">
        <span className="lights-panel-dot" aria-hidden />
        <div>
          <h2>Lights on</h2>
          <p>{lit.length > 0 ? `${lit.reduce((sum, state) => sum + state.on.length, 0)} in ${lit.length} ${lit.length === 1 ? 'place' : 'places'}` : 'None'}</p>
        </div>
        <button type="button" className="lights-panel-close" onClick={onClose} aria-label="Close">
          <X aria-hidden />
        </button>
      </header>
      {lit.length === 0 && <p className="lights-panel-empty">Every light is off.</p>}
      <ul className="lights-on-list">
        {lit.map((state) => (
          <li key={state.room.id} style={glowStyle(state.colour)}>
            <button type="button" className="lights-on-room" onClick={() => onRoom(state.room.id)}>
              <span className="lights-panel-dot" aria-hidden />
              <strong>{state.room.name}</strong>
              <small>{state.on.map((light) => light.def.name).join(', ')}</small>
            </button>
            <button type="button" className="lights-on-off" onClick={() => void actions.room(state, 'off')} aria-label={`Turn off ${state.room.name}`}>
              <Power aria-hidden />
              Off
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}

/** On phones: one floor at a time, its rooms as chips. Tap a room for its
 * lights; hold to switch them all. */
export function FloorPicker({ floor, onFloor }: { floor: Floor; onFloor: (floor: Floor) => void }) {
  return (
    <div className="lights-floors" role="tablist" aria-label="Floors">
      {floors.map((entry) => (
        <button key={entry.id} type="button" role="tab" aria-selected={entry.id === floor} onClick={() => onFloor(entry.id)}>
          {entry.name}
        </button>
      ))}
    </div>
  )
}

function RoomChip({ state, selected, onTap, onHold }: { state: RoomState; selected: boolean; onTap: () => void; onHold: () => void }) {
  const { handlers, holding } = usePress({ onTap, onHold })
  const lit = state.on.length > 0
  return (
    <button
      type="button"
      className={clsx('lights-chip lights-glass')}
      data-lit={lit}
      data-selected={selected}
      data-holding={holding}
      style={glowStyle(state.colour)}
      aria-label={`${state.room.name}, ${state.on.length} of ${state.lights.length} on. Hold to switch ${lit ? 'off' : 'on'}.`}
      {...handlers}
    >
      <span className="lights-panel-dot" aria-hidden />
      <span>
        <strong>{state.room.name}</strong>
        <small>{lit ? `${state.on.length} of ${state.lights.length} on` : 'Off'}</small>
      </span>
    </button>
  )
}

export function RoomChips({ rooms, selected, onTap, onHold }: { rooms: RoomState[]; selected: string | undefined; onTap: (id: string) => void; onHold: (id: string) => void }) {
  return (
    <div className="lights-chips">
      {rooms.map((state) => (
        <RoomChip key={state.room.id} state={state} selected={selected === state.room.id} onTap={() => onTap(state.room.id)} onHold={() => onHold(state.room.id)} />
      ))}
    </div>
  )
}
