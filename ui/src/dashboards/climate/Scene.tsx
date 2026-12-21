import { memo, useEffect, useMemo, useState, type CSSProperties, type ReactNode } from 'react'
import Precipitation from './Precipitation'
import { clamp, mix, moonPhase, rgb, skyColours, smoothstep, type Conditions, type RGB, type SkyColours, type SunPosition } from './sky'
import type { Activity, HouseWindows, ZoneState } from './zones'

export interface SceneProps {
  sun: SunPosition
  conditions: Conditions
  /** km/h */
  wind: number
  /** Whether snow lies on the ground: snowing, or freezing outside. */
  snowCover: boolean
  now: Date
  zones: ZoneState[]
  /** The house in the middle of the screen, between two dials, rather
   * than at the right. */
  centred: boolean
  reducedMotion: boolean
}

/** A seeded random number generator, so stars and trees stay put. */
function seeded(seed: number) {
  let value = seed
  return () => (value = (value * 16807) % 2147483647) / 2147483647
}

/**
 * The page's background: a sky from the sun's height and the weather, and
 * a house whose windows show what each zone's heating or cooling is doing.
 */
function Scene({ sun, conditions, wind, snowCover, now, zones, centred, reducedMotion }: SceneProps) {
  const sky = skyColours(sun.elevation, conditions.overcast)
  const night = 1 - smoothstep(-8, 2, sun.elevation)
  const heating = zones.filter((zone) => zone.activity === 'heating')
  const cooling = zones.filter((zone) => zone.activity === 'cooling')
  const heat = Math.max(0, ...heating.map((zone) => zone.intensity))
  const cool = Math.max(0, ...cooling.map((zone) => zone.intensity))
  const byWindows = (windows: HouseWindows) => zones.find((zone) => zone.zone.windows === windows)

  const style = {
    '--sky-top': rgb(sky.top),
    '--sky-middle': rgb(sky.middle),
    '--sky-horizon': rgb(sky.horizon),
  } as CSSProperties

  return (
    <div className="climate-scene" style={style} aria-hidden>
      <div className="climate-sky" />
      <Stars visible={night * (1 - conditions.cloud * 0.9)} twinkle={!reducedMotion} />
      <Sun sun={sun} sky={sky} overcast={conditions.overcast} />
      <Moon now={now} visible={(1 - smoothstep(-6, 0, sun.elevation)) * clamp(1 - conditions.cloud * 1.1)} />
      <Clouds cover={conditions.cloud} overcast={conditions.overcast} sky={sky} elevation={sun.elevation} wind={wind} still={reducedMotion} />
      {conditions.lightning && !reducedMotion && <Lightning />}
      <div className="climate-land">
        <Land
          sky={sky}
          night={night}
          snowCover={snowCover}
          heat={heat}
          ground={byWindows('ground')}
          upper={byWindows('upper')}
          wing={byWindows('wing')}
          centred={centred}
          still={reducedMotion}
        />
      </div>
      {conditions.fog > 0 && <Fog density={conditions.fog} light={sky.light} still={reducedMotion} />}
      <Precipitation rain={conditions.rain} snow={conditions.snow} hail={conditions.hail} wind={wind} still={reducedMotion} />
      <div className="climate-haze" style={{ opacity: heat * 0.85 }} />
      <div className="climate-frost" style={{ opacity: cool * 0.9 }} />
      <Waves />
      <div className="climate-veil" />
    </div>
  )
}

