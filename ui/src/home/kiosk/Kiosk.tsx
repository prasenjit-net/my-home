import { useEffect, useRef, useState, type MouseEvent, type PointerEvent, type ReactNode } from 'react'
import { MoonStar, X } from 'lucide-react'
import { defaultKioskOptions, lastOccurrence, onWakeScreen, withinTimes, type KioskOptions } from './options'
import { useWakeLock, wakeLockSupport } from './useWakeLock'

/** How often the kiosk checks the time and how long the page has been idle. */
const TICK_MS = 15000
/** How long a tap keeps a dimmed screen bright. */
const WAKE_MS = 60000
/** How idle the page must be before the daily reload. */
const RELOAD_IDLE_MS = 60000
const SHIFT_MS = 5 * 60000
/** Small offsets, in pixels, that the content cycles through. */
const SHIFTS = [
  [0, 0],
  [1, 1],
  [2, 0],
  [1, -1],
  [0, -2],
  [-1, -1],
  [-2, 0],
  [-1, 1],
] as const
const HINT_MS = 15000

interface KioskProps {
  options?: KioskOptions
  children: ReactNode
}

/**
 * Wall tablet behaviour, for a dashboard opened with ?kiosk: keep the screen
 * on, go full-screen on the first tap, dim at night, return to the top when
 * left alone, reload once a night, and shift the content now and then
 * against burn-in.
 */
export default function Kiosk({ options, children }: KioskProps) {
  const settings = { ...defaultKioskOptions, ...options }
  const { dim, returnToTopAfterSeconds, dailyReloadAt, pixelShift } = settings
  const awake = useWakeLock(true)
  const [now, setNow] = useState(() => new Date())
  const [awakeUntil, setAwakeUntil] = useState(0)
  const [shift, setShift] = useState(0)
  const [hint, setHint] = useState(() => wakeLockSupport() !== 'ok')
  // After the waking tap, the overlay stays, invisible, until that tap's
  // click has fired: otherwise the click would land on the tile beneath.
  const [swallowing, setSwallowing] = useState(false)
  const lastTouch = useRef(0)
  const loadedAt = useRef(0)
  const scrolledBack = useRef(false)

  const inDimHours = dim !== false && withinTimes(now, dim.from, dim.to)
  const dimmed = inDimHours && now.getTime() >= awakeUntil

  // The page is a kiosk: no rubber-band scrolling, text selection, or
  // long-press menus.
  useEffect(() => {
    document.documentElement.classList.add('kiosk')
    return () => document.documentElement.classList.remove('kiosk')
  }, [])

  useEffect(() => {
    lastTouch.current = Date.now()
    loadedAt.current = Date.now()
    const onTouch = () => {
      lastTouch.current = Date.now()
      scrolledBack.current = false
      // A tap while awake at night keeps the screen bright a while longer.
      setAwakeUntil((until) => (until > Date.now() ? Date.now() + WAKE_MS : until))
      const root = document.documentElement
      if (!document.fullscreenElement && root.requestFullscreen) {
        root.requestFullscreen({ navigationUI: 'hide' }).catch(() => {})
      }
    }
    window.addEventListener('pointerdown', onTouch, { capture: true })
    return () => window.removeEventListener('pointerdown', onTouch, { capture: true })
  }, [])

  useEffect(() => {
    const timer = setInterval(() => {
      const current = new Date()
      setNow(current)
      const idle = current.getTime() - lastTouch.current
      if (returnToTopAfterSeconds > 0 && idle >= returnToTopAfterSeconds * 1000 && !scrolledBack.current) {
        scrolledBack.current = true
        if (window.scrollY > 0) window.scrollTo({ top: 0, behavior: 'smooth' })
      }
      if (dailyReloadAt) {
        const due = lastOccurrence(current, dailyReloadAt)
        if (due && due.getTime() > loadedAt.current && idle >= RELOAD_IDLE_MS) {
          window.location.reload()
        }
      }
    }, TICK_MS)
    return () => clearInterval(timer)
  }, [returnToTopAfterSeconds, dailyReloadAt])

  // The page can wake the screen itself, for the doorbell.
  useEffect(
    () =>
      onWakeScreen(() => {
        setAwakeUntil(Date.now() + WAKE_MS)
        setNow(new Date())
      }),
    [],
  )

  useEffect(() => {
    if (!pixelShift) return
    const timer = setInterval(() => setShift((index) => (index + 1) % SHIFTS.length), SHIFT_MS)
    return () => clearInterval(timer)
  }, [pixelShift])

  useEffect(() => {
    if (!swallowing) return
    // A drag never clicks; do not leave the overlay up waiting for one.
    const timer = setTimeout(() => setSwallowing(false), 1000)
    return () => clearTimeout(timer)
  }, [swallowing])

  useEffect(() => {
    if (!hint) return
    const timer = setTimeout(() => setHint(false), HINT_MS)
    return () => clearTimeout(timer)
  }, [hint])

  // The first tap on a dimmed screen only wakes it, so nothing is switched
  // by someone feeling their way in the dark.
  const wake = (event: PointerEvent) => {
    event.preventDefault()
    event.stopPropagation()
    setSwallowing(true)
    setAwakeUntil(Date.now() + WAKE_MS)
    setNow(new Date())
  }
  const swallow = (event: MouseEvent) => {
    event.preventDefault()
    event.stopPropagation()
    setSwallowing(false)
  }

  const [x, y] = pixelShift ? SHIFTS[shift] : SHIFTS[0]
  const brightness = dim === false ? 1 : (dim.brightness ?? 0.25)
  return (
    <>
      <div style={{ transform: `translate(${x}px, ${y}px)`, transition: 'transform 2s ease' }}>{children}</div>
      {(dimmed || swallowing) && (
        <div
          role="button"
          tabIndex={0}
          aria-label="Wake the screen"
          onPointerDown={dimmed ? wake : undefined}
          onClick={swallow}
          onKeyDown={(event) => event.key === 'Enter' && setAwakeUntil(Date.now() + WAKE_MS)}
          className="fixed inset-0 z-[60] flex items-end justify-center pb-10 transition-opacity duration-1000"
          style={{ backgroundColor: dimmed ? `rgb(0 0 0 / ${1 - Math.min(1, Math.max(0.05, brightness))})` : 'transparent' }}
        >
          {dimmed && (
            <span className="flex items-center gap-2 text-sm text-slate-500">
              <MoonStar className="h-4 w-4" aria-hidden />
              Tap to wake
            </span>
          )}
        </div>
      )}
      {hint && !awake && (
        <div role="status" className="fixed bottom-4 left-4 z-50 flex max-w-sm items-start gap-3 rounded-2xl bg-slate-800/95 px-4 py-3 text-sm text-slate-200 shadow-2xl ring-1 ring-white/10">
          <p className="flex-1">
            {wakeLockSupport() === 'insecure'
              ? 'This screen may turn itself off: browsers keep a page awake only over HTTPS. Use HTTPS, or turn on the tablet’s stay-awake setting.'
              : 'This browser cannot keep the screen awake. Turn on the tablet’s stay-awake setting.'}
          </p>
          <button type="button" onClick={() => setHint(false)} className="-m-1 rounded-lg p-1 hover:bg-white/10" aria-label="Dismiss">
            <X className="h-4 w-4" />
          </button>
        </div>
      )}
    </>
  )
}
