import type { Entity } from '../types'

/** States Home Assistant uses when it cannot reach a device. */
export const isUnavailable = (entity: Entity | undefined) =>
  !entity || entity.state === 'unavailable' || entity.state === 'unknown'

export const domainOf = (id: string) => id.slice(0, id.indexOf('.'))

export const nameOf = (entity: Entity | undefined, id: string, override?: string) =>
  override ?? (typeof entity?.attributes.friendly_name === 'string' ? entity.attributes.friendly_name : id)

export function numberAttr(entity: Entity | undefined, name: string): number | undefined {
  const value = entity?.attributes[name]
  return typeof value === 'number' && Number.isFinite(value) ? value : undefined
}

export function stringAttr(entity: Entity | undefined, name: string): string | undefined {
  const value = entity?.attributes[name]
  return typeof value === 'string' && value !== '' ? value : undefined
}

export function listAttr(entity: Entity | undefined, name: string): string[] {
  const value = entity?.attributes[name]
  return Array.isArray(value) ? value.filter((item): item is string => typeof item === 'string') : []
}

/** Whether supported_features includes a flag. Missing means unknown, so
 * the control is shown. */
export function supports(entity: Entity | undefined, flag: number) {
  const features = numberAttr(entity, 'supported_features')
  return features === undefined || (features & flag) !== 0
}

/** Status text for a tile whose entity cannot be shown. */
export const unavailableText = (entity: Entity | undefined) => (entity ? 'Unavailable' : 'Not in Home Assistant')

const decimals = new Map<number, Intl.NumberFormat>()

export function formatNumber(value: number, precision = 1) {
  let format = decimals.get(precision)
  if (!format) {
    format = new Intl.NumberFormat(undefined, { maximumFractionDigits: precision })
    decimals.set(precision, format)
  }
  return format.format(value)
}
