import { Fragment, useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import DashboardShell from '../../home/components/DashboardShell'
import { useForecast } from '../../home/forecast'
import { useEntity } from '../../home/hooks'
import { numberAttr, stringAttr } from '../../home/tiles/entity'
import type { Entity } from '../../home/types'
import Carousel from './Carousel'
import { Header, ModeOrbs, StatusPill, TargetBubble, ZoneCapsule, ZoneTray } from './Controls'
import Dial from './Dial'
import { useLayout } from './layout'
import Scene from './Scene'
import { conditionsOf, kilometresPerHour, pretendSun, previewMinutes, skyColours, type SunPosition } from './sky'
import { HourlyStrip, WeatherReadout } from './Weather'
import { hoursAhead, today } from './conditions'
import { INDOOR_HUMIDITY, OUTDOOR_HUMIDITY, SUN, WEATHER, useSetpoint, useZones, zones, type ZoneState } from './zones'
import './climate.css'

const ZONE_KEY = 'my-home.climate.zone'

/** The time, on the minute and every 30 seconds between. */
function useClock() {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 30000)
    return () => clearInterval(timer)
  }, [])
  return now
}

function useReducedMotion() {
  const [reduced, setReduced] = useState(() => window.matchMedia('(prefers-reduced-motion: reduce)').matches)
  useEffect(() => {
    const query = window.matchMedia('(prefers-reduced-motion: reduce)')
    const onChange = () => setReduced(query.matches)
    query.addEventListener('change', onChange)
    return () => query.removeEventListener('change', onChange)
  }, [])
  return reduced
}

/** The zone on the dial, remembered on this screen. */
function useSelectedZone(): [string, (id: string) => void] {
  const [selected, setSelected] = useState(() => {
    const saved = localStorage.getItem(ZONE_KEY)
    return zones.some((zone) => zone.id === saved) ? saved! : zones[0].id
  })
  const select = (id: string) => {
    setSelected(id)
    localStorage.setItem(ZONE_KEY, id)
  }
  return [selected, select]
}

const minutesOfDay = (at: Date) => at.getHours() * 60 + at.getMinutes()

/** The sun's place: from sun.sun, or a stand-in for previews and homes
 * without it. */
function sunPosition(sun: Entity | undefined, previewTime: number | undefined, now: Date): SunPosition {
  if (previewTime !== undefined) return pretendSun(previewTime)
  const elevation = numberAttr(sun, 'elevation')
  const azimuth = numberAttr(sun, 'azimuth')
  return elevation !== undefined && azimuth !== undefined ? { elevation, azimuth } : pretendSun(minutesOfDay(now))
}

/** Whether a moment is in daylight, from sun.sun's next sunrise and sunset,
 * which fall at about the same time each day. */
function daylight(sun: Entity | undefined) {
  const rising = Date.parse(stringAttr(sun, 'next_rising') ?? '')
  const setting = Date.parse(stringAttr(sun, 'next_setting') ?? '')
  const from = Number.isFinite(rising) ? minutesOfDay(new Date(rising)) : 7 * 60
  const to = Number.isFinite(setting) ? minutesOfDay(new Date(setting)) : 17 * 60
  return (at: Date) => {
    const minutes = minutesOfDay(at)
    return from < to ? minutes >= from && minutes < to : minutes >= from || minutes < to
  }
}

const celsius = (value: number, unit: string) => (unit.includes('F') ? ((value - 32) * 5) / 9 : value)

/**
 * Climate: the home's heating and cooling against a sky that follows the
 * weather, the time of day, and the thermostats themselves. Not a grid of
 * tiles: one scene, with the controls placed for each shape of screen.
 *
 * Try any weather with ?demo&weather=snowy&time=18:30, plus temp= (outside,
 * in the weather's unit) and wind= (in its unit). See sky.ts for the
 * conditions.
 */
