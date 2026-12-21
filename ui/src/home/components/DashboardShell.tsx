import type { ReactNode } from 'react'
import clsx from 'clsx'
import { useHomeConnection } from '../hooks'
import ConnectionStrip from './ConnectionStrip'
import ErrorToast from './ErrorToast'

export type DashboardTheme = 'night' | 'warm' | 'forest' | 'dusk'

interface DashboardShellProps {
  /** The background's glow colours. */
  theme?: DashboardTheme
  className?: string
  children: ReactNode
}

/**
 * The full-screen frame of a dashboard. While the page cannot vouch for its
 * states, the content dims and ignores taps, rather than showing old states
 * as if they were current.
 */
export default function DashboardShell({ theme = 'night', className, children }: DashboardShellProps) {
  const { stale } = useHomeConnection()
  return (
    <div className={clsx('dash min-h-screen', `dash-theme-${theme}`, className)}>
      <ConnectionStrip />
      <div
        aria-busy={stale}
        className={clsx('transition-opacity duration-300', stale && 'pointer-events-none opacity-50 saturate-50')}
      >
        {children}
      </div>
      <ErrorToast />
    </div>
  )
}
