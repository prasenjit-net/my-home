/**
 * The sky behind the climate dashboard: its colours from the sun's height,
 * and what each weather condition puts in it. Pure functions, so the scene
 * only draws.
 */

export type RGB = [number, number, number]

export const rgb = ([r, g, b]: RGB, alpha = 1) =>
  alpha >= 1 ? `rgb(${Math.round(r)} ${Math.round(g)} ${Math.round(b)})` : `rgb(${Math.round(r)} ${Math.round(g)} ${Math.round(b)} / ${alpha})`

export const mix = (a: RGB, b: RGB, t: number): RGB => [a[0] + (b[0] - a[0]) * t, a[1] + (b[1] - a[1]) * t, a[2] + (b[2] - a[2]) * t]

export const clamp = (value: number, low = 0, high = 1) => Math.min(high, Math.max(low, value))

/** 0 at edge0, 1 at edge1, eased between. */
export function smoothstep(edge0: number, edge1: number, value: number) {
  const t = clamp((value - edge0) / (edge1 - edge0))
  return t * t * (3 - 2 * t)
}

interface Stop {
  elevation: number
  top: RGB
  middle: RGB
  horizon: RGB
}

/** The clear sky at each height of the sun, in degrees: from deep night
 * through the purple and orange of dusk to a winter noon. */
const stops: Stop[] = [
  { elevation: -18, top: [5, 8, 26], middle: [12, 20, 54], horizon: [30, 38, 88] },
  { elevation: -11, top: [12, 16, 52], middle: [40, 38, 108], horizon: [92, 62, 140] },
  { elevation: -5, top: [28, 34, 98], middle: [104, 66, 160], horizon: [232, 118, 112] },
  { elevation: 0, top: [48, 68, 148], middle: [178, 104, 152], horizon: [255, 156, 92] },
  { elevation: 6, top: [64, 112, 196], middle: [160, 160, 204], horizon: [255, 196, 138] },
  { elevation: 15, top: [46, 116, 218], middle: [104, 166, 234], horizon: [186, 216, 244] },
  { elevation: 40, top: [28, 98, 208], middle: [86, 156, 234], horizon: [168, 208, 246] },
]

export interface SkyColours {
  top: RGB
  middle: RGB
  horizon: RGB
  /** 0 at night to 1 in full daylight. */
  light: number
}

/** The sky's colours for a sun elevation, greyed by overcast (0 to 1). */
export function skyColours(elevation: number, overcast: number): SkyColours {
  let index = stops.findIndex((stop) => stop.elevation > elevation)
  if (index === -1) index = stops.length - 1
  if (index === 0) index = 1
  const low = stops[index - 1]
  const high = stops[index]
  const t = clamp((elevation - low.elevation) / (high.elevation - low.elevation))
  const light = smoothstep(-12, 12, elevation)
  // Cloud cover hides the colour: grey by day, near black by night.
  const greyTop = mix([14, 16, 24], [112, 122, 138], light)
  const greyLow = mix([26, 28, 38], [168, 176, 188], light)
  const grey = overcast * 0.85
  return {
    top: mix(mix(low.top, high.top, t), greyTop, grey),
    middle: mix(mix(low.middle, high.middle, t), greyLow, grey),
    horizon: mix(mix(low.horizon, high.horizon, t), greyLow, grey),
    light: light * (1 - overcast * 0.35),
  }
}

/** What a weather condition puts in the sky, each 0 to 1. */
export interface Conditions {
  cloud: number
  overcast: number
  rain: number
  snow: number
  hail: number
  fog: number
  lightning: boolean
}

const none: Conditions = { cloud: 0, overcast: 0, rain: 0, snow: 0, hail: 0, fog: 0, lightning: false }

/** Home Assistant's weather conditions, as the scene draws them. */
export function conditionsOf(state: string | undefined): Conditions {
  switch (state) {
    case 'sunny':
    case 'clear-night':
      return none
    case 'partlycloudy':
      return { ...none, cloud: 0.45 }
    case 'cloudy':
      return { ...none, cloud: 0.85, overcast: 0.6 }
    case 'fog':
      return { ...none, cloud: 0.5, overcast: 0.55, fog: 0.85 }
    case 'rainy':
      return { ...none, cloud: 0.9, overcast: 0.7, rain: 0.5 }
    case 'pouring':
      return { ...none, cloud: 1, overcast: 0.85, rain: 1 }
    case 'snowy':
      return { ...none, cloud: 0.85, overcast: 0.55, snow: 0.65 }
    case 'snowy-rainy':
      return { ...none, cloud: 0.9, overcast: 0.7, rain: 0.35, snow: 0.4 }
    case 'hail':
      return { ...none, cloud: 0.95, overcast: 0.75, hail: 0.7, rain: 0.3 }
    case 'lightning':
      return { ...none, cloud: 0.95, overcast: 0.8, lightning: true }
    case 'lightning-rainy':
      return { ...none, cloud: 1, overcast: 0.85, rain: 0.75, lightning: true }
    case 'windy':
    case 'windy-variant':
      return { ...none, cloud: 0.35 }
    case 'exceptional':
      return { ...none, cloud: 0.7, overcast: 0.5 }
    default:
      return { ...none, cloud: 0.3 }
  }
}

/** Wind speed in km/h, from a weather entity's own unit. */
export function kilometresPerHour(speed: number | undefined, unit: string | undefined) {
  if (speed === undefined) return 0
  switch (unit) {
    case 'mph':
      return speed * 1.609
    case 'm/s':
      return speed * 3.6
    case 'kn':
      return speed * 1.852
    case 'ft/s':
      return speed * 1.097
    default:
      return speed
  }
}

/** Where the sun is, in degrees. */
export interface SunPosition {
  elevation: number
  azimuth: number
}

/**
 * A stand-in sun for a time of day, for previews with ?time= and for when
 * Home Assistant has no sun.sun: up from 07:00 to 17:00, a winter day.
 */
export function pretendSun(minutes: number): SunPosition {
  const sunrise = 7 * 60
  const sunset = 17 * 60
  if (minutes >= sunrise && minutes <= sunset) {
    const t = (minutes - sunrise) / (sunset - sunrise)
    return { elevation: 30 * Math.sin(Math.PI * t), azimuth: 120 + 120 * t }
  }
  const night = (minutes - sunset + 1440) % 1440
  const t = night / (1440 - (sunset - sunrise))
  return { elevation: -45 * Math.sin(Math.PI * t), azimuth: t < 0.5 ? 270 : 60 }
}

/** The moon's phase: 0 new, 0.5 full, from a known new moon. */
export function moonPhase(at: Date) {
  const knownNew = Date.UTC(2000, 0, 6, 18, 14)
  const days = (at.getTime() - knownNew) / 86400000
  const phase = (days / 29.530588853) % 1
  return phase < 0 ? phase + 1 : phase
}

/** Parses a preview's ?time=HH:MM into minutes after midnight. */
export function previewMinutes(value: string | null) {
  const match = value ? /^(\d{1,2}):(\d{2})$/.exec(value) : null
  if (!match) return undefined
  const minutes = Number(match[1]) * 60 + Number(match[2])
  return minutes < 1440 ? minutes : undefined
}

/** A seeded random number generator, so stars and trees stay put. */
export function seeded(seed: number) {
  let value = seed
  return () => (value = (value * 16807) % 2147483647) / 2147483647
}
