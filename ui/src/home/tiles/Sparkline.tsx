import { useId } from 'react'
import type { HistoryPoints } from '../media'

/** A small line of values that fills the bottom of a tile, in the tile's
 * accent colour. */
export default function Sparkline({ points, now }: { points: HistoryPoints; now: number }) {
  const gradient = useId()
  if (points.length < 2) return null
  const start = points[0][0]
  // Hold the last value until now, so a quiet sensor still reaches the edge.
  const series: HistoryPoints = [...points, [Math.max(now, points[points.length - 1][0]), points[points.length - 1][1]]]
  const span = Math.max(1, series[series.length - 1][0] - start)
  const values = series.map(([, value]) => value)
  const low = Math.min(...values)
  const high = Math.max(...values)
  const range = high - low || 1
  // Steps, not slopes: a state holds until the next one.
  let line = ''
  series.forEach(([time, value], index) => {
    const x = ((time - start) / span) * 100
    const y = 28 - ((value - low) / range) * 24
    line += index === 0 ? `M${x.toFixed(2)},${y.toFixed(2)}` : `H${x.toFixed(2)}V${y.toFixed(2)}`
  })
  return (
    <svg viewBox="0 0 100 30" preserveAspectRatio="none" className="h-full w-full" aria-hidden>
      <defs>
        <linearGradient id={gradient} x1="0" x2="0" y1="0" y2="1">
          <stop offset="0" style={{ stopColor: 'rgb(var(--accent) / 0.35)' }} />
          <stop offset="1" style={{ stopColor: 'rgb(var(--accent) / 0)' }} />
        </linearGradient>
      </defs>
      <path d={`${line}V30H0Z`} fill={`url(#${gradient})`} />
      <path d={line} fill="none" style={{ stroke: 'rgb(var(--accent) / 0.9)' }} strokeWidth="1.5" vectorEffect="non-scaling-stroke" strokeLinejoin="round" />
    </svg>
  )
}
