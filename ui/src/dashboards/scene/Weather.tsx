import { Wind } from 'lucide-react'
import { formatNumber } from '../../home/tiles/entity'
import type { ForecastEntry } from '../../home/media'
import { conditionIcons, conditionLabel, fallbackIcons } from './conditions'
import './scene.css'

const hourFormat = new Intl.DateTimeFormat(undefined, { hour: 'numeric' })

interface WeatherProps {
  condition: string | undefined
  temperature: number | undefined
  unit: string
  daytime: boolean
  day: ForecastEntry | undefined
  feelsLike: number | undefined
  wind: number | undefined
  windUnit: string | undefined
}

/** The weather, large and bare against the sky. */
export function WeatherReadout({ condition, temperature, unit, daytime, day, feelsLike, wind, windUnit }: WeatherProps) {
  const Icon = (conditionIcons[condition ?? ''] ?? fallbackIcons)[daytime ? 0 : 1]
  const symbol = unit.replace('°', '')
  return (
    <section className="scene-weather" aria-label="Weather">
      <Icon className="scene-weather-icon" data-condition={condition} aria-hidden />
      <div className="scene-weather-now">
        <p className="scene-weather-temperature">
          {temperature !== undefined ? formatNumber(temperature, 0) : '–'}
          <span className="scene-weather-unit">°{symbol}</span>
        </p>
        <p className="scene-weather-label">{conditionLabel(condition)}</p>
      </div>
      {(day?.temperature !== undefined || day?.templow !== undefined) && (
        <dl className="scene-weather-range">
          {day.temperature !== undefined && (
            <div>
              <dt>H</dt>
              <dd>{formatNumber(day.temperature, 0)}°</dd>
            </div>
          )}
          {day.templow !== undefined && (
            <div>
              <dt>L</dt>
              <dd>{formatNumber(day.templow, 0)}°</dd>
            </div>
          )}
        </dl>
      )}
      {(feelsLike !== undefined || wind !== undefined) && (
        <p className="scene-weather-extra">
          {feelsLike !== undefined && <span>Feels like {formatNumber(feelsLike, 0)}°</span>}
          {wind !== undefined && (
            <span>
              <Wind aria-hidden />
              {formatNumber(wind, 0)} {windUnit ?? 'km/h'}
            </span>
          )}
        </p>
      )}
    </section>
  )
}

/** The next few hours, small, under the weather. */
export function HourlyStrip({ hours, now, isDay }: { hours: ForecastEntry[]; now: Date; isDay: (at: Date) => boolean }) {
  if (hours.length === 0) return null
  return (
    <ol className="scene-hours" aria-label="The next hours">
      {hours.map((entry, index) => {
        const at = new Date(entry.datetime)
        const Icon = (conditionIcons[entry.condition ?? ''] ?? fallbackIcons)[(entry.is_daytime ?? isDay(at)) ? 0 : 1]
        return (
          <li key={entry.datetime}>
            <span className="scene-hours-time">{index === 0 && at <= now ? 'Now' : hourFormat.format(at)}</span>
            <Icon aria-label={conditionLabel(entry.condition)} />
            <span className="scene-hours-temperature">{entry.temperature !== undefined ? `${formatNumber(entry.temperature, 0)}°` : '–'}</span>
            {entry.precipitation_probability !== undefined && entry.precipitation_probability >= 20 && (
              <span className="scene-hours-chance">{formatNumber(entry.precipitation_probability, 0)}%</span>
            )}
          </li>
        )
      })}
    </ol>
  )
}
