import { useEffect, useState } from 'react'
import { createPortal } from 'react-dom'
import { BellRing, VideoOff, X } from 'lucide-react'
import { useEntity } from '../../home/hooks'
import { useSnapshot } from '../../home/snapshot'
import { isUnavailable, stringAttr } from '../../home/tiles/entity'
import type { CameraDef } from './site'

const timeFormat = new Intl.DateTimeFormat(undefined, { hour: 'numeric', minute: '2-digit', second: '2-digit' })

/** How often the strip's snapshots refresh, and a camera watched large. */
const STRIP_SECONDS = 10
const LARGE_SECONDS = 2
/** How long the doorbell's camera stays up after a ring. */
const DOORBELL_SECONDS = 60

function Picture({ camera, live, seconds, ir, alt }: { camera: CameraDef; live: boolean; seconds: number; ir: boolean; alt: string }) {
  const id = live ? (camera.live ?? camera.picture) : camera.picture
  const entity = useEntity(id)
  const picture = isUnavailable(entity) ? undefined : stringAttr(entity, 'entity_picture')
  const { shown, failed } = useSnapshot(id, picture, seconds)
  return (
    <div className="security-picture" data-ir={ir}>
      {shown ? (
        <img src={shown.src} alt={alt} />
      ) : (
        <div className="security-picture-empty">{failed || !picture ? <VideoOff aria-hidden /> : <span className="security-picture-wait" />}</div>
      )}
      {ir && <span className="security-picture-ir">IR</span>}
      {shown && <span className="security-picture-time">{timeFormat.format(shown.at)}</span>}
    </div>
  )
}

/** The outdoor cameras in a row, refreshing every few seconds. A camera
 * that sees something now is ringed. */
export function CameraStrip({
  cameras,
  active,
  ir,
  onOpen,
}: {
  cameras: CameraDef[]
  active: Set<string>
  ir: (camera: CameraDef) => boolean
  onOpen: (id: string) => void
}) {
  return (
    <ul className="security-cameras" aria-label="Cameras">
      {cameras.map((camera) => (
        <li key={camera.id}>
          <button type="button" className="security-thumb" data-active={active.has(camera.id)} onClick={() => onOpen(camera.id)} aria-label={`Watch ${camera.name} large`}>
            <Picture camera={camera} live={false} seconds={STRIP_SECONDS} ir={ir(camera)} alt={camera.name} />
            <span className="security-thumb-name">
              {active.has(camera.id) && <span className="security-thumb-dot" aria-hidden />}
              {camera.name}
            </span>
          </button>
        </li>
      ))}
    </ul>
  )
}

/** One camera filling the screen, refreshing every two seconds. Escape, a
 * tap outside the picture, or Close closes it. A doorbell ring opens it
 * with a countdown, and closes it after a minute. */
export function CameraViewer({ camera, ir, ring, onClose }: { camera: CameraDef; ir: boolean; ring?: boolean; onClose: () => void }) {
  const [left, setLeft] = useState(DOORBELL_SECONDS)
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => event.key === 'Escape' && onClose()
    window.addEventListener('keydown', onKey)
    return () => window.removeEventListener('keydown', onKey)
  }, [onClose])
  useEffect(() => {
    if (!ring) return
    const started = Date.now()
    const timer = setInterval(() => {
      const remaining = DOORBELL_SECONDS - Math.floor((Date.now() - started) / 1000)
      if (remaining <= 0) onClose()
      else setLeft(remaining)
    }, 1000)
    return () => clearInterval(timer)
  }, [ring, onClose])

  return createPortal(
    <div role="dialog" aria-modal="true" aria-label={ring ? `Doorbell: ${camera.name}` : camera.name} className="security-viewer" data-ring={ring}>
      <button type="button" tabIndex={-1} aria-hidden className="security-viewer-backdrop" onClick={onClose} />
      <header className="security-viewer-head">
        {ring ? (
          <p className="security-viewer-ring">
            <BellRing aria-hidden />
            Someone’s at the door
            <span>Closes in {left} s</span>
          </p>
        ) : (
          <p>{camera.name}</p>
        )}
        <button type="button" onClick={onClose} className="security-viewer-close" aria-label="Close">
          <X aria-hidden />
        </button>
      </header>
      <div className="security-viewer-body">
        <Picture camera={camera} live seconds={LARGE_SECONDS} ir={ir} alt={camera.name} />
      </div>
    </div>,
    document.body,
  )
}
