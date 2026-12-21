import { Music, Pause, Play, SkipBack, SkipForward, Volume2, VolumeX } from 'lucide-react'
import { useCallService, useEntity } from '../hooks'
import { pictureUrl } from '../media'
import { accents } from './color'
import { isUnavailable, nameOf, numberAttr, stringAttr, supports, unavailableText } from './entity'
import Slider from './Slider'
import type { TileLayoutProps } from './Tile'
import clsx from 'clsx'
import { useState, type CSSProperties } from 'react'

// MediaPlayerEntityFeature in Home Assistant.
const PAUSE = 1
const VOLUME_SET = 4
const VOLUME_MUTE = 8
const PREVIOUS = 16
const NEXT = 32
const PLAY = 16384

const idleText: Record<string, string> = { off: 'Off', idle: 'Idle', standby: 'Standby', on: 'On', paused: 'Paused', buffering: 'Loading…' }

interface MediaTileProps extends TileLayoutProps {
  entity: string
  name?: string
}

/** What is playing, with play and pause, skip, and volume. */
export default function MediaTile({ entity: id, name, span = 2, className }: MediaTileProps) {
  const entity = useEntity(id)
  const callService = useCallService()
  const unavailable = isUnavailable(entity)
  const state = entity?.state ?? 'off'
  const playing = state === 'playing'
  const title = stringAttr(entity, 'media_title')
  const artist = stringAttr(entity, 'media_artist') ?? stringAttr(entity, 'media_album_name')
  const app = stringAttr(entity, 'app_name') ?? stringAttr(entity, 'source')
  const volume = numberAttr(entity, 'volume_level')
  const muted = entity?.attributes.is_volume_muted === true
  const artwork = pictureUrl(id, stringAttr(entity, 'entity_picture'))
  const label = nameOf(entity, id, name)
  const active = !unavailable && (playing || state === 'paused')

  const call = (service: string, extra: Record<string, unknown> = {}, expected?: Record<string, unknown>, expectedState?: string) =>
    callService('media_player', service, { entity_id: id, ...extra }, expected || expectedState ? { [id]: { state: expectedState, attributes: expected } } : undefined)

  return (
    <div
      className={clsx('tile', span === 2 && 'col-span-2', className)}
      data-active={playing && !unavailable}
      data-unavailable={unavailable}
      style={{ '--accent': accents.media } as CSSProperties}
    >
      <div className="flex gap-4">
        <div
          className="relative flex h-24 w-24 shrink-0 items-center justify-center overflow-hidden rounded-2xl bg-gradient-to-br from-fuchsia-500/40 via-violet-500/30 to-sky-500/30 shadow-lg"
          aria-hidden
        >
          {artwork ? <Artwork key={artwork} src={artwork} /> : <Music className="h-9 w-9 text-white/80" />}
        </div>
        <div className="min-w-0 flex-1 self-center">
          <p className="text-xs font-medium uppercase tracking-wider text-slate-400">{label}{app ? ` · ${app}` : ''}</p>
          <p className="mt-1 truncate text-lg font-semibold leading-tight text-slate-50">
            {unavailable ? unavailableText(entity) : active ? (title ?? 'Playing') : (idleText[state] ?? state)}
          </p>
          {active && artist && <p className="truncate text-sm text-slate-300">{artist}</p>}
        </div>
      </div>
      {!unavailable && state !== 'off' && (
        <div className="flex items-center gap-2">
          {supports(entity, PREVIOUS) && (
            <button type="button" className="tile-button" onClick={() => call('media_previous_track')} aria-label="Previous track">
              <SkipBack className="h-4 w-4 fill-current" />
            </button>
          )}
          {(supports(entity, PLAY) || supports(entity, PAUSE)) && (
            <button
              type="button"
              className="tile-button h-12 w-12"
              aria-pressed={playing}
              onClick={() => call('media_play_pause', {}, undefined, playing ? 'paused' : 'playing')}
              aria-label={playing ? 'Pause' : 'Play'}
            >
              {playing ? <Pause className="h-5 w-5 fill-current" /> : <Play className="ml-0.5 h-5 w-5 fill-current" />}
            </button>
          )}
          {supports(entity, NEXT) && (
            <button type="button" className="tile-button" onClick={() => call('media_next_track')} aria-label="Next track">
              <SkipForward className="h-4 w-4 fill-current" />
            </button>
          )}
          {volume !== undefined && supports(entity, VOLUME_SET) && (
            <div className="ml-1 flex min-w-0 flex-1 items-center gap-2">
              {supports(entity, VOLUME_MUTE) && (
                <button
                  type="button"
                  className="tile-button h-9 min-w-9 px-0"
                  onClick={() => call('volume_mute', { is_volume_muted: !muted }, { is_volume_muted: !muted })}
                  aria-label={muted ? 'Unmute' : 'Mute'}
                >
                  {muted ? <VolumeX className="h-4 w-4" /> : <Volume2 className="h-4 w-4" />}
                </button>
              )}
              <Slider
                className="flex-1"
                label={`${label} volume`}
                value={Math.round(volume * 100)}
                onCommit={(value) => call('volume_set', { volume_level: value / 100 }, { volume_level: value / 100 })}
              />
            </div>
          )}
        </div>
      )}
    </div>
  )
}

/** Album art, or the music note if it will not load. */
function Artwork({ src }: { src: string }) {
  const [broken, setBroken] = useState(false)
  return broken ? (
    <Music className="h-9 w-9 text-white/80" />
  ) : (
    <img src={src} alt="" onError={() => setBroken(true)} className="h-full w-full object-cover" />
  )
}