export default memo(Scene)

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
    <svg className="climate-stars" style={{ opacity: visible }} width="100%" height="100%" preserveAspectRatio="none">
      {stars.map((star, index) => (
        <circle
          key={index}
          cx={`${star.x}%`}
          cy={`${star.y}%`}
          r={star.r}
          fill="white"
          className={twinkle && star.twinkle ? 'climate-twinkle' : undefined}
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
        className="climate-sun-glow"
        style={{
          left: `${x * 100}%`,
          top: `${y * 100}%`,
          opacity: clear * (0.45 + low * 0.5) * smoothstep(-6, 0, sun.elevation),
          background: `radial-gradient(circle, ${rgb(glow, 0.85)}, ${rgb(glow, 0.25)} 30%, transparent 68%)`,
        }}
      />
      {sun.elevation > -1 && (
        <div
          className="climate-sun"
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
    <svg className="climate-moon" style={{ opacity: visible }} viewBox={`0 0 ${2 * r} ${2 * r}`} width="60" height="60">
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
    <div className="climate-clouds" style={{ '--cloud': rgb(colour) } as CSSProperties}>
      {clouds.slice(0, count).map((cloud, index) => (
        <div
          key={index}
          className={`climate-cloud climate-cloud-${cloud.shape}`}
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
  return <div className="climate-lightning" data-flash={flash} />
}

function Fog({ density, light, still }: { density: number; light: number; still: boolean }) {
  const colour = rgb(mix([120, 130, 160], [235, 238, 244], light), 0.55)
  return (
    <div className="climate-fog" data-still={still} style={{ opacity: density, '--fog': colour } as CSSProperties}>
      <div />
      <div />
    </div>
  )
}

/** The glassy swells along the bottom, under the controls. */
function Waves() {
  return (
    <svg className="climate-waves" viewBox="0 0 1600 400" preserveAspectRatio="none">
      <defs>
        <linearGradient id="climate-wave" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor="white" stopOpacity="0.16" />
          <stop offset="1" stopColor="white" stopOpacity="0.02" />
        </linearGradient>
      </defs>
      <path d="M0 140 C 260 70 520 190 820 120 S 1320 40 1600 110 L1600 400 L0 400 Z" fill="url(#climate-wave)" stroke="rgb(255 255 255 / 0.22)" strokeWidth="1.5" vectorEffect="non-scaling-stroke" />
      <path d="M0 270 C 380 210 700 320 1020 260 S 1420 220 1600 250 L1600 400 L0 400 Z" fill="rgb(255 255 255 / 0.05)" stroke="rgb(180 210 255 / 0.18)" strokeWidth="1" vectorEffect="non-scaling-stroke" />
    </svg>
  )
}

// The land and the house, drawn on a 1600 × 900 canvas anchored at the
// bottom right, so the house stays in view as the screen narrows.

/** One pine of three tiers, standing on (x, y). */
function pine(x: number, y: number, h: number, w: number) {
  let d = `M ${x - w * 0.04} ${y} h ${w * 0.08} v ${-h * 0.12} h ${-w * 0.08} Z `
  for (let tier = 0; tier < 3; tier++) {
    const apex = y - h + tier * h * 0.25
    const base = y - h * 0.47 + tier * h * 0.21
    const half = w * (0.24 + 0.16 * tier)
    d += `M ${x} ${apex} L ${x + half} ${base} L ${x - half} ${base} Z `
  }
  return d
}

/** Snow on each tier's shoulders. */
function pineSnow(x: number, y: number, h: number, w: number) {
  let d = ''
  for (let tier = 0; tier < 3; tier++) {
    const apex = y - h + tier * h * 0.25
    const base = y - h * 0.47 + tier * h * 0.21
    const half = w * (0.24 + 0.16 * tier)
    const t = 0.38
    d += `M ${x} ${apex} L ${x + half * t} ${apex + (base - apex) * t} Q ${x} ${apex + (base - apex) * t * 0.8} ${x - half * t} ${apex + (base - apex) * t} Z `
  }
  return d
}

interface Tree {
  x: number
  y: number
  h: number
  w: number
}

function useTrees() {
  return useMemo(() => {
    const random = seeded(101)
    const far: Tree[] = []
    for (let x = -810; x < 2420; x += 16 + random() * 22) {
      const h = 34 + random() * 52
      far.push({ x, y: 606 + random() * 10, h, w: h * 0.5 })
    }
    const middle: Tree[] = [
      { x: 900, y: 642, h: 230, w: 104 },
      { x: 948, y: 646, h: 170, w: 80 },
      { x: 1512, y: 642, h: 250, w: 110 },
      { x: 1560, y: 648, h: 190, w: 90 },
      { x: 640, y: 640, h: 150, w: 70 },
      { x: 700, y: 644, h: 120, w: 58 },
      { x: 1720, y: 640, h: 160, w: 76 },
      { x: 1780, y: 646, h: 120, w: 58 },
    ]
    // Close trees frame the view: at its left edge and right corner with the
    // house at the right, either side of it with the house in the middle.
    const near: Tree[] = [
      { x: 60, y: 790, h: 470, w: 200 },
      { x: 190, y: 800, h: 360, w: 160 },
      { x: 1600, y: 810, h: 460, w: 190 },
    ]
    const nearCentred: Tree[] = [
      { x: 430, y: 800, h: 470, w: 200 },
      { x: 560, y: 810, h: 360, w: 160 },
      { x: 1960, y: 806, h: 440, w: 190 },
      { x: 2060, y: 800, h: 360, w: 150 },
    ]
    return { far, middle, near, nearCentred }
  }, [])
}

interface Lit {
  glass: RGB
  glow: number
  light: RGB
}

/** How a zone's windows look: amber when heating, icy when cooling, a
 * lamp's warmth when on at rest, and dark when off. */
function windowLight(activity: Activity | undefined, intensity: number, night: number, sky: SkyColours): Lit {
  const reflection = mix([22, 28, 58], sky.middle, 0.4)
  let light: RGB = [255, 204, 150]
  let strength = 0.06
  switch (activity) {
    case 'heating':
      light = mix([255, 184, 96], [255, 136, 46], intensity)
      strength = 0.72 + 0.28 * intensity
      break
    case 'cooling':
      light = mix([176, 222, 255], [120, 196, 255], intensity)
      strength = 0.62 + 0.3 * intensity
      break
    case 'on':
    case 'fan':
      light = [255, 216, 166]
      strength = 0.42
      break
  }
  // Daylight washes out a lamp, but not a heater or cooler at work.
  const working = activity === 'heating' || activity === 'cooling'
  const day = working ? 0.55 : 0.3
  return {
    glass: mix(reflection, light, strength * (day + (1 - day) * night)),
    glow: strength * ((working ? 0.35 : 0.2) + (working ? 0.65 : 0.8) * night),
    light,
  }
}

function Windows({ id, lit, shape, spill }: { id: string; lit: Lit; shape: ReactNode; spill: { cx: number; rx: number } }) {
  return (
    <g className="climate-window">
      <defs>
        <linearGradient id={`climate-window-${id}`} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor={rgb(lit.glass)} />
          <stop offset="1" stopColor={rgb(mix(lit.glass, [10, 12, 24], 0.25))} />
        </linearGradient>
        <radialGradient id={`climate-window-${id}-spill`}>
          <stop offset="0" stopColor={rgb(lit.light)} stopOpacity="0.55" />
          <stop offset="1" stopColor={rgb(lit.light)} stopOpacity="0" />
        </radialGradient>
      </defs>
      <ellipse cx={spill.cx} cy={664} rx={spill.rx} ry={34} fill={`url(#climate-window-${id}-spill)`} style={{ opacity: lit.glow }} />
      <g filter="url(#climate-bloom)" fill={rgb(lit.light)} style={{ opacity: lit.glow * 0.9 }}>
        {shape}
      </g>
      <g fill={`url(#climate-window-${id})`}>{shape}</g>
    </g>
  )
}

interface LandProps {
  sky: SkyColours
  night: number
  snowCover: boolean
  heat: number
  ground?: ZoneState
  upper?: ZoneState
  wing?: ZoneState
  centred: boolean
  still: boolean
}

// The house's middle, on the land's 1600 × 900 canvas, which runs on past
// both edges so the view can move.
const HOUSE_X = 1225

function Land({ sky, night, snowCover, heat, ground, upper, wing, centred, still }: LandProps) {
  const forest = useTrees()
  const trees = { ...forest, near: centred ? forest.nearCentred : forest.near }
  const day = sky.light
  const tint = (colour: RGB, amount = 0.18) => mix(colour, sky.horizon, amount)
  const snow = tint(mix([118, 130, 200], [232, 238, 248], day), 0.22)
  const snowShade = mix(snow, [40, 48, 110], 0.35)
  const grass = tint(mix([18, 26, 52], [74, 92, 86], day))
  const groundTop = snowCover ? snow : grass
  const groundBottom = snowCover ? snowShade : mix(grass, [6, 8, 18], 0.4)
  const ridge = mix(tint(mix([20, 28, 66], [110, 132, 168], day), 0.4), sky.horizon, 0.3)
  const farTree = mix(tint(mix([14, 22, 54], [44, 78, 82], day), 0.3), ridge, 0.35)
  const tree = tint(mix([10, 16, 40], [26, 58, 54], day), 0.12)
  const nearTree = mix(tree, [4, 6, 16], 0.45)
  const wall = tint(mix([34, 30, 44], [112, 88, 72], day), 0.1)
  const roof = mix([20, 22, 34], [58, 60, 70], day)
  const trim = mix(wall, [0, 0, 0], 0.4)

  const lit = (zone?: ZoneState) => windowLight(zone?.activity, zone?.intensity ?? 0, night, sky)

  return (
    <svg
      viewBox={centred ? `${HOUSE_X - 800} 0 1600 900` : '0 0 1600 900'}
      preserveAspectRatio={centred ? 'xMidYMax slice' : 'xMaxYMax slice'}
      width="100%"
      height="100%"
    >
      <defs>
        <linearGradient id="climate-ground" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0" stopColor={rgb(groundTop)} />
          <stop offset="1" stopColor={rgb(groundBottom)} />
        </linearGradient>
        <radialGradient id="climate-smoke">
          <stop offset="0" stopColor={rgb(mix([150, 154, 180], [236, 236, 242], day))} stopOpacity="0.4" />
          <stop offset="1" stopColor={rgb(mix([150, 154, 180], [236, 236, 242], day))} stopOpacity="0" />
        </radialGradient>
        <filter id="climate-bloom" x="-30%" y="-60%" width="160%" height="220%">
          <feGaussianBlur stdDeviation="16" />
        </filter>
      </defs>

      <path
        d="M-800 590 L-700 556 L-560 586 L-420 530 L-300 574 L-160 540 L-60 590 L0 600 L90 548 L170 578 L290 520 L410 572 L520 536 L640 584 L760 548 L860 590 L990 552 L1120 588 L1240 540 L1380 584 L1500 550 L1600 574 L1700 548 L1820 582 L1960 538 L2100 578 L2240 546 L2400 580 L2400 640 L-800 640 Z"
        fill={rgb(ridge)}
      />
      <path d={trees.far.map((t) => pine(t.x, t.y, t.h, t.w)).join('')} fill={rgb(farTree)} />
      <path d="M-800 630 C -500 600 -250 640 0 626 C 260 596 520 646 800 630 C 1080 614 1300 604 1600 618 C 1850 628 2100 600 2400 616 L2400 900 L-800 900 Z" fill="url(#climate-ground)" />
      <path d={trees.middle.map((t) => pine(t.x, t.y, t.h, t.w)).join('')} fill={rgb(tree)} />
      {snowCover && <path d={trees.middle.map((t) => pineSnow(t.x, t.y, t.h, t.w)).join('')} fill={rgb(snow)} opacity={0.85} />}

      {/* The house. The chimney smokes while any zone heats. */}
      <rect x="1226" y="392" width="28" height="80" fill={rgb(trim)} />
      {heat > 0 && (
        <g className="climate-smoke" data-still={still} fill="url(#climate-smoke)">
          <circle cx="1240" cy="380" r="18" />
          <circle cx="1240" cy="380" r="18" />
          <circle cx="1240" cy="380" r="18" />
        </g>
      )}
      <path d="M995 476 L1150 372 L1305 476 L1305 640 L995 640 Z" fill={rgb(wall)} />
      <path d="M1305 548 L1470 530 L1470 640 L1305 640 Z" fill={rgb(mix(wall, [0, 0, 0], 0.12))} />
      <rect x="990" y="548" width="320" height="10" fill={rgb(trim)} />

      <Windows
        id="upper"
        lit={lit(upper)}
        spill={{ cx: 1150, rx: 0 }}
        shape={<path d="M1030 540 L1030 480 L1150 400 L1270 480 L1270 540 Z" />}
      />
      <Windows
        id="ground"
        lit={lit(ground)}
        spill={{ cx: 1150, rx: 210 }}
        shape={<rect x="1012" y="566" width="276" height="70" rx="2" />}
      />
      <Windows id="wing" lit={lit(wing)} spill={{ cx: 1388, rx: 110 }} shape={<rect x="1325" y="566" width="125" height="62" rx="2" />} />

      <g stroke={rgb(trim)} strokeWidth="5">
        <path d="M1090 540 V440 M1150 540 V400 M1210 540 V440 M1030 510 H1270" />
        <path d="M1081 566 V636 M1150 566 V636 M1219 566 V636" />
        <path d="M1387 566 V628" />
      </g>
      <path d="M962 482 L1150 350 L1338 482 L1320 490 L1150 370 L980 490 Z" fill={rgb(roof)} />
      <path d="M1296 548 L1480 526 L1484 535 L1300 557 Z" fill={rgb(roof)} />
      {snowCover && (
        <g fill={rgb(snow)}>
          <path d="M956 478 L1150 341 L1344 478 L1338 486 L1150 356 L962 486 Z" />
          <path d="M1293 545 L1482 522 L1485 529 L1295 552 Z" />
          <rect x="1222" y="386" width="36" height="8" rx="4" />
        </g>
      )}
      <rect x="976" y="636" width="510" height="9" fill={rgb(trim)} />
      <circle cx="1000" cy="602" r="5" fill="rgb(255 214 150)" opacity={0.3 + night * 0.7} />
      <circle cx="1000" cy="602" r="26" fill="rgb(255 190 110)" opacity={night * 0.25} filter="url(#climate-bloom)" />

      <path
        d="M-800 760 C -500 740 -250 790 0 772 C 300 730 620 790 920 760 C 1220 732 1420 768 1600 748 C 1850 730 2100 770 2400 750 L2400 900 L-800 900 Z"
        fill="url(#climate-ground)"
        opacity="0.9"
      />
      <path d={trees.near.map((t) => pine(t.x, t.y, t.h, t.w)).join('')} fill={rgb(nearTree)} />
      {snowCover && <path d={trees.near.map((t) => pineSnow(t.x, t.y, t.h, t.w)).join('')} fill={rgb(snowShade)} />}
    </svg>
  )
}
