import { useCallback, useContext, useEffect, useRef, useSyncExternalStore } from 'react'
import { HomeStoreContext } from './context'
import type { Entity, HomeConnection, HomeError, Optimistic, ServiceData } from './types'

export function useHomeStore() {
  const store = useContext(HomeStoreContext)
  if (!store) {
    throw new Error('Home hooks must be used inside <HomeProvider>.')
  }
  return store
}

/**
 * One entity, live. Using it also tells the page's stream to follow the
 * entity, so a dashboard never lists its entities separately. Undefined
 * until the entity arrives, or when Home Assistant does not have it.
 */
export function useEntity(id: string): Entity | undefined {
  const store = useHomeStore()
  useEffect(() => store.track(id), [store, id])
  const subscribe = useCallback((listener: () => void) => store.subscribeEntity(id, listener), [store, id])
  return useSyncExternalStore(subscribe, () => store.getEntity(id))
}

/** Several entities, live, in the order given. For summaries such as
 * "3 lights on". */
export function useEntities(ids: string[]): (Entity | undefined)[] {
  const store = useHomeStore()
  const key = ids.join(',')
  useEffect(() => {
    const untrack = (key ? key.split(',') : []).map((id) => store.track(id))
    return () => untrack.forEach((stop) => stop())
  }, [store, key])
  const subscribe = useCallback(
    (listener: () => void) => {
      const stops = (key ? key.split(',') : []).map((id) => store.subscribeEntity(id, listener))
      return () => stops.forEach((stop) => stop())
    },
    [store, key],
  )
  // useSyncExternalStore needs the same array back until something changes.
  const cache = useRef<(Entity | undefined)[]>([])
  const read = useCallback(() => {
    const next = (key ? key.split(',') : []).map((id) => store.getEntity(id))
    const previous = cache.current
    if (previous.length === next.length && previous.every((entity, index) => entity === next[index])) {
      return previous
    }
    cache.current = next
    return next
  }, [store, key])
  return useSyncExternalStore(subscribe, read)
}

/** Every entity ID the page has, sorted. Pages that follow 'all' use it. */
export function useEntityIds(): string[] {
  const store = useHomeStore()
  return useSyncExternalStore(store.subscribeIds, store.getIds)
}

/** Whether the page is streaming, and Home Assistant's connection status. */
export function useHomeConnection(): HomeConnection {
  const store = useHomeStore()
  return useSyncExternalStore(store.subscribeConnection, store.getConnection)
}

/** The latest failed change, until it is dismissed or replaced. */
export function useHomeError(): [HomeError | null, (id: number) => void] {
  const store = useHomeStore()
  const error = useSyncExternalStore(store.subscribeError, store.getError)
  const dismiss = useCallback((id: number) => store.dismissError(id), [store])
  return [error, dismiss]
}

/**
 * Returns a function that calls a Home Assistant service. Pass optimistic to
 * show the expected result at once. It resolves false when the call failed;
 * the error is already shown to the user.
 */
export function useCallService() {
  const store = useHomeStore()
  return useCallback(
    (domain: string, service: string, data: ServiceData, optimistic?: Optimistic) =>
      store.callService(domain, service, data, optimistic),
    [store],
  )
}
