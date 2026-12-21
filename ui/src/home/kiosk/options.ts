/** How a dashboard behaves on a wall tablet, opened with ?kiosk. */
export interface KioskOptions {
  /** Dim between these local times ("HH:MM"), to brightness from 0 to 1.
   * The first tap while dimmed only wakes the screen. false never dims. */
  dim?: { from: string; to: string; brightness?: number } | false
  /** Scroll back to the top after this many seconds without a touch. 0 stays put. */
  returnToTopAfterSeconds?: number
  /** Reload once a day at this local time ("HH:MM"), if nobody is using the
   * dashboard, so a tablet left on for weeks starts fresh. false never reloads. */
  dailyReloadAt?: string | false
  /** Move the content a pixel or two every few minutes, against burn-in on
   * OLED screens. */
  pixelShift?: boolean
}

export const defaultKioskOptions: Required<KioskOptions> = {
  dim: { from: '22:30', to: '06:30', brightness: 0.25 },
  returnToTopAfterSeconds: 120,
  dailyReloadAt: '03:30',
  pixelShift: true,
}

/** Minutes after midnight for "HH:MM", or undefined when it is not a time. */
export function minutesOf(time: string): number | undefined {
  const match = /^(\d{1,2}):(\d{2})$/.exec(time.trim())
  if (!match) return undefined
  const hours = Number(match[1])
  const minutes = Number(match[2])
  return hours < 24 && minutes < 60 ? hours * 60 + minutes : undefined
}

/** Whether a moment falls between two times of day, across midnight too. */
export function withinTimes(at: Date, from: string, to: string): boolean {
  const start = minutesOf(from)
  const end = minutesOf(to)
  if (start === undefined || end === undefined || start === end) return false
  const now = at.getHours() * 60 + at.getMinutes()
  return start < end ? now >= start && now < end : now >= start || now < end
}

/** The most recent past occurrence of a time of day, at or before at. */
export function lastOccurrence(at: Date, time: string): Date | undefined {
  const minutes = minutesOf(time)
  if (minutes === undefined) return undefined
  const occurrence = new Date(at)
  occurrence.setHours(Math.floor(minutes / 60), minutes % 60, 0, 0)
  if (occurrence > at) occurrence.setDate(occurrence.getDate() - 1)
  return occurrence
}

const WAKE_EVENT = 'my-home:wake'

/** Brightens a dimmed wall tablet for a minute, as a tap would, for something
 * worth seeing, such as the doorbell. Outside a kiosk it does nothing. */
export function wakeScreen() {
  window.dispatchEvent(new Event(WAKE_EVENT))
}

/** Calls onWake whenever wakeScreen is called. */
export function onWakeScreen(onWake: () => void) {
  window.addEventListener(WAKE_EVENT, onWake)
  return () => window.removeEventListener(WAKE_EVENT, onWake)
}
