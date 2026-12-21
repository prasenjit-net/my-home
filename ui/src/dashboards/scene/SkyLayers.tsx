import { useEffect, useMemo, useState, type CSSProperties } from 'react'
import Precipitation from './Precipitation'
import { clamp, mix, moonPhase, rgb, seeded, skyColours, smoothstep, type Conditions, type RGB, type SkyColours, type SunPosition } from './sky'
import './scene.css'

interface SkyProps {
  sun: SunPosition
  conditions: Conditions
  /** km/h */
  wind: number
  now: Date
  reducedMotion: boolean
}

/**
 * Everything behind the land: the sky's colours from the sun's height, the
 * stars, the sun or the moon, drifting clouds, and lightning. Each layer is
 * absolutely placed: put it first in a positioned, clipped scene.
 */
export function SkyBackdrop({ sun, conditions, wind, now, reducedMotion }: SkyProps) {
  const sky = skyColours(sun.elevation, conditions.overcast)
  const night = 1 - smoothstep(-8, 2, sun.elevation)
  const style = {
    '--sky-top': rgb(sky.top),
    '--sky-middle': rgb(sky.middle),
    '--sky-horizon': rgb(sky.horizon),
  } as CSSProperties
  return (
    <>
      <div className="scene-sky" style={style} />
      <Stars visible={night * (1 - conditions.cloud * 0.9)} twinkle={!reducedMotion} />
      <Sun sun={sun} sky={sky} overcast={conditions.overcast} />
      <Moon now={now} visible={(1 - smoothstep(-6, 0, sun.elevation)) * clamp(1 - conditions.cloud * 1.1)} />
      <Clouds cover={conditions.cloud} overcast={conditions.overcast} sky={sky} elevation={sun.elevation} wind={wind} still={reducedMotion} />
      {conditions.lightning && !reducedMotion && <Lightning />}
    </>
  )
}

/** Everything in front of the land: fog, and rain, snow, or hail. */
export function SkyWeather({ sun, conditions, wind, reducedMotion }: Omit<SkyProps, 'now'>) {
  const sky = skyColours(sun.elevation, conditions.overcast)
  return (
    <>
      {conditions.fog > 0 && <Fog density={conditions.fog} light={sky.light} still={reducedMotion} />}
      <Precipitation rain={conditions.rain} snow={conditions.snow} hail={conditions.hail} wind={wind} still={reducedMotion} />
    </>
  )
}


function Stars({ visible, twinkle }: { visible: number; twinkle: boolean }) {
  const stars = useMemo(() => {
    const random = seeded(7)
    return Array.from({ length: 110 }, (_, index) => ({
      x: random() * 100,
      y: random() * 58,
      r: 0.5 + random() * random() * 1.6,
      twinkle: index % 6 === 0,
      delay: random() * 6,
    }))
  }, [])
  if (visible <= 0.02) return null
  return (
    <svg className="scene-stars" style={{ opacity: visible }} width="100%" height="100%" preserveAspectRatio="none">
      {stars.map((star, index) => (
        <circle
          key={index}
          cx={`${star.x}%`}
          cy={`${star.y}%`}
          r={star.r}
          fill="white"
          className={twinkle && star.twinkle ? 'scene-twinkle' : undefined}
          style={twinkle && star.twinkle ? { animationDelay: `${star.delay}s` } : undefined}
        />
      ))}
    </svg>
  )
}

/** Where on screen the sun is, as fractions of the width and height. */
function sunPlace(sun: SunPosition) {
  return {
    x: 0.1 + 0.8 * clamp((sun.azimuth - 110) / 140),
    y: 0.64 - clamp(sun.elevation / 55) * 0.52,
  }
}

function Sun({ sun, sky, overcast }: { sun: SunPosition; sky: SkyColours; overcast: number }) {
  if (sun.elevation < -6) return null
  const { x, y } = sunPlace(sun)
  const low = 1 - smoothstep(0, 18, sun.elevation)
  const clear = 1 - overcast * 0.9
  const glow = mix([255, 236, 200], sky.horizon, low * 0.6)
  return (
    <>
      <div
        className="scene-sun-glow"
        style={{
          left: `${x * 100}%`,
          top: `${y * 100}%`,
          opacity: clear * (0.45 + low * 0.5) * smoothstep(-6, 0, sun.elevation),
          background: `radial-gradient(circle, ${rgb(glow, 0.85)}, ${rgb(glow, 0.25)} 30%, transparent 68%)`,
        }}
      />
      {sun.elevation > -1 && (
        <div
          className="scene-sun"
          style={{
            left: `${x * 100}%`,
            top: `${y * 100}%`,
            opacity: clear,
            background: rgb(mix([255, 250, 236], [255, 196, 120], low)),
            boxShadow: `0 0 60px 20px ${rgb(glow, 0.55)}`,
          }}
        />
      )}
    </>
  )
}

