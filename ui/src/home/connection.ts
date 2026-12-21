import { API_BASE } from '../services/api'
import type { HomeStore } from './store'
import type { HomeAssistantStatus, Snapshot, StateChange } from './types'

const MIN_BACKOFF_MS = 1000
const MAX_BACKOFF_MS = 30000

export interface StreamOptions {
  /** The entities to follow, or 'all'. */
  follow: string[] | 'all'
  /** Called when the server reports a different build than it did at first. */
  onNewBuild?: () => void
}

/**
 * Opens /api/home/stream and feeds it into store until the returned function
 * is called. EventSource retries dropped connections by itself, but gives up
 * for good on an HTTP error, such as a proxy's 502 while the server
 * restarts, so this reopens it with backoff. It also reopens at once when a
 * sleeping tablet wakes or comes back online.
 */
export function openHomeStream(store: HomeStore, options: StreamOptions) {
  const query = options.follow === 'all' ? '' : `?entities=${options.follow.map(encodeURIComponent).join(',')}`
  const url = `${API_BASE}/home/stream${query}`
  let source: EventSource | null = null
  let retry: ReturnType<typeof setTimeout> | undefined
  let backoff = MIN_BACKOFF_MS
  let firstBuild: string | undefined
  let closed = false

  const parse = <T,>(event: Event) => JSON.parse((event as MessageEvent<string>).data) as T

  const connect = () => {
    clearTimeout(retry)
    source?.close()
    const next = new EventSource(url)
    source = next
    next.addEventListener('snapshot', (event) => {
      const snapshot = parse<Snapshot>(event)
      backoff = MIN_BACKOFF_MS
      if (firstBuild === undefined) {
        firstBuild = snapshot.build
      } else if (snapshot.build !== firstBuild) {
        options.onNewBuild?.()
      }
      store.applySnapshot(snapshot)
    })
    next.addEventListener('state', (event) => store.applyChange(parse<StateChange>(event)))
    next.addEventListener('status', (event) => store.applyStatus(parse<HomeAssistantStatus>(event)))
    next.onerror = () => {
      if (closed || source !== next) {
        return
      }
      if (store.getConnection().stream === 'live') {
        store.setStream('reconnecting')
      }
      if (next.readyState === EventSource.CLOSED) {
        retry = setTimeout(connect, backoff)
        backoff = Math.min(backoff * 2, MAX_BACKOFF_MS)
      }
    }
  }

  const reconnectIfDown = () => {
    if (!closed && document.visibilityState === 'visible' && store.getConnection().stream !== 'live') {
      backoff = MIN_BACKOFF_MS
      connect()
    }
  }

  document.addEventListener('visibilitychange', reconnectIfDown)
  window.addEventListener('online', reconnectIfDown)
  connect()

  return () => {
    closed = true
    clearTimeout(retry)
    source?.close()
    document.removeEventListener('visibilitychange', reconnectIfDown)
    window.removeEventListener('online', reconnectIfDown)
  }
}
