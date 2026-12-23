import { useEffect, useState, type ReactNode } from 'react'
import { openHomeStream } from './connection'
import { HomeStoreContext } from './context'
import { startDemo } from './demo'
import { byId, HomeStore } from './store'
import type { HassState } from './types'

/** A dashboard's components mount over a few frames, more so when it is
 * lazy-loaded. Wait this long after the last new entity before (re)opening
 * the stream. */
const SETTLE_MS = 50

interface HomeProviderProps {
  /** Reload the page when the server is redeployed, so wall tablets pick up
   * dashboard changes without anyone touching them. */
  reloadOnNewBuild?: boolean
  /** Loads pretend entities to run against instead of Home Assistant. */
  demo?: () => Promise<HassState[]>
  children: ReactNode
}

/** Streams the entities the page's components use from Home Assistant, or
 * runs the page against pretend ones. */
export default function HomeProvider({ reloadOnNewBuild = true, demo, children }: HomeProviderProps) {
  const [store] = useState(() => new HomeStore())

  useEffect(() => {
    if (demo) {
      let stop: (() => void) | undefined
      let cancelled = false
      void demo().then((states) => {
        if (!cancelled) {
          stop = startDemo(store, states)
        }
      })
      return () => {
        cancelled = true
        stop?.()
      }
    }
    const onNewBuild = reloadOnNewBuild ? () => window.location.reload() : undefined

    let following = new Set<string>()
    let close: (() => void) | undefined
    let settle: ReturnType<typeof setTimeout> | undefined
    // Reopen only when a component needs an entity the stream does not
    // follow. Extra entities after a component unmounts cost little.
    const update = () => {
      const tracked = store.trackedIds()
      if (tracked.length === 0 || tracked.every((id) => following.has(id))) {
        return
      }
      following = new Set([...following, ...tracked])
      close?.()
      close = openHomeStream(store, { follow: [...following].sort(byId), onNewBuild })
    }
    const schedule = () => {
      clearTimeout(settle)
      settle = setTimeout(update, SETTLE_MS)
    }
    const unsubscribe = store.subscribeTracked(schedule)
    schedule()
    return () => {
      unsubscribe()
      clearTimeout(settle)
      close?.()
    }
  }, [store, reloadOnNewBuild, demo])

  useEffect(() => () => store.dispose(), [store])

  return <HomeStoreContext.Provider value={store}>{children}</HomeStoreContext.Provider>
}
