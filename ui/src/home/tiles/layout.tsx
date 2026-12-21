import type { ReactNode } from 'react'
import clsx from 'clsx'

/** The tile grid: two columns on a phone, up to six on a wide screen. */
export function Grid({ className, children }: { className?: string; children: ReactNode }) {
  return <div className={clsx('grid grid-cols-2 gap-3 sm:grid-cols-3 sm:gap-4 lg:grid-cols-4 2xl:grid-cols-6', className)}>{children}</div>
}

interface SectionProps {
  title: string
  /** Text beside the title, such as a <RoomSummary>. */
  aside?: ReactNode
  className?: string
  children: ReactNode
}

/** A titled group of tiles, such as a room. */
export function Section({ title, aside, className, children }: SectionProps) {
  return (
    <section className={clsx('space-y-3', className)}>
      <div className="flex items-baseline justify-between gap-4 px-1">
        <h2 className="text-lg font-semibold tracking-tight text-slate-100">{title}</h2>
        {aside && <div className="truncate text-sm text-slate-400">{aside}</div>}
      </div>
      {children}
    </section>
  )
}
