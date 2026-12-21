import { API_BASE } from '../services/api'

/** A short, stable hash, so a cache key need not carry the picture's URL,
 * which can include a Home Assistant token. */
function hash(text: string) {
  let value = 2166136261
  for (let index = 0; index < text.length; index++) {
    value = Math.imul(value ^ text.charCodeAt(index), 16777619)
  }
  return (value >>> 0).toString(36)
}

/**
 * The URL for an entity's picture: album art, a person's photo, or a camera
 * snapshot. Home Assistant's own pictures need its token, so they come
 * through my-home; full URLs elsewhere load directly. Pass version to fetch
 * a fresh copy, such as the time for a camera.
 */
export function pictureUrl(entityId: string, picture: string | undefined, version?: string | number) {
  if (!picture) return undefined
  if (/^(https?:\/\/|data:image\/)/.test(picture)) return picture
  return `${API_BASE}/home/entities/${entityId}/picture?v=${version ?? hash(picture)}`
}

/** [unix milliseconds, value] pairs, oldest first. */
export type HistoryPoints = [number, number][]

export async function fetchHistory(entityId: string, hours: number, signal?: AbortSignal): Promise<HistoryPoints> {
  const response = await fetch(`${API_BASE}/home/entities/${entityId}/history?hours=${hours}`, { signal })
  if (!response.ok) throw new Error(`HTTP ${response.status}`)
  const body = (await response.json()) as { points?: HistoryPoints }
  return body.points ?? []
}
