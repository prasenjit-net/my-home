import { useEffect, useMemo, useRef, useState, type PointerEvent } from 'react'
import { Sunrise, Sunset, UserX } from 'lucide-react'
import DashboardShell from '../../home/components/DashboardShell'
import { useEntities, useEntity } from '../../home/hooks'
import { Header } from '../scene/Header'
import { SceneSwitcher } from '../scene/Switcher'
import { useLayout } from '../scene/layout'
import { skyColours, smoothstep } from '../scene/sky'
import { SkyBackdrop, SkyWeather } from '../scene/SkyLayers'
import { useOutdoors } from '../scene/useOutdoors'
import { HourlyStrip, WeatherReadout } from '../scene/Weather'
import { FloorPicker, Nudges, OnPanel, RoomChips, RoomPanel, Shortcuts, StatusPill, type Nudge } from './Controls'
import House from './House'
import { useLightActions, useRooms } from './lightState'
import { floors, OFFICE_PRESENCE, SUN, WEATHER, type Floor } from './rooms'
import { shortcuts, shortcutsNow, watched } from './shortcuts'
import './lights.css'

const FLOOR_KEY = 'my-home.lights.floor'

type Panel = { kind: 'room'; id: string } | { kind: 'on' } | null

/** The floor in view on a phone, remembered on this screen. */
function useFloor(): [Floor, (floor: Floor) => void] {
  const [floor, setFloor] = useState<Floor>(() => {
    const saved = localStorage.getItem(FLOOR_KEY)
    return floors.some((entry) => entry.id === saved) ? (saved as Floor) : 'downstairs'
  })
  const choose = (next: Floor) => {
    setFloor(next)
    localStorage.setItem(FLOOR_KEY, next)
  }
  return [floor, choose]
}

const minutesOfDay = (at: Date) => at.getHours() * 60 + at.getMinutes()
const timeFormat = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' })

function duration(minutes: number) {
  const hours = Math.floor(minutes / 60)
  const rest = Math.round(minutes % 60)
  return hours > 0 ? `${hours} h ${rest} min` : `${rest} min`
}

/** The next sunset or sunrise, on the clock of the scene's time of day. */
function sunLine(sceneTime: Date, rising: Date | undefined, setting: Date | undefined) {
  if (!rising || !setting) return undefined
  const now = minutesOfDay(sceneTime)
  const rise = minutesOfDay(rising)
  const set = minutesOfDay(setting)
  if (now >= rise && now < set) {
    const left = set - now
    return { icon: Sunset, text: left <= 180 ? `Sunset in ${duration(left)}` : `Sunset ${timeFormat.format(setting)}`, toSunset: left }
  }
  return { icon: Sunrise, text: `Sunrise ${timeFormat.format(rising)}`, toSunset: set - now }
}

/**
 * Lights: the house drawn as one glass-fronted cutaway, each room lit by its
 * own lights in their real colours and brightness, under a sky that follows
 * the weather and the time of day. Tap a room for its lights and scenes;
 * hold it to switch them all.
 *
 * Try ?demo&time=19:30&weather=snowy: see useOutdoors.
 */
