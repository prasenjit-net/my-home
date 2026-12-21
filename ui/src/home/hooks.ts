import { useCallback, useContext, useEffect, useSyncExternalStore } from 'react'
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
