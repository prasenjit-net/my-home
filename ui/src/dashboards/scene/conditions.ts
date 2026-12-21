/** Weather conditions and forecasts, as the climate dashboard shows them. */
import {
  Cloud,
  CloudDrizzle,
  CloudFog,
  CloudHail,
  CloudLightning,
  CloudMoon,
  CloudMoonRain,
  CloudRain,
  CloudSnow,
  CloudSun,
  CloudSunRain,
  Moon,
  Sun,
  Wind,
  type LucideIcon,
} from 'lucide-react'
import type { ForecastEntry } from '../../home/media'

const labels: Record<string, string> = {
  'clear-night': 'Clear sky',
  sunny: 'Sunny',
  partlycloudy: 'Partly cloudy',
  cloudy: 'Cloudy',
  fog: 'Fog',
  rainy: 'Rain',
  pouring: 'Heavy rain',
  snowy: 'Snow',
  'snowy-rainy': 'Sleet',
  hail: 'Hail',
  lightning: 'Thunderstorms',
  'lightning-rainy': 'Thunderstorms',
  windy: 'Windy',
  'windy-variant': 'Windy',
  exceptional: 'Unusual weather',
}

export const conditionLabel = (condition: string | undefined) => (condition ? (labels[condition] ?? condition) : 'No weather')

/** Each condition's icon by day and by night. */
export const conditionIcons: Record<string, [LucideIcon, LucideIcon]> = {
  'clear-night': [Moon, Moon],
  sunny: [Sun, Moon],
  partlycloudy: [CloudSun, CloudMoon],
  cloudy: [Cloud, Cloud],
  fog: [CloudFog, CloudFog],
  rainy: [CloudSunRain, CloudMoonRain],
  pouring: [CloudRain, CloudRain],
  snowy: [CloudSnow, CloudSnow],
  'snowy-rainy': [CloudDrizzle, CloudDrizzle],
  hail: [CloudHail, CloudHail],
  lightning: [CloudLightning, CloudLightning],
  'lightning-rainy': [CloudLightning, CloudLightning],
  windy: [Wind, Wind],
  'windy-variant': [Wind, Wind],
}

export const fallbackIcons: [LucideIcon, LucideIcon] = [Cloud, Cloud]

/** The local date of a moment, as YYYY-MM-DD. */
const localDay = (at: Date) => `${at.getFullYear()}-${String(at.getMonth() + 1).padStart(2, '0')}-${String(at.getDate()).padStart(2, '0')}`

/** Today's entry of a daily forecast. Integrations date a day differently,
 * some at midnight UTC, so compare the date as written. */
export function today(daily: ForecastEntry[], now: Date) {
  const day = localDay(now)
  return daily.find((entry) => entry.datetime.slice(0, 10) === day) ?? daily[0]
}

/** The hours still ahead, from the one under way. */
export function hoursAhead(hourly: ForecastEntry[], now: Date, count: number) {
  const from = now.getTime() - 3600000
  return hourly.filter((entry) => Date.parse(entry.datetime) > from).slice(0, count)
}