export default function LightsDashboard() {
  const outdoors = useOutdoors(WEATHER, SUN)
  const { now, sceneTime, reducedMotion, conditions } = outdoors
  const rooms = useRooms()
  const actions = useLightActions()
  const layout = useLayout()
  const compact = layout === 'compact'
  const [panel, setPanel] = useState<Panel>(null)
  const [floor, setFloor] = useFloor()
  const watchedStates = useEntities(watched)
  const presence = useEntity(OFFICE_PRESENCE)

  const sky = skyColours(outdoors.sun.elevation, conditions.overcast)
  const night = 1 - smoothstep(-8, 2, outdoors.sun.elevation)
  const sun = sunLine(sceneTime, outdoors.nextRising, outdoors.nextSetting)

  const entries = useMemo(() => {
    const on = new Set(watched.filter((_, index) => watchedStates[index]?.state === 'on'))
    return shortcutsNow((entity) => on.has(entity), sceneTime, outdoors.nextSetting)
  }, [watchedStates, sceneTime, outdoors.nextSetting])

  const selected = panel?.kind === 'room' ? panel.id : undefined
  const selectedState = rooms.find((state) => state.room.id === selected)

  // Escape closes the panel.
  useEffect(() => {
    if (!panel) return
    const onKey = (event: KeyboardEvent) => event.key === 'Escape' && setPanel(null)
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [panel])

  const openRoom = (id: string) => setPanel((current) => (current?.kind === 'room' && current.id === id ? null : { kind: 'room', id }))
  const holdRoom = (id: string) => {
    const state = rooms.find((entry) => entry.room.id === id)
    if (state) void actions.room(state)
  }

  const nudges: Nudge[] = []
  const outside = rooms.find((state) => state.room.id === 'outside')
  const outdoorShortcut = shortcuts.find((shortcut) => shortcut.id === 'outdoor')
  const outsideDark = outdoorShortcut?.off?.watch.every((entity) => outside?.lights.find((light) => light.def.entity === entity)?.on !== true)
  // Around sunset, from 20 minutes before until 90 after, with the outside
  // lights off.
  if (outdoorShortcut && outsideDark && sun && sun.toSunset <= 20 && sun.toSunset >= -90) {
    nudges.push({
      id: 'dusk',
      icon: Sunset,
      text: sun.toSunset > 0 ? `Sunset in ${duration(sun.toSunset)}` : 'It’s dark outside',
      action: 'Outside on',
      run: () => actions.run(outdoorShortcut.way.call),
    })
  }
  const office = rooms.find((state) => state.room.id === 'office')
  if (office && office.on.length > 0 && presence?.state === 'off') {
    nudges.push({
      id: 'empty-office',
      icon: UserX,
      text: `Office lights on, nobody there`,
      action: 'Turn off',
      run: () => actions.room(office, 'off'),
    })
  }

  // On phones, swipe the house sideways for the next floor.
  const swipe = useRef<{ x: number; y: number } | null>(null)
  const swipeHandlers = compact
    ? {
        onPointerDown: (event: PointerEvent) => {
          swipe.current = { x: event.clientX, y: event.clientY }
        },
        onPointerUp: (event: PointerEvent) => {
          const from = swipe.current
          swipe.current = null
          if (!from) return
          const dx = event.clientX - from.x
          if (Math.abs(dx) < 50 || Math.abs(dx) < Math.abs(event.clientY - from.y) * 1.5) return
          const at = floors.findIndex((entry) => entry.id === floor)
          const next = floors[Math.min(floors.length - 1, Math.max(0, at + (dx < 0 ? 1 : -1)))]
          setFloor(next.id)
        },
      }
    : {}

  const weather = (
    <WeatherReadout
      condition={outdoors.condition}
      temperature={outdoors.outside}
      unit={outdoors.unit}
      daytime={outdoors.daytime}
      day={outdoors.day}
      feelsLike={outdoors.feelsLike}
      wind={outdoors.windSpeed}
      windUnit={outdoors.windUnit}
    />
  )

  return (
    <DashboardShell className="lights-dash">
      <div className="lights scene-with-switcher" data-bright={outdoors.bright} data-layout={layout} data-panel={panel ? 'open' : 'closed'}>
        <SceneSwitcher current="lights" />
        <div className="lights-sky" aria-hidden>
          <SkyBackdrop sun={outdoors.sun} conditions={conditions} wind={outdoors.wind} now={now} reducedMotion={reducedMotion} />
        </div>
        <div className="lights-layout">
          <div className="lights-area-header">
            <Header title="Lights" now={now}>
              {sun && (
                <span className="lights-sun">
                  <sun.icon aria-hidden />
                  {sun.text}
                </span>
              )}
            </Header>
          </div>
          <div className="lights-area-weather">
            {weather}
            {layout === 'twin' && <HourlyStrip hours={outdoors.upcoming} now={now} isDay={outdoors.isDay} />}
          </div>
          <div className="lights-area-status">
            <StatusPill rooms={rooms} open={panel?.kind === 'on'} onOpen={() => setPanel((current) => (current?.kind === 'on' ? null : { kind: 'on' }))} />
          </div>
          <div className="lights-area-nudges">
            <Nudges nudges={nudges} />
          </div>
          <div className="lights-stage" {...swipeHandlers}>
            <House
              rooms={rooms}
              sky={sky}
              night={night}
              snowCover={outdoors.snowCover}
              selected={selected}
              view={compact ? floor : 'all'}
              labels={!compact}
              still={reducedMotion}
              onTap={openRoom}
              onHold={holdRoom}
            />
          </div>
          {compact && (
            <div className="lights-area-rooms">
              <FloorPicker floor={floor} onFloor={setFloor} />
              <RoomChips rooms={rooms.filter((state) => state.room.floor === floor)} selected={selected} onTap={openRoom} onHold={holdRoom} />
            </div>
          )}
          <div className="lights-area-shortcuts">
            <Shortcuts entries={entries} actions={actions} />
          </div>
          {layout !== 'twin' && (
            <div className="lights-area-hours">
              <HourlyStrip hours={outdoors.upcoming} now={now} isDay={outdoors.isDay} />
            </div>
          )}
        </div>
        <div className="lights-front" aria-hidden>
          <SkyWeather sun={outdoors.sun} conditions={conditions} wind={outdoors.wind} reducedMotion={reducedMotion} />
        </div>
        {panel && (
          <div className="lights-sheet" data-kind={panel.kind}>
            {panel.kind === 'room' && selectedState ? (
              <RoomPanel key={selectedState.room.id} state={selectedState} actions={actions} onClose={() => setPanel(null)} />
            ) : (
              <OnPanel
                rooms={rooms}
                actions={actions}
                onClose={() => setPanel(null)}
                onRoom={(id) => {
                  const room = rooms.find((state) => state.room.id === id)
                  if (room) setFloor(room.room.floor)
                  setPanel({ kind: 'room', id })
                }}
              />
            )}
          </div>
        )}
      </div>
    </DashboardShell>
  )
}
