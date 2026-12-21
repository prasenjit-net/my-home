import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { Maximize2, VideoOff, X } from 'lucide-react'
import clsx from 'clsx'
import { useEntity } from '../hooks'
import { pictureUrl } from '../media'
import { isUnavailable, nameOf, stringAttr } from './entity'
import type { TileLayoutProps } from './Tile'

/** How often an enlarged camera refreshes. */
const ENLARGED_SECONDS = 2

/**
 * Loads a camera's snapshot every few seconds while the page is visible.
 * The new picture replaces the old one only once it has loaded, so the tile
 * never flashes blank.
 */
function useSnapshot(id: string, picture: string | undefined, seconds: number) {
  const [shown, setShown] = useState<{ src: string; at: number }>()
  const [failed, setFailed] = useState(false)
  useEffect(() => {
    if (!picture) return
    let cancelled = false
    let timer: ReturnType<typeof setTimeout>
    const load = () => {
      if (document.visibilityState !== 'visible') {
        timer = setTimeout(load, seconds * 1000)
        return
      }
      const at = Date.now()
      const src = pictureUrl(id, picture, at)
      if (!src) return
      const image = new Image()
      image.onload = () => {
        if (cancelled) return
        setShown({ src, at })
        setFailed(false)
        timer = setTimeout(load, seconds * 1000)
      }
      image.onerror = () => {
        if (cancelled) return
        setFailed(true)
        timer = setTimeout(load, Math.max(seconds, 10) * 1000)
      }
      image.src = src
    }
    load()
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [id, picture, seconds])
  return { shown, failed }
}

const clock = (at: number) => new Date(at).toLocaleTimeString([], { hour: 'numeric', minute: '2-digit', second: '2-digit' })

interface CameraTileProps extends TileLayoutProps {
  entity: string
  name?: string
  /** Seconds between snapshots. Default 10. */
  refreshSeconds?: number
}

/** A camera's latest snapshot. Tap to watch it large, refreshing faster.
 * It takes two columns and two rows, so small tiles stack beside it. */
export default function CameraTile({ entity: id, name, refreshSeconds = 10, span = 2, className }: CameraTileProps) {
  const entity = useEntity(id)
  const [enlarged, setEnlarged] = useState(false)
  const unavailable = isUnavailable(entity)
  const picture = unavailable ? undefined : stringAttr(entity, 'entity_picture')
  const { shown, failed } = useSnapshot(id, enlarged ? undefined : picture, refreshSeconds)
  const label = nameOf(entity, id, name)
  const recording = entity?.state === 'recording' || entity?.state === 'streaming'

  return (
    <div className={clsx('tile overflow-hidden p-0', span === 2 && 'col-span-2 row-span-2', className)} data-unavailable={unavailable}>
      <button
        type="button"
        onClick={() => setEnlarged(true)}
        disabled={!picture}
        className="tile-press group relative block h-full min-h-[12rem] w-full flex-1 overflow-hidden rounded-[1.5rem] bg-black/40 text-left"
        aria-label={`Watch ${label} large`}
      >
        {shown ? (
          <img src={shown.src} alt={label} className="absolute inset-0 h-full w-full object-cover" />
        ) : (
          <div className="absolute inset-0 flex items-center justify-center text-slate-500">
            {unavailable || failed ? <VideoOff className="h-8 w-8" aria-hidden /> : <span className="h-8 w-8 animate-pulse rounded-full bg-white/10" />}
          </div>
        )}
        <div className="absolute inset-x-0 bottom-0 flex items-end justify-between gap-3 bg-gradient-to-t from-black/80 via-black/30 to-transparent px-4 pb-3 pt-10">
          <div className="min-w-0">
            <p className="truncate font-semibold text-white">{label}</p>
            <p className="text-xs text-slate-300">
              {unavailable ? 'Unavailable' : failed ? 'No picture' : shown ? `Updated ${clock(shown.at)}` : 'Loading…'}
            </p>
          </div>
          {recording && (
            <span className="flex items-center gap-1.5 rounded-full bg-black/50 px-2 py-1 text-[0.65rem] font-semibold uppercase tracking-wider text-white">
              <span className="h-1.5 w-1.5 rounded-full bg-red-500" /> Rec
            </span>
          )}
        </div>
        {picture && <Maximize2 className="absolute right-3 top-3 h-4 w-4 text-white/70 opacity-0 transition-opacity group-hover:opacity-100" aria-hidden />}
      </button>
      {enlarged && picture && <Enlarged id={id} picture={picture} label={label} onClose={() => setEnlarged(false)} />}
    </div>
  )
}

function Enlarged({ id, picture, label, onClose }: { id: string; picture: string; label: string; onClose: () => void }) {
  const { shown, failed } = useSnapshot(id, picture, ENLARGED_SECONDS)
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => event.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])
  return createPortal(
    <div role="dialog" aria-modal="true" aria-label={label} className="fixed inset-0 z-[70] flex flex-col bg-black/95 p-4 sm:p-8">
      {/* A tap anywhere closes it: the picture and text let taps through to
          this backdrop. Escape closes it from the keyboard. */}
      <button type="button" tabIndex={-1} aria-hidden className="absolute inset-0 cursor-default" onClick={onClose} />
      <div className="pointer-events-none relative flex items-center justify-between gap-4 pb-4 text-white">
        <div>
          <p className="text-lg font-semibold">{label}</p>
          <p className="text-sm text-slate-400">{failed ? 'No picture' : shown ? `Updated ${clock(shown.at)}` : 'Loading…'}</p>
        </div>
        <button type="button" onClick={onClose} className="tile-button pointer-events-auto" aria-label="Close">
          <X className="h-5 w-5" />
        </button>
      </div>
      <div className="pointer-events-none relative flex min-h-0 flex-1 items-center justify-center">
        {shown && <img src={shown.src} alt={label} className="max-h-full max-w-full rounded-2xl object-contain" />}
      </div>
    </div>,
    document.body,
  )
}