export default function ClimateDashboard() {
  const [search] = useSearchParams()
  const now = useClock()
  const reducedMotion = useReducedMotion()
  const weather = useEntity(WEATHER)
  const sun = useEntity(SUN)
  const states = useZones(zones)
  const [selected, select] = useSelectedZone()
  const daily = useForecast(WEATHER, 'daily')
  const hourly = useForecast(WEATHER, 'hourly')
  const layout = useLayout()
  const twin = layout === 'twin'

  const previewTime = previewMinutes(search.get('time'))
  const previewNumber = (name: string) => {
    const value = search.get(name)
    return value !== null && value.trim() !== '' && Number.isFinite(Number(value)) ? Number(value) : undefined
  }
  const condition = search.get('weather') ?? weather?.state
  const unit = stringAttr(weather, 'temperature_unit') ?? '°C'
  const outside = previewNumber('temp') ?? numberAttr(weather, 'temperature')
  const windUnit = stringAttr(weather, 'wind_speed_unit')
  const windSpeed = previewNumber('wind') ?? numberAttr(weather, 'wind_speed')
  const wind = kilometresPerHour(windSpeed, windUnit)

  const position = sunPosition(sun, previewTime, now)
  const conditions = useMemo(() => conditionsOf(condition), [condition])
  const snowCover = conditions.snow > 0 || conditions.hail > 0 || (outside !== undefined && celsius(outside, unit) <= 0)
  const isDay = useMemo(() => daylight(sun), [sun])
  const daytime = previewTime !== undefined || !sun ? position.elevation > -0.8 : sun.state === 'above_horizon'
  const upcoming = hoursAhead(hourly, now, 6)
  const feelsLike = upcoming[0]?.apparent_temperature ?? numberAttr(weather, 'apparent_temperature')

  // Under a bright sky the glass darkens, to keep white text legible.
  const bright = skyColours(position.elevation, conditions.overcast).light > 0.45
  const current = states.find((state) => state.zone.id === selected) ?? states[0]
  const dials = states.filter((state) => state.zone.twin === 'dial').slice(0, 2)
  const capsules = states.filter((state) => !dials.includes(state))
  // Whole degrees, so the scene redraws for weather, not for every gust.
  const sceneWind = Math.round(wind)

  return (
    <DashboardShell className="climate-dash">
      <div className="climate" data-bright={bright}>
        <Scene
          sun={position}
          conditions={conditions}
          wind={sceneWind}
          snowCover={snowCover}
          now={now}
          zones={states}
          centred={twin}
          reducedMotion={reducedMotion}
        />
        <div className="climate-layout" data-layout={layout}>
          <div className="climate-area-header">
            <Header now={now} />
          </div>
          <div className="climate-area-weather">
            <WeatherReadout
              condition={condition}
              temperature={outside}
              unit={unit}
              daytime={daytime}
              day={today(daily, now)}
              feelsLike={feelsLike}
              wind={windSpeed}
              windUnit={windUnit}
            />
            {twin && <HourlyStrip hours={upcoming} now={now} isDay={isDay} />}
          </div>
          {!twin && (
            <div className="climate-area-hours">
              <HourlyStrip hours={upcoming} now={now} isDay={isDay} />
            </div>
          )}
          <div className="climate-area-status">
            <StatusPill states={states} outdoorHumidity={OUTDOOR_HUMIDITY} indoorHumidity={INDOOR_HUMIDITY} />
          </div>
          {twin ? (
            <>
              {/* Both thermostats side by side, the house between them. */}
              {dials.map((state, index) => (
                <Fragment key={state.zone.id}>
                  <div className={`climate-area-dial${index}`}>
                    <Thermostat state={state} side={index === 0 ? 'right' : 'left'} />
                  </div>
                  <div className={`climate-area-modes${index}`}>
                    <ModeOrbs state={state} small />
                  </div>
                </Fragment>
              ))}
              <div className="climate-area-capsules">
                {capsules.map((state) => (
                  <ZoneCapsule key={state.zone.id} state={state} />
                ))}
              </div>
            </>
          ) : (
            <>
              {/* One zone at a time: swipe, or choose it in the tray. */}
              <div className="climate-area-dial">
                <Carousel states={states} selected={current.zone.id} onSelect={select} slide={(state) => <Thermostat state={state} side="right" />} />
              </div>
              <div className="climate-area-modes">
                <ModeOrbs state={current} />
              </div>
              <div className="climate-area-zones">
                <ZoneTray states={states} selected={current.zone.id} onSelect={select} />
              </div>
            </>
          )}
        </div>
      </div>
    </DashboardShell>
  )
}

/** The dial and its Target bubble, for one zone. side is where the bubble
 * floats. */
function Thermostat({ state, side }: { state: ZoneState; side: 'left' | 'right' }) {
  const setpoint = useSetpoint(state)
  return (
    <div className="climate-thermostat" data-side={side}>
      <Dial state={state} setpoint={setpoint} />
      <TargetBubble state={state} value={setpoint.shown} changing={setpoint.dirty} />
    </div>
  )
}
