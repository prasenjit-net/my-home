import type { ReactNode } from 'react'
import clsx from 'clsx'
import { useHomeConnection } from '../hooks'
import Kiosk from '../kiosk/Kiosk'
import { useKiosk } from '../kiosk/context'
import ConnectionStrip from './ConnectionStrip'
import ErrorToast from './ErrorToast'

interface DashboardShellProps {
  className?: string
  children: ReactNode
}

/**
 * The full-screen frame of a dashboard. While the page cannot vouch for its
 * states, the content dims and ignores taps, rather than showing old states
 * as if they were current.
 */
export default function DashboardShell({ className, children }: DashboardShellProps) {
  const { stale } = useHomeConnection()
  const kiosk = useKiosk()
  return (
    <div className={clsx('dash min-h-screen', className)}>
      <ConnectionStrip />
      <div
        aria-busy={stale}
        className={clsx('transition-opacity duration-300', stale && 'pointer-events-none opacity-50 saturate-50')}
      >
        {kiosk.enabled ? <Kiosk>{children}</Kiosk> : children}
      </div>
      <ErrorToast />
    </div>
  )
}
