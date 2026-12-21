import type { ReactNode } from 'react'
import { House } from 'lucide-react'
import './scene.css'

const dateFormat = new Intl.DateTimeFormat(undefined, { month: 'short', day: 'numeric', year: 'numeric' })
const timeFormat = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit' })

/** The top of a scene dashboard: a house, its title, the date, and the
 * time, then anything else the page adds, such as the sunset. */
export function Header({ title, now, children }: { title: string; now: Date; children?: ReactNode }) {
  return (
    <header className="scene-header">
      <House className="scene-header-icon" aria-hidden />
      <h1>{title}</h1>
      <span className="scene-header-rule" aria-hidden />
      <p>
        <time dateTime={now.toISOString()}>
          {dateFormat.format(now)}
          <span className="scene-header-time">{timeFormat.format(now)}</span>
        </time>
      </p>
      {children}
    </header>
  )
}
