import { useEffect, useState } from 'react'
import { Check, Sparkles, type LucideIcon } from 'lucide-react'
import { useCallService, useEntity } from '../hooks'
import { accents, type Accent } from './color'
import { domainOf, isUnavailable, nameOf } from './entity'
import Tile, { type TileLayoutProps } from './Tile'

const CONFIRM_MS = 1800

interface SceneButtonProps extends TileLayoutProps {
  /** A scene, or anything else started with turn_on. */
  entity: string
  name?: string
  icon?: LucideIcon
  accent?: Accent
  description?: string
}

/** One tap starts a scene. The tile lights up briefly to confirm. */
export default function SceneButton({ entity: id, name, icon = Sparkles, accent = accents.scene, description, className, ...layout }: SceneButtonProps) {
  const entity = useEntity(id)
  const callService = useCallService()
  const [busy, setBusy] = useState(false)
  const [done, setDone] = useState(false)
  useEffect(() => {
    if (!done) return
    const timer = setTimeout(() => setDone(false), CONFIRM_MS)
    return () => clearTimeout(timer)
  }, [done])

  // A scene's state is when it last ran, so "unknown" just means never.
  const unavailable = !entity || entity.state === 'unavailable' || (domainOf(id) !== 'scene' && isUnavailable(entity))
  const run = async () => {
    setBusy(true)
    const ok = await callService(domainOf(id), 'turn_on', { entity_id: id })
    setBusy(false)
    setDone(ok)
  }
  return (
    <Tile
      {...layout}
      className={['min-h-[6.5rem]', className].filter(Boolean).join(' ')}
      name={nameOf(entity, id, name)}
      icon={done ? Check : icon}
      status={!entity ? 'Not in Home Assistant' : busy ? 'Starting…' : done ? 'Done' : (description ?? 'Tap to start')}
      active={busy || done}
      unavailable={unavailable}
      accent={accent}
      onPress={run}
      pending={busy}
    />
  )
}
