import { useEffect, useState } from 'react'
import { CloudOff, Loader2 } from 'lucide-react'
import { useHomeConnection } from '../hooks'
import type { HomeConnection } from '../types'

/** Brief blips are not worth a flash on screen. */
const SHOW_AFTER_MS = 1500

function describe({ stream, status }: HomeConnection): { text: string; busy: boolean } | null {
  if (stream === 'connecting') {
    return { text: 'Connecting to my-home…', busy: true }
  }
  if (stream === 'reconnecting') {
    return { text: 'Lost the connection to my-home. Reconnecting…', busy: true }
  }
  if (status && !status.configured) {
    return { text: status.error || 'Home Assistant is not set up on the server.', busy: false }
  }
  if (status && !status.connected) {
    return { text: 'Home Assistant is unreachable. Reconnecting…', busy: true }
  }
  if (status && !status.synced) {
    return { text: 'Syncing with Home Assistant…', busy: true }
  }
  return null
}

/** Says, above everything else, when the page cannot vouch for what it shows. */
export default function ConnectionStrip() {
  const connection = useHomeConnection()
  const message = describe(connection)
  const text = message?.text
  // The message that has lasted long enough to show.
  const [shown, setShown] = useState<string>()

  useEffect(() => {
    if (!text) {
      return
    }
    const timer = setTimeout(() => setShown(text), SHOW_AFTER_MS)
    return () => clearTimeout(timer)
  }, [text])

  if (!message || shown !== message.text) {
    return null
  }
  const Icon = message.busy ? Loader2 : CloudOff
  return (
    <div
      role="status"
      className="fixed inset-x-0 top-0 z-50 flex items-center justify-center gap-2 bg-amber-500/95 px-4 py-2 text-sm font-medium text-amber-950 shadow-lg backdrop-blur-sm"
    >
      <Icon className={message.busy ? 'h-4 w-4 animate-spin' : 'h-4 w-4'} aria-hidden />
      {message.text}
    </div>
  )
}
