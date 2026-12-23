import { useEffect, useState } from 'react'
import { pictureUrl } from './media'

/**
 * Loads a camera's snapshot every few seconds while the page is visible.
 * The new picture replaces the old one only once it has loaded, so the
 * camera never flashes blank.
 */
export function useSnapshot(id: string, picture: string | undefined, seconds: number) {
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
