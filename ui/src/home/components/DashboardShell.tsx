import type { ReactNode } from 'react'
import clsx from 'clsx'
import { useHomeConnection } from '../hooks'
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
  return (
    <div className={clsx('min-h-screen bg-slate-950 text-slate-100', className)}>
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
