import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react'

interface PressOptions {
  onTap?: () => void
  onHold?: () => void
  /** How long a press must last to count as a hold. */
  holdMs?: number
}

/** How far a finger may move, in pixels, before a press becomes a scroll
 * or a swipe. */
const SLOP = 10

/**
 * A tap, or a press held for holdMs. A hold does not also tap. Moving the
 * finger cancels both, so presses do not get in the way of scrolling and
 * swiping. Enter or Space taps; Shift with either holds.
 */
export function usePress({ onTap, onHold, holdMs = 550 }: PressOptions) {
  const [holding, setHolding] = useState(false)
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const start = useRef<{ x: number; y: number; held: boolean } | null>(null)

  useEffect(() => () => clearTimeout(timer.current), [])

  const cancel = () => {
    clearTimeout(timer.current)
    start.current = null
    setHolding(false)
  }

  return {
    holding,
    handlers: {
      onPointerDown: (event: PointerEvent<Element>) => {
        if (event.button !== 0) return
        start.current = { x: event.clientX, y: event.clientY, held: false }
        if (onHold) {
          setHolding(true)
          timer.current = setTimeout(() => {
            if (!start.current) return
            start.current.held = true
            setHolding(false)
            navigator.vibrate?.(15)
            onHold()
          }, holdMs)
        }
      },
      onPointerMove: (event: PointerEvent<Element>) => {
        const from = start.current
        if (from && !from.held && Math.hypot(event.clientX - from.x, event.clientY - from.y) > SLOP) cancel()
      },
      onPointerUp: () => {
        const from = start.current
        cancel()
        if (from && !from.held) onTap?.()
      },
      onPointerLeave: cancel,
      onPointerCancel: cancel,
      onContextMenu: (event: { preventDefault: () => void }) => {
        // A long press on a touch screen opens no menu.
        if (onHold) event.preventDefault()
      },
      onKeyDown: (event: KeyboardEvent<Element>) => {
        if (event.key !== 'Enter' && event.key !== ' ') return
        event.preventDefault()
        if (event.shiftKey && onHold) onHold()
        else onTap?.()
      },
    },
  }
}
