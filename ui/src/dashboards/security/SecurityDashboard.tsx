import { useCallback, useEffect, useRef, useState, type PointerEvent } from 'react'
import { useSearchParams } from 'react-router-dom'
import { Moon, Plane, Sunset } from 'lucide-react'
import DashboardShell from '../../home/components/DashboardShell'
import { useActivity } from '../../home/activity'
import { useEntity } from '../../home/hooks'
import { wakeScreen } from '../../home/kiosk/options'
import { Header } from '../scene/Header'
import { SceneSwitcher } from '../scene/Switcher'
import { useLayout } from '../scene/layout'
import { skyColours, smoothstep } from '../scene/sky'
import { SkyBackdrop, SkyWeather } from '../scene/SkyLayers'
import { useOutdoors } from '../scene/useOutdoors'
import { WeatherReadout } from '../scene/Weather'
import { ActivityList } from './Activity'
import { CameraStrip, CameraViewer } from './Cameras'
import { Badges, EntryList, Hazards, Notices, Status, type Notice } from './Controls'
import Property from './Property'
import { activeCameras, infrared, openPhrase, summary, useSecurity } from './securityState'
import { activitySources, alarms, cameras, doorbell, entries, SUN, WEATHER } from './site'
import './security.css'

type Tab = 'entries' | 'cameras' | 'activity'
const tabs: { id: Tab; label: string }[] = [
  { id: 'entries', label: 'Ways in' },
  { id: 'cameras', label: 'Cameras' },
  { id: 'activity', label: 'Activity' },
]

const activityIds = [...activitySources, ...entries.map((entry) => entry.entity), ...alarms.map((alarm) => alarm.entity)]

const minutesOfDay = (at: Date) => at.getHours() * 60 + at.getMinutes()

/**
 * A ring of the doorbell since the page opened, until it is dismissed: the
 * key of the ring, or undefined. ?ring pretends one, for previews.
 */
function useDoorbell(): [string | undefined, () => void] {
  const [search] = useSearchParams()
  const event = useEntity(doorbell.event)
  const sensor = useEntity(doorbell.sensor)
  const [openedAt] = useState(() => Date.now())
  const [dismissed, setDismissed] = useState<string>()
  let key: string | undefined
  const rang = Date.parse(event?.state ?? '')
  const pressed = sensor?.state === 'on' ? Date.parse(sensor.last_changed) : Number.NaN
  if (search.has('ring')) key = 'preview'
  else if (Number.isFinite(rang) && rang > openedAt) key = event?.state
  else if (Number.isFinite(pressed) && pressed > openedAt) key = sensor?.last_changed
  const ringing = key !== undefined && key !== dismissed ? key : undefined
  const dismiss = useCallback(() => setDismissed(key), [key])
  return [ringing, dismiss]
}

/**
 * Security: the property from the street under a sky that follows the
 * weather and the time of day, its colours set by the state of the alarms,
 * locks, doors and windows. A dome stands over it while an alarm is set.
 * Read only: nothing here unlocks, opens, or disarms.
 *
 * Try ?demo&time=22:30&state=away; see demo.ts for the states.
 */
