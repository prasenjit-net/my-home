import { useEffect, useState } from 'react'
import { useHomeStore } from './hooks'
import { fetchForecast, type ForecastEntry, type ForecastKind } from './media'

/** The server keeps a forecast for ten minutes; asking more often gains nothing. */
const REFRESH_MS = 10 * 60000
/** After a failure, try again sooner than the usual refresh. */
const RETRY_MS = 60000

/**
 * A weather entity's forecast, refreshed every ten minutes. Empty until it
 * arrives, and kept as it was when a refresh fails. Demo pages make one up.
 */
export function useForecast(id: string, kind: ForecastKind): ForecastEntry[] {
  const store = useHomeStore()
  const [forecast, setForecast] = useState<ForecastEntry[]>([])

  useEffect(() => {
    if (store.demoForecast) {
      const entries = store.demoForecast(id, kind)
      const timer = setTimeout(() => setForecast(entries))
      return () => clearTimeout(timer)
    }
    const controller = new AbortController()
    let timer: ReturnType<typeof setTimeout>
    const load = () =>
      fetchForecast(id, kind, controller.signal)
        .then((entries) => {
          setForecast(entries)
          timer = setTimeout(load, REFRESH_MS)
        })
        .catch(() => {
          if (!controller.signal.aborted) timer = setTimeout(load, RETRY_MS)
        })
    void load()
    return () => {
      controller.abort()
      clearTimeout(timer)
    }
  }, [store, id, kind])

  return forecast
}
