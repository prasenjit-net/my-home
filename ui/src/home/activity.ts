import { useCallback, useEffect, useRef, useState, useSyncExternalStore } from 'react'
import { API_BASE } from '../services/api'
import { useHomeStore } from './hooks'

/** A moment something happened to an entity. See
 * internal/homeassistant/activity.go. */
export interface ActivityChange {
  entity_id: string
  state: string
  /** ISO time. */
  at: string
  /** What an event entity reported, such as person or ding. */
  event_type?: string
}

const REFRESH_MS = 5 * 60000
const RETRY_MS = 60000
/** After one of the entities changes, wait for Home Assistant to record it. */
const SETTLE_MS = 4000

export async function fetchActivity(ids: string[], hours: number, signal?: AbortSignal): Promise<ActivityChange[]> {
  const query = new URLSearchParams({ entities: ids.join(','), hours: String(hours) })
  const response = await fetch(`${API_BASE}/home/activity?${query}`, { signal, cache: 'no-store' })
  if (!response.ok) throw new Error(`HTTP ${response.status}`)
  const body = (await response.json()) as { changes?: ActivityChange[] }
  return body.changes ?? []
}

/**
 * What happened to these entities in the last hours, newest first: detections,
 * doorbell rings, doors. It loads again a few seconds after any of them
 * changes, and every five minutes. Demo pages make it up.
 */
export function useActivity(ids: string[], hours = 12): { changes: ActivityChange[]; failed: boolean } {
  const store = useHomeStore()
  const key = ids.join(',')
  const [changes, setChanges] = useState<ActivityChange[]>([])
  const [failed, setFailed] = useState(false)
  const loaded = useRef(false)

  // A number that moves whenever one of the entities changes.
  const subscribe = useCallback(
    (listener: () => void) => {
      const stops = key.split(',').map((id) => store.subscribeEntity(id, listener))
      return () => stops.forEach((stop) => stop())
    },
    [store, key],
  )
  const version = useSyncExternalStore(subscribe, () =>
    key
      .split(',')
      .map((id) => store.getEntity(id)?.last_changed ?? '')
      .join('|'),
  )

  useEffect(() => {
    if (store.demoActivity) {
      const made = store.demoActivity(key.split(','), hours)
      const timer = setTimeout(() => setChanges(made))
      return () => clearTimeout(timer)
    }
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout>
    const load = () =>
      fetchActivity(key.split(','), hours, controller.signal)
        .then((next) => {
          loaded.current = true
          setChanges(next)
          setFailed(false)
          timer = setTimeout(load, REFRESH_MS)
        })
        .catch(() => {
          if (controller.signal.aborted) return
          loaded.current = true
          setFailed(true)
          timer = setTimeout(load, RETRY_MS)
        })
    // The first load at once; after a change, a moment later.
    timer = setTimeout(load, loaded.current ? SETTLE_MS : 0)
    return () => {
      controller.abort()
      clearTimeout(timer)
    }
  }, [store, key, hours, version])

  return { changes, failed }
}
