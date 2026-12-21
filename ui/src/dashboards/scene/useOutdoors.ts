import { useEffect, useMemo, useState } from 'react'
import { useSearchParams } from 'react-router-dom'
import { useForecast } from '../../home/forecast'
import { useEntity } from '../../home/hooks'
import type { ForecastEntry } from '../../home/media'
import { numberAttr, stringAttr } from '../../home/tiles/entity'
import type { Entity } from '../../home/types'
import { hoursAhead, today } from './conditions'
import { conditionsOf, kilometresPerHour, pretendSun, previewMinutes, skyColours, type Conditions, type SunPosition } from './sky'

/** The time, every 30 seconds. */
export function useClock() {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 30000)
    return () => clearInterval(timer)
  }, [])
  return now
}

export function useReducedMotion() {
  const [reduced, setReduced] = useState(() => window.matchMedia('(prefers-reduced-motion: reduce)').matches)
  useEffect(() => {
    const query = window.matchMedia('(prefers-reduced-motion: reduce)')
    const onChange = () => setReduced(query.matches)
    query.addEventListener('change', onChange)
    return () => query.removeEventListener('change', onChange)
  }, [])
  return reduced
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

export interface Outdoors {
  now: Date
  /** The time of day the scene shows: now, or a preview's ?time= today. */
  sceneTime: Date
  reducedMotion: boolean
  /** The weather condition, such as snowy. */
  condition: string | undefined
  conditions: Conditions
  /** The outside temperature, in unit. */
  outside: number | undefined
  unit: string
  windSpeed: number | undefined
  windUnit: string | undefined
  /** Whole km/h, so a scene redraws for weather, not for every gust. */
  wind: number
  sun: SunPosition
  daytime: boolean
  isDay: (at: Date) => boolean
  /** Next sunrise and sunset, when Home Assistant knows them. */
  nextRising: Date | undefined
  nextSetting: Date | undefined
  snowCover: boolean
  /** A bright sky, under which glass darkens to keep white text legible. */
  bright: boolean
  day: ForecastEntry | undefined
  upcoming: ForecastEntry[]
  feelsLike: number | undefined
  /** Whether the time of day is a preview's, from ?time=. */
  previewing: boolean
}

/**
 * The outdoors as a scene dashboard draws it: the sun, the weather, and its
 * forecast, live. A page can pretend with ?weather= (a Home Assistant
 * condition, such as snowy), ?time=HH:MM, ?temp= (in the weather's unit),
 * and ?wind= (in its unit).
 */
export function useOutdoors(weatherId: string, sunId = 'sun.sun'): Outdoors {
  const [search] = useSearchParams()
  const now = useClock()
  const reducedMotion = useReducedMotion()
  const weather = useEntity(weatherId)
  const sunEntity = useEntity(sunId)
  const daily = useForecast(weatherId, 'daily')
  const hourly = useForecast(weatherId, 'hourly')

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

  const sun = sunPosition(sunEntity, previewTime, now)
  const conditions = useMemo(() => conditionsOf(condition), [condition])
  const isDay = useMemo(() => daylight(sunEntity), [sunEntity])
  const upcoming = hoursAhead(hourly, now, 6)
  const time = (name: string) => {
    const at = Date.parse(stringAttr(sunEntity, name) ?? '')
    return Number.isFinite(at) ? new Date(at) : undefined
  }
  let sceneTime = now
  if (previewTime !== undefined) {
    sceneTime = new Date(now)
    sceneTime.setHours(Math.floor(previewTime / 60), previewTime % 60, 0, 0)
  }
  return {
    now,
    sceneTime,
    reducedMotion,
    condition,
    conditions,
    outside,
    unit,
    windSpeed,
    windUnit,
    wind: Math.round(kilometresPerHour(windSpeed, windUnit)),
    sun,
    daytime: previewTime !== undefined || !sunEntity ? sun.elevation > -0.8 : sunEntity.state === 'above_horizon',
    isDay,
    nextRising: time('next_rising'),
    nextSetting: time('next_setting'),
    snowCover: conditions.snow > 0 || conditions.hail > 0 || (outside !== undefined && celsius(outside, unit) <= 0),
    bright: skyColours(sun.elevation, conditions.overcast).light > 0.45,
    day: today(daily, now),
    upcoming,
    feelsLike: upcoming[0]?.apparent_temperature ?? numberAttr(weather, 'apparent_temperature'),
    previewing: previewTime !== undefined,
  }
}
