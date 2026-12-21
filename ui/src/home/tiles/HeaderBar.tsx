import { useEffect, useState, type ReactNode } from 'react'
import { Cloud, CloudFog, CloudLightning, CloudRain, CloudSnow, CloudSun, Moon, Sun, Wind, type LucideIcon } from 'lucide-react'
import clsx from 'clsx'
import { useEntities, useEntity } from '../hooks'
import { pictureUrl } from '../media'
import { formatNumber, nameOf, numberAttr, stringAttr } from './entity'

const weather: Record<string, [string, LucideIcon]> = {
  'clear-night': ['Clear', Moon],
  sunny: ['Sunny', Sun],
  partlycloudy: ['Partly cloudy', CloudSun],
  cloudy: ['Cloudy', Cloud],
  fog: ['Fog', CloudFog],
  rainy: ['Rain', CloudRain],
  pouring: ['Heavy rain', CloudRain],
  snowy: ['Snow', CloudSnow],
  'snowy-rainy': ['Sleet', CloudSnow],
  hail: ['Hail', CloudSnow],
  lightning: ['Storms', CloudLightning],
  'lightning-rainy': ['Storms', CloudLightning],
  windy: ['Windy', Wind],
  'windy-variant': ['Windy', Wind],
  exceptional: ['Unusual weather', Cloud],
}

/** The current time, updated on the minute. */
function useMinute() {
  const [now, setNow] = useState(() => new Date())
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>
    const tick = () => {
      const next = new Date()
      setNow(next)
      timer = setTimeout(tick, 60000 - (next.getSeconds() * 1000 + next.getMilliseconds()) + 50)
    }
    timer = setTimeout(tick, 60000 - (new Date().getSeconds() * 1000 + new Date().getMilliseconds()) + 50)
    return () => clearTimeout(timer)
  }, [])
  return now
}

const greeting = (hour: number) => (hour < 5 ? 'Good night' : hour < 12 ? 'Good morning' : hour < 18 ? 'Good afternoon' : 'Good evening')

interface HeaderBarProps {
  /** The place, such as "Kitchen". Shown with a greeting. */
  title?: string
  /** A weather entity, such as weather.home. */
  weather?: string
  /** person entities, shown as who is home. */
  people?: string[]
  /** Anything else for the right-hand side. */
  children?: ReactNode
}

/** The top of a dashboard: a big clock, the date, the weather, and who is
 * home. */
export default function HeaderBar({ title, weather: weatherId, people = [], children }: HeaderBarProps) {
  const now = useMinute()
  return (
    <header className="flex flex-wrap items-end justify-between gap-6">
      <div>
        <p className="text-sm font-medium text-slate-400">
          {greeting(now.getHours())}
          {title && <span className="text-slate-500"> · {title}</span>}
        </p>
        <p className="font-display text-6xl font-extralight leading-none tracking-tight tabular-nums text-white sm:text-7xl">
          {now.toLocaleTimeString([], { hour: 'numeric', minute: '2-digit' })}
        </p>
        <p className="mt-2 text-base text-slate-300">{now.toLocaleDateString([], { weekday: 'long', month: 'long', day: 'numeric' })}</p>
      </div>
      <div className="flex flex-wrap items-center gap-4">
        {weatherId && <Weather id={weatherId} />}
        {people.length > 0 && <People ids={people} />}
        {children}
      </div>
    </header>
  )
}

function Weather({ id }: { id: string }) {
  const entity = useEntity(id)
  if (!entity) return null
  const [label, Icon] = weather[entity.state] ?? [entity.state, Cloud]
  const temperature = numberAttr(entity, 'temperature')
  return (
    <div className="flex items-center gap-3 rounded-2xl bg-white/[0.06] px-4 py-3 ring-1 ring-white/10">
      <Icon className="h-8 w-8 text-amber-200" aria-hidden />
      <div>
        {temperature !== undefined && <p className="font-display text-2xl font-light leading-none tabular-nums">{formatNumber(temperature, 0)}°</p>}
        <p className="text-xs text-slate-400">{label}</p>
      </div>
    </div>
  )
}

function People({ ids }: { ids: string[] }) {
  const people = useEntities(ids)
  return (
    <ul className="flex -space-x-2" aria-label="Who is home">
      {people.map((person, index) => {
        const name = nameOf(person, ids[index])
        const home = person?.state === 'home'
        const where = !person ? 'unknown' : home ? 'home' : person.state === 'not_home' ? 'away' : person.state
        const photo = pictureUrl(ids[index], stringAttr(person, 'entity_picture'))
        return (
          <li
            key={ids[index]}
            title={`${name}: ${where}`}
            className={clsx(
              'relative flex h-12 w-12 items-center justify-center rounded-full text-sm font-semibold ring-2 ring-slate-950 transition-colors',
              home ? 'bg-emerald-400/90 text-emerald-950' : 'bg-white/10 text-slate-400',
            )}
          >
            {photo ? (
              <img src={photo} alt="" className={clsx('h-full w-full rounded-full object-cover', !home && 'opacity-40 grayscale')} />
            ) : (
              name
                .split(/\s+/)
                .map((part) => part[0])
                .join('')
                .slice(0, 2)
                .toUpperCase()
            )}
            <span className="sr-only">: {where}</span>
          </li>
        )
      })}
    </ul>
  )
}
