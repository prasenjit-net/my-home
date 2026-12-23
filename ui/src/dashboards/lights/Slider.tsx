import { useRef, useState, type CSSProperties, type KeyboardEvent, type PointerEvent } from 'react'
import clsx from 'clsx'

interface SliderProps {
  value: number
  min?: number
  max?: number
  step?: number
  label: string
  /** Called once, when the drag ends or a key is pressed. */
  onCommit: (value: number) => void
  format?: (value: number) => string
  /** The fill's colour, an "r g b" triple such as '251 191 36'. */
  accent?: string
  disabled?: boolean
  className?: string
  /** A track that is itself the scale, such as warm to cool white: shown
   * behind a marker at the value, instead of a fill. */
  scale?: string
}

/**
 * A wide slider for fingers. It shows the drag at once but sends one
 * change, on release, so dragging does not flood Home Assistant. Vertical
 * swipes still scroll the page.
 */
export default function Slider({
  value,
  min = 0,
  max = 100,
  step = 1,
  label,
  onCommit,
  format = (current) => `${Math.round(current)}%`,
  accent,
  disabled = false,
  className,
  scale,
}: SliderProps) {
  const track = useRef<HTMLDivElement>(null)
  const [dragging, setDragging] = useState<number | null>(null)
  const shown = dragging ?? value
  const fraction = max > min ? (Math.min(max, Math.max(min, shown)) - min) / (max - min) : 0

  const valueAt = (clientX: number) => {
    const rect = track.current?.getBoundingClientRect()
    if (!rect || rect.width === 0) {
      return value
    }
    const raw = min + ((clientX - rect.left) / rect.width) * (max - min)
    return Math.min(max, Math.max(min, Math.round(raw / step) * step))
  }

  const onPointerDown = (event: PointerEvent<HTMLDivElement>) => {
    if (disabled) return
    event.currentTarget.setPointerCapture(event.pointerId)
    setDragging(valueAt(event.clientX))
  }
  const onPointerMove = (event: PointerEvent<HTMLDivElement>) => {
    if (dragging !== null) setDragging(valueAt(event.clientX))
  }
  const onPointerUp = (event: PointerEvent<HTMLDivElement>) => {
    if (dragging === null) return
    const next = valueAt(event.clientX)
    setDragging(null)
    if (next !== value) onCommit(next)
  }
  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    const delta = { ArrowRight: step, ArrowUp: step, ArrowLeft: -step, ArrowDown: -step, PageUp: step * 10, PageDown: -step * 10 }[event.key]
    const next = event.key === 'Home' ? min : event.key === 'End' ? max : delta !== undefined ? value + delta : undefined
    if (next === undefined || disabled) return
    event.preventDefault()
    onCommit(Math.min(max, Math.max(min, next)))
  }

  return (
    <div
      ref={track}
      role="slider"
      tabIndex={disabled ? -1 : 0}
      aria-label={label}
      aria-valuemin={min}
      aria-valuemax={max}
      aria-valuenow={Math.round(shown)}
      aria-valuetext={format(shown)}
      aria-disabled={disabled}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={onPointerUp}
      onPointerCancel={() => setDragging(null)}
      onKeyDown={onKeyDown}
      style={{ touchAction: 'pan-y', ...(accent ? ({ '--accent': accent } as CSSProperties) : {}), ...(scale ? { background: scale } : {}) }}
      className={clsx(
        'relative h-11 cursor-pointer select-none overflow-hidden rounded-2xl bg-white/[0.07]',
        disabled && 'pointer-events-none opacity-40',
        className,
      )}
    >
      {scale ? (
        <div
          className={clsx('absolute inset-y-1 w-1.5 -translate-x-1/2 rounded-full bg-white shadow-[0_0_0_2px_rgba(0,0,0,0.35)]', dragging === null && 'transition-[left] duration-300')}
          style={{ left: `calc(0.75rem + (100% - 1.5rem) * ${fraction})` }}
        />
      ) : (
        <div
          className={clsx('absolute inset-y-0 left-0 rounded-2xl', dragging === null && 'transition-[width] duration-300')}
          style={{ width: `${fraction * 100}%`, backgroundColor: 'rgb(var(--accent) / 0.8)' }}
        />
      )}
      <span className="pointer-events-none absolute inset-y-0 left-3 flex items-center text-sm font-semibold tabular-nums text-white drop-shadow-[0_1px_2px_rgba(0,0,0,0.6)]">
        {format(shown)}
      </span>
    </div>
  )
}
