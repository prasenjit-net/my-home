import { Fragment, useState } from 'react'
import DashboardShell from '../../home/components/DashboardShell'
import { Header } from '../scene/Header'
import { SceneSwitcher } from '../scene/Switcher'
import { useLayout } from '../scene/layout'
import { useOutdoors } from '../scene/useOutdoors'
import { HourlyStrip, WeatherReadout } from '../scene/Weather'
import Carousel from './Carousel'
import { ModeOrbs, StatusPill, TargetBubble, ZoneCapsule, ZoneTray } from './Controls'
import Dial from './Dial'
import Scene from './Scene'
import { INDOOR_HUMIDITY, OUTDOOR_HUMIDITY, SUN, WEATHER, useSetpoint, useZones, zones, type ZoneState } from './zones'
import './climate.css'

const ZONE_KEY = 'my-home.climate.zone'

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

/**
 * Climate: the home's heating and cooling against a sky that follows the
 * weather, the time of day, and the thermostats themselves. Not a grid of
 * tiles: one scene, with the controls placed for each shape of screen.
 *
 * Try any weather with ?demo&weather=snowy&time=18:30: see useOutdoors.
 */
export default function ClimateDashboard() {
  const outdoors = useOutdoors(WEATHER, SUN)
  const { now, reducedMotion, conditions, wind } = outdoors
  const states = useZones(zones)
  const [selected, select] = useSelectedZone()
  const layout = useLayout()
  const twin = layout === 'twin'

  const current = states.find((state) => state.zone.id === selected) ?? states[0]
  const dials = states.filter((state) => state.zone.twin === 'dial').slice(0, 2)
  const capsules = states.filter((state) => !dials.includes(state))

  return (
    <DashboardShell className="climate-dash">
      <div className="climate scene-with-switcher" data-bright={outdoors.bright}>
        <SceneSwitcher current="climate" />
        <Scene
          sun={outdoors.sun}
          conditions={conditions}
          wind={wind}
          snowCover={outdoors.snowCover}
          now={now}
          zones={states}
          centred={twin}
          reducedMotion={reducedMotion}
        />
        <div className="climate-layout" data-layout={layout}>
          <div className="climate-area-header">
            <Header title="Climate" now={now} />
          </div>
          <div className="climate-area-weather">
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
            {twin && <HourlyStrip hours={outdoors.upcoming} now={now} isDay={outdoors.isDay} />}
          </div>
          {!twin && (
            <div className="climate-area-hours">
              <HourlyStrip hours={outdoors.upcoming} now={now} isDay={outdoors.isDay} />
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
