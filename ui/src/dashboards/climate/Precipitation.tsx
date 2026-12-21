import { useEffect, useRef } from 'react'

interface PrecipitationProps {
  /** Each 0 to 1. */
  rain: number
  snow: number
  hail: number
  /** km/h: slants the fall. */
  wind: number
  /** Draw one frame and stop, for reduced motion. */
  still: boolean
}

type Kind = 'rain' | 'snow' | 'hail'

interface Drop {
  kind: Kind
  x: number
  y: number
  /** Speed, in screen heights per second. */
  speed: number
  size: number
  sway: number
}

/** Per million square pixels at full intensity: enough to read as weather,
 * few enough for an old tablet. */
const DENSITY: Record<Kind, number> = { rain: 260, snow: 200, hail: 90 }
const MAX_DROPS = 420

/** Rain, snow, and hail falling across the scene, on one canvas. */
export default function Precipitation({ rain, snow, hail, wind, still }: PrecipitationProps) {
  const canvas = useRef<HTMLCanvasElement>(null)

  useEffect(() => {
    const element = canvas.current
    const context = element?.getContext('2d')
    if (!element || !context || rain + snow + hail === 0) return

    let width = 0
    let height = 0
    let drops: Drop[] = []
    const slant = Math.min(0.9, wind / 45)

    const make = (kind: Kind, anywhere: boolean): Drop => ({
      kind,
      x: Math.random() * (width + height * slant) - height * slant * 0.5,
      y: anywhere ? Math.random() * height : -20,
      speed: kind === 'rain' ? 0.9 + Math.random() * 0.5 : kind === 'hail' ? 0.75 + Math.random() * 0.3 : 0.06 + Math.random() * 0.08,
      size: kind === 'snow' ? 1 + Math.random() * 2.6 : kind === 'hail' ? 1.6 + Math.random() * 1.4 : 0.6 + Math.random() * 0.6,
      sway: Math.random() * Math.PI * 2,
    })

    const populate = () => {
      const area = (width * height) / 1e6
      const counts: [Kind, number][] = [
        ['rain', rain * DENSITY.rain * area],
        ['snow', snow * DENSITY.snow * area],
        ['hail', hail * DENSITY.hail * area],
      ]
      const total = counts.reduce((sum, [, count]) => sum + count, 0)
      const scale = total > MAX_DROPS ? MAX_DROPS / total : 1
      drops = counts.flatMap(([kind, count]) => Array.from({ length: Math.round(count * scale) }, () => make(kind, true)))
    }

    const resize = () => {
      const ratio = Math.min(window.devicePixelRatio || 1, 1.5)
      width = element.clientWidth
      height = element.clientHeight
      element.width = Math.round(width * ratio)
      element.height = Math.round(height * ratio)
      context.setTransform(ratio, 0, 0, ratio, 0, 0)
      populate()
    }

    const draw = (seconds: number, elapsed: number) => {
      context.clearRect(0, 0, width, height)
      context.lineCap = 'round'
      for (const drop of drops) {
        const fall = drop.speed * height * elapsed
        drop.y += fall
        drop.x += fall * slant * (drop.kind === 'snow' ? 0.6 : 1)
        if (drop.kind === 'snow') drop.x += Math.sin(seconds * 1.4 + drop.sway) * 0.35
        if (drop.y > height + 20 || drop.x > width + 40) Object.assign(drop, make(drop.kind, false))
        if (drop.kind === 'rain') {
          const length = 14 + drop.size * 10
          context.strokeStyle = 'rgb(200 220 255 / 0.38)'
          context.lineWidth = drop.size
          context.beginPath()
          context.moveTo(drop.x, drop.y)
          context.lineTo(drop.x - length * slant, drop.y - length)
          context.stroke()
        } else {
          context.fillStyle = drop.kind === 'snow' ? 'rgb(255 255 255 / 0.85)' : 'rgb(230 240 255 / 0.9)'
          context.beginPath()
          context.arc(drop.x, drop.y, drop.size, 0, Math.PI * 2)
          context.fill()
        }
      }
    }

    resize()
    const observer = new ResizeObserver(resize)
    observer.observe(element)

    if (still) {
      draw(0, 0)
      return () => observer.disconnect()
    }

    let frame = 0
    let last = performance.now()
    const tick = (now: number) => {
      // A long gap, such as a hidden tab, is not a long fall.
      const elapsed = Math.min(0.05, (now - last) / 1000)
      last = now
      draw(now / 1000, elapsed)
      frame = requestAnimationFrame(tick)
    }
    const onVisibility = () => {
      cancelAnimationFrame(frame)
      if (!document.hidden) {
        last = performance.now()
        frame = requestAnimationFrame(tick)
      }
    }
    frame = requestAnimationFrame(tick)
    document.addEventListener('visibilitychange', onVisibility)
    return () => {
      cancelAnimationFrame(frame)
      observer.disconnect()
      document.removeEventListener('visibilitychange', onVisibility)
    }
  }, [rain, snow, hail, wind, still])

  if (rain + snow + hail === 0) return null
  return <canvas ref={canvas} className="climate-precipitation" />
}