export default function SecurityDashboard() {
  const outdoors = useOutdoors(WEATHER, SUN)
  const { now, sceneTime, reducedMotion, conditions } = outdoors
  const layout = useLayout()
  const compact = layout === 'compact'
  const sky = skyColours(outdoors.sun.elevation, conditions.overcast)
  const night = 1 - smoothstep(-8, 2, outdoors.sun.elevation)
  const security = useSecurity(night > 0.5)
  const { changes, failed } = useActivity(activityIds)
  const [selected, setSelected] = useState<string>()
  const [viewing, setViewing] = useState<string>()
  const [tab, setTab] = useState<Tab>('entries')
  const [ring, dismissRing] = useDoorbell()

  const active = activeCameras(security.cameraStates, now.getTime())
  const ir = (camera: (typeof cameras)[number]) => infrared(camera, security.cameraStates, night)
  const { title, detail } = summary(security)

  // A ring wakes a dimmed wall tablet.
  useEffect(() => {
    if (ring) wakeScreen()
  }, [ring])

  const select = (id: string) => {
    setSelected((current) => (current === id ? undefined : id))
    if (compact) setTab('entries')
  }
  const closeViewer = useCallback(() => setViewing(undefined), [])

  const notices: Notice[] = []
  if (outdoors.nextSetting) {
    // From 20 minutes before sunset until 90 after: what is still open.
    const toSunset = minutesOfDay(outdoors.nextSetting) - minutesOfDay(sceneTime)
    if (toSunset <= 20 && toSunset >= -90) {
      const open = security.entries.filter((entry) => entry.open && entry.tone !== 'off')
      const when = toSunset > 0 ? `Sunset in ${toSunset} min` : 'Getting dark'
      notices.push({
        id: 'dusk',
        icon: Sunset,
        text: open.length > 0 ? `${when} · ${open.map(openPhrase).join(', ')}` : `${when} · all locked up`,
        tone: open.length > 0 ? 'warn' : 'ok',
      })
    }
  }
  const anyoneHome = security.people.some((person) => person.home)
  if (security.mode === 'disarmed' && !anyoneHome && security.people.length > 0) {
    notices.push({ id: 'away', icon: Plane, text: 'Everyone’s out, and the alarm is off', tone: 'warn' })
  }
  const hour = sceneTime.getHours()
  if (security.mode === 'disarmed' && anyoneHome && (hour >= 22 || hour < 5)) {
    notices.push({ id: 'late', icon: Moon, text: 'It’s late, and the alarm is off', tone: 'info' })
  }

  // On phones, swipe the panel under the property for the next tab.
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
          const at = tabs.findIndex((entry) => entry.id === tab)
          setTab(tabs[Math.min(tabs.length - 1, Math.max(0, at + (dx < 0 ? 1 : -1)))].id)
        },
      }
    : {}

  const entryList = <EntryList entries={security.entries} selected={selected} now={now} onSelect={select} />
  const activity = <ActivityList changes={changes} failed={failed} now={now} limit={compact ? 30 : 14} />
  const strip = <CameraStrip cameras={cameras} active={active} ir={ir} onOpen={setViewing} />
  const viewed = cameras.find((camera) => camera.id === viewing)
  const bell = cameras.find((camera) => camera.id === 'doorbell')

  return (
    <DashboardShell className="security-dash">
      <div className="security scene-with-switcher" data-level={security.level} data-bright={outdoors.bright} data-layout={layout} data-night={night > 0.5}>
        <SceneSwitcher current="security" />
        <div className="security-sky" aria-hidden>
          <SkyBackdrop sun={outdoors.sun} conditions={conditions} wind={outdoors.wind} now={now} reducedMotion={reducedMotion} />
          <div className="security-tint" />
        </div>
        <div className="security-layout">
          <div className="security-area-header">
            <Header title="Security" now={now} />
          </div>
          <div className="security-area-weather">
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
          </div>
          <div className="security-area-status">
            <Status security={security} title={title} detail={detail} />
            <Badges security={security} />
            <Hazards hazards={security.hazards} />
            <Notices notices={notices} />
          </div>
          <div className="security-stage">
            <Property
              entries={security.entries}
              dome={security.level === 'offline' ? 'offline' : security.mode === 'disarmed' ? undefined : security.mode}
              sky={sky}
              night={night}
              snowCover={outdoors.snowCover}
              occupied={anyoneHome}
              active={active}
              selected={selected}
              labels={!compact}
              still={reducedMotion}
              onEntry={select}
              onCamera={setViewing}
            />
          </div>
          {compact ? (
            <div className="security-area-tabs">
              <div className="security-tabs" role="tablist" aria-label="Show">
                {tabs.map((entry) => (
                  <button
                    key={entry.id}
                    type="button"
                    role="tab"
                    id={`security-tab-${entry.id}`}
                    aria-selected={tab === entry.id}
                    aria-controls="security-tab-panel"
                    onClick={() => setTab(entry.id)}
                  >
                    {entry.label}
                  </button>
                ))}
              </div>
              <div className="security-tab-panel" id="security-tab-panel" role="tabpanel" aria-labelledby={`security-tab-${tab}`} {...swipeHandlers}>
                {tab === 'entries' && entryList}
                {tab === 'cameras' && strip}
                {tab === 'activity' && activity}
              </div>
            </div>
          ) : (
            <>
              <div className="security-side">
                <div className="security-area-entries">{entryList}</div>
                <div className="security-area-activity">{activity}</div>
              </div>
              <div className="security-area-cameras">{strip}</div>
            </>
          )}
        </div>
        <div className="security-front" aria-hidden>
          <SkyWeather sun={outdoors.sun} conditions={conditions} wind={outdoors.wind} reducedMotion={reducedMotion} />
        </div>
      </div>
      {ring && bell ? (
        <CameraViewer key={ring} camera={bell} ir={ir(bell)} ring onClose={dismissRing} />
      ) : (
        viewed && <CameraViewer camera={viewed} ir={ir(viewed)} onClose={closeViewer} />
      )}
    </DashboardShell>
  )
}
