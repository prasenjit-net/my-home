import { useEffect, useMemo, useState } from 'react'
import { useHomeStore } from './hooks'
import { fetchHistory, type HistoryPoints } from './media'

const REFRESH_MS = 10 * 60000

/** The time, updated every interval: for drawing against "now" without
 * reading the clock while rendering. */
export function useNow(intervalMs: number) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), intervalMs)
    return () => clearInterval(timer)
  }, [intervalMs])
  return now
}

/**
 * An entity's recent numeric values: the history Home Assistant recorded,
 * then each live change as it arrives, so a line moves without waiting for
 * the next fetch. Demo pages have no history, so they show only live changes.
 */
export function useTrend(id: string, hours: number, now: number): HistoryPoints {
  const store = useHomeStore()
  const [history, setHistory] = useState<HistoryPoints>([])
  const [live, setLive] = useState<HistoryPoints>([])

  useEffect(() => {
    if (store.demoHistory) {
      const points = store.demoHistory(id, hours)
      const timer = setTimeout(() => setHistory(points))
      return () => clearTimeout(timer)
    }
    const controller = new AbortController()
    const load = () =>
      fetchHistory(id, hours, controller.signal)
        .then((points) => {
          setHistory(points)
          setLive([])
        })
        .catch(() => {})
    void load()
    const timer = setInterval(load, REFRESH_MS)
    return () => {
      controller.abort()
      clearInterval(timer)
    }
  }, [store, id, hours])

  useEffect(() => {
    const record = () => {
      const entity = store.getEntity(id)
      const value = entity ? Number(entity.state) : NaN
      const at = entity ? Date.parse(entity.last_updated) : NaN
      if (!entity || entity.state.trim() === '' || !Number.isFinite(value) || !Number.isFinite(at)) return
      setLive((points) => (points.length > 0 && points[points.length - 1][0] >= at ? points : [...points, [at, value]]))
    }
    const untrack = store.track(id)
    const unsubscribe = store.subscribeEntity(id, record)
    record()
    return () => {
      unsubscribe()
      untrack()
    }
  }, [store, id])

  return useMemo(() => {
    const cutoff = now - hours * 3600000
    const last = history.length > 0 ? history[history.length - 1][0] : 0
    return [...history, ...live.filter(([time]) => time > last)].filter(([time]) => time >= cutoff)
  }, [history, live, hours, now])
}
