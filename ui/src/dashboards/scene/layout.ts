import { useEffect, useState } from 'react'

/**
 * A scene dashboard's arrangement for the screen it is on:
 *   twin: landscape tablets and computers, one fixed page with room to
 *     spread out (Climate: both thermostats side by side).
 *   carousel: upright tablets, a fixed page in a column (Climate: one dial
 *     at a time).
 *   compact: phones and short windows, one column that scrolls.
 */
export type Layout = 'twin' | 'carousel' | 'compact'

const queries: [Layout, string][] = [
  ['twin', '(min-width: 900px) and (min-aspect-ratio: 6 / 5) and (min-height: 620px)'],
  ['carousel', '(min-width: 640px) and (max-aspect-ratio: 6 / 5) and (min-height: 760px)'],
]

const current = (): Layout => queries.find(([, query]) => window.matchMedia(query).matches)?.[0] ?? 'compact'

export function useLayout(): Layout {
  const [layout, setLayout] = useState(current)
  useEffect(() => {
    const lists = queries.map(([, query]) => window.matchMedia(query))
    const onChange = () => setLayout(current())
    lists.forEach((list) => list.addEventListener('change', onChange))
    return () => lists.forEach((list) => list.removeEventListener('change', onChange))
  }, [])
  return layout
}
