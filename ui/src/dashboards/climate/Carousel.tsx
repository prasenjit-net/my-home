import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import clsx from 'clsx'
import type { ZoneState } from './zones'

interface CarouselProps {
  states: ZoneState[]
  selected: string
  onSelect: (id: string) => void
  /** One zone's slide, such as its dial. */
  slide: (state: ZoneState, active: boolean) => ReactNode
}

/** How long the track must be still before a swipe counts as a choice. */
const SETTLE_MS = 140

/**
 * One zone at a time, swiped sideways, with its neighbours peeking in at the
 * edges. Swiping chooses the zone; choosing it elsewhere, such as in the
 * zones tray, slides to it.
 */
export default function Carousel({ states, selected, onSelect, slide }: CarouselProps) {
  const track = useRef<HTMLDivElement>(null)
  const slides = useRef<(HTMLDivElement | null)[]>([])
  // The zone the track rests on, so a slide this carousel started is not
  // mistaken for a choice made elsewhere.
  const resting = useRef(selected)
  const settle = useRef<ReturnType<typeof setTimeout>>(undefined)
  const index = Math.max(0, states.findIndex((state) => state.zone.id === selected))
  // The slide nearest the middle while swiping, so it lights up at once.
  const [live, setLive] = useState(index)

  const offsetOf = (at: number) => {
    const element = slides.current[at]
    const container = track.current
    return element && container ? element.offsetLeft - (container.clientWidth - element.clientWidth) / 2 : 0
  }
  const nearest = () => {
    const container = track.current
    if (!container) return 0
    let best = 0
    states.forEach((_, at) => {
      if (Math.abs(offsetOf(at) - container.scrollLeft) < Math.abs(offsetOf(best) - container.scrollLeft)) best = at
    })
    return best
  }

  // Start on the chosen zone, before the first paint.
  useLayoutEffect(() => {
    track.current?.scrollTo({ left: offsetOf(index) })
    // Only on mount: later changes slide smoothly, below.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  useEffect(() => {
    if (resting.current === selected) return
    resting.current = selected
    const smooth = !window.matchMedia('(prefers-reduced-motion: reduce)').matches
    track.current?.scrollTo({ left: offsetOf(index), behavior: smooth ? 'smooth' : 'auto' })
    // offsetOf reads the DOM; index follows selected.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selected])

  useEffect(() => () => clearTimeout(settle.current), [])

  const onScroll = () => {
    setLive(nearest())
    clearTimeout(settle.current)
    settle.current = setTimeout(() => {
      const id = states[nearest()].zone.id
      if (id !== resting.current) {
        resting.current = id
        onSelect(id)
      }
    }, SETTLE_MS)
  }

  return (
    <div className="climate-carousel">
      <div ref={track} className="climate-carousel-track" onScroll={onScroll}>
        {states.map((state, at) => (
          <div
            key={state.zone.id}
            ref={(element) => {
              slides.current[at] = element
            }}
            className={clsx('climate-carousel-slide', at === live && 'climate-carousel-slide-active')}
            aria-current={at === live}
            // A tap on a neighbour brings it in, rather than reaching its controls.
            onClickCapture={(event) => {
              if (at === live) return
              event.preventDefault()
              event.stopPropagation()
              onSelect(state.zone.id)
            }}
          >
            {slide(state, at === live)}
          </div>
        ))}
      </div>
      <div className="climate-carousel-dots" role="tablist" aria-label="Zones">
        {states.map((state, at) => (
          <button
            key={state.zone.id}
            type="button"
            role="tab"
            aria-selected={at === live}
            aria-label={state.zone.name}
            data-activity={state.activity}
            onClick={() => onSelect(state.zone.id)}
          />
        ))}
      </div>
    </div>
  )
}
