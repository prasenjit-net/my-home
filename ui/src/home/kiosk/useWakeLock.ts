import { useEffect, useState } from 'react'

/** Why the screen cannot be kept awake, or 'ok'. */
export type WakeLockSupport = 'ok' | 'insecure' | 'unsupported'

export function wakeLockSupport(): WakeLockSupport {
  if (!window.isSecureContext) return 'insecure'
  return 'wakeLock' in navigator ? 'ok' : 'unsupported'
}

/**
 * Keeps the screen on while the page is visible. Browsers release the lock
 * whenever the page is hidden, so it is taken again when the page returns,
 * and on the next tap if the browser refused it, as some do on low battery.
 * Returns whether the screen is being kept on.
 */
export function useWakeLock(enabled: boolean): boolean {
  const [held, setHeld] = useState(false)
  useEffect(() => {
    if (!enabled || wakeLockSupport() !== 'ok') return
    let sentinel: WakeLockSentinel | null = null
    let stopped = false
    const acquire = async () => {
      if (stopped || document.visibilityState !== 'visible' || (sentinel && !sentinel.released)) return
      try {
        const next = await navigator.wakeLock.request('screen')
        if (stopped) {
          void next.release()
          return
        }
        sentinel = next
        setHeld(true)
        next.addEventListener('release', () => {
          if (!stopped) setHeld(false)
        })
      } catch {
        setHeld(false)
      }
    }
    void acquire()
    document.addEventListener('visibilitychange', acquire)
    window.addEventListener('pointerdown', acquire)
    return () => {
      stopped = true
      document.removeEventListener('visibilitychange', acquire)
      window.removeEventListener('pointerdown', acquire)
      void sentinel?.release()
    }
  }, [enabled])
  return held
}