/** The lit part of the moon, for a phase from 0 (new) to 1. Waxing moons
 * are lit on the right, as seen from the northern hemisphere. */
function moonPath(phase: number, r: number) {
  const waxing = phase < 0.5
  const c = Math.cos(2 * Math.PI * phase)
  const rx = Math.max(0.01, Math.abs(c) * r)
  const limb = waxing ? 1 : 0
  const terminator = c > 0 === waxing ? 0 : 1
  return `M ${r} 0 A ${r} ${r} 0 0 ${limb} ${r} ${2 * r} A ${rx} ${r} 0 0 ${terminator} ${r} 0 Z`
}

function Moon({ now, visible }: { now: Date; visible: number }) {
  // The phase changes slowly: once a day is plenty.
  const day = now.toDateString()
  const phase = useMemo(() => moonPhase(new Date(day)), [day])
  if (visible <= 0.02) return null
  const r = 30
  return (
    <svg className="scene-moon" style={{ opacity: visible }} viewBox={`0 0 ${2 * r} ${2 * r}`} width="60" height="60">
      <circle cx={r} cy={r} r={r - 0.5} fill="rgb(150 160 210 / 0.12)" />
      <path d={moonPath(phase, r)} fill="rgb(255 238 196)" />
    </svg>
  )
}

function Clouds({
  cover,
  overcast,
  sky,
  elevation,
  wind,
  still,
}: {
  cover: number
  overcast: number
  sky: SkyColours
  elevation: number
  wind: number
  still: boolean
}) {
  const clouds = useMemo(() => {
    const random = seeded(31)
    return Array.from({ length: 9 }, () => ({
      top: 3 + random() * 36,
      size: 0.7 + random() * 0.8,
      offset: random(),
      speed: 0.7 + random() * 0.6,
      shape: Math.floor(random() * 3),
    }))
  }, [])
  const count = Math.round(cover * clouds.length)
  if (count === 0) return null
  const sunset = 1 - smoothstep(4, 14, Math.abs(elevation))
  let colour: RGB = mix([52, 60, 104], [252, 252, 255], sky.light)
  colour = mix(colour, sky.horizon, sunset * 0.45)
  colour = mix(colour, mix([30, 34, 46], [150, 156, 170], sky.light), overcast * 0.55)
  const duration = 260 / (1 + wind / 20)
  return (
    <div className="scene-clouds" style={{ '--cloud': rgb(colour) } as CSSProperties}>
      {clouds.slice(0, count).map((cloud, index) => (
        <div
          key={index}
          className={`scene-cloud scene-cloud-${cloud.shape}`}
          style={{
            top: `${cloud.top}%`,
            width: `${34 * cloud.size}vw`,
            opacity: 0.55 + overcast * 0.35,
            animationDuration: `${duration * cloud.speed}s`,
            animationDelay: `${-cloud.offset * duration * cloud.speed}s`,
            animationPlayState: still ? 'paused' : 'running',
          }}
        />
      ))}
    </div>
  )
}

function Lightning() {
  const [flash, setFlash] = useState(false)
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>
    const strike = () => {
      setFlash(true)
      timer = setTimeout(() => {
        setFlash(false)
        timer = setTimeout(strike, 6000 + Math.random() * 9000)
      }, 260)
    }
    timer = setTimeout(strike, 3000 + Math.random() * 5000)
    return () => clearTimeout(timer)
  }, [])
  return <div className="scene-lightning" data-flash={flash} />
}

function Fog({ density, light, still }: { density: number; light: number; still: boolean }) {
  const colour = rgb(mix([120, 130, 160], [235, 238, 244], light), 0.55)
  return (
    <div className="scene-fog" data-still={still} style={{ opacity: density, '--fog': colour } as CSSProperties}>
      <div />
      <div />
    </div>
  )
}
