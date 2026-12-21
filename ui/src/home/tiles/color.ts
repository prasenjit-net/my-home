import type { Entity } from '../types'
import { numberAttr } from './entity'

/** Accents are "r g b" triples, for rgb(var(--accent) / alpha) in CSS. */
export type Accent = string

export const accents = {
  light: '251 191 36',
  switch: '45 212 191',
  fan: '56 189 248',
  heating: '251 146 60',
  cooling: '56 189 248',
  climate: '167 139 250',
  cover: '129 140 248',
  media: '232 121 249',
  scene: '52 211 153',
  good: '52 211 153',
  warn: '251 191 36',
  bad: '248 113 113',
  neutral: '148 163 184',
} satisfies Record<string, Accent>

const clamp = (value: number) => Math.max(0, Math.min(255, Math.round(value)))

/** Approximates the colour of white light at a colour temperature. */
export function kelvinToRgb(kelvin: number): [number, number, number] {
  const t = kelvin / 100
  if (t <= 66) {
    const g = 99.4708025861 * Math.log(t) - 161.1195681661
    const b = t <= 19 ? 0 : 138.5177312231 * Math.log(t - 10) - 305.0447927307
    return [255, clamp(g), clamp(b)]
  }
  return [clamp(329.698727446 * Math.pow(t - 60, -0.1332047592)), clamp(288.1221695283 * Math.pow(t - 60, -0.0755148492)), 255]
}

/** Lifts dark colours so a tile's glow still shows on a dark background. */
function visible([r, g, b]: [number, number, number]): Accent {
  const brightest = Math.max(r, g, b, 1)
  const lift = brightest < 200 ? 200 / brightest : 1
  return `${clamp(r * lift)} ${clamp(g * lift)} ${clamp(b * lift)}`
}

/** The colour a light is shining, or warm white when it does not say. */
export function lightAccent(entity: Entity | undefined): Accent {
  const rgb = entity?.attributes.rgb_color
  if (Array.isArray(rgb) && rgb.length === 3 && rgb.every((part) => typeof part === 'number')) {
    return visible(rgb as [number, number, number])
  }
  const kelvin = numberAttr(entity, 'color_temp_kelvin')
  if (kelvin) {
    return visible(kelvinToRgb(kelvin))
  }
  return accents.light
}
