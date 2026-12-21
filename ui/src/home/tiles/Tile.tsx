import type { CSSProperties, ReactNode } from 'react'
import type { LucideIcon } from 'lucide-react'
import clsx from 'clsx'
import type { Accent } from './color'

export interface TileLayoutProps {
  /** Columns the tile spans in a <Grid>. */
  span?: 1 | 2
  className?: string
}

interface TileProps extends TileLayoutProps {
  name: string
  icon: LucideIcon
  /** A short line under the name, such as "On · 60%". */
  status: ReactNode
  active?: boolean
  unavailable?: boolean
  /** The colour of the tile's state. */
  accent?: Accent
  /** Big text at the top right, such as a temperature. */
  corner?: ReactNode
  /** Makes the top of the tile a button, usually a toggle. */
  onPress?: () => void
  /** For a toggle: whether it is on. */
  pressed?: boolean
  pending?: boolean
  iconClassName?: string
  iconStyle?: CSSProperties
  /** Drawn behind the bottom of the tile, such as a trend line. */
  backdrop?: ReactNode
  /** Controls under the name, such as a slider. */
  children?: ReactNode
}

const spans = { 1: '', 2: 'col-span-2' }

/**
 * The frame every tile shares: an icon, a name, a status line, and room for
 * controls. The accent colours the icon and the glow while the tile is
 * active, so a glance across a dashboard shows what is on.
 */
export default function Tile({
  name,
  icon: Icon,
  status,
  active = false,
  unavailable = false,
  accent,
  corner,
  onPress,
  pressed,
  pending = false,
  iconClassName,
  iconStyle,
  span = 1,
  className,
  backdrop,
  children,
}: TileProps) {
  const head = (
    <>
      <div className="flex items-start justify-between gap-2">
        <span className="tile-icon">
          <Icon className={clsx('h-5 w-5', iconClassName)} style={iconStyle} aria-hidden />
        </span>
        {corner && <div className="text-right font-display text-2xl font-light leading-none tabular-nums text-slate-100">{corner}</div>}
      </div>
      <div className="mt-auto min-w-0 pt-3">
        <p className={clsx('truncate text-[0.95rem] font-semibold leading-tight text-slate-50', backdrop && 'tile-legible')}>{name}</p>
        <p className={clsx('mt-0.5 truncate text-sm text-slate-400', pending && 'animate-pulse', backdrop && 'tile-legible')}>{status}</p>
      </div>
    </>
  )
  return (
    <div
      className={clsx('tile', spans[span], className)}
      data-active={active && !unavailable}
      data-unavailable={unavailable}
      style={accent ? ({ '--accent': accent } as CSSProperties) : undefined}
    >
      {backdrop && !unavailable && (
        <div className="pointer-events-none absolute inset-x-0 bottom-0 h-1/2 overflow-hidden rounded-b-[1.5rem] opacity-80" aria-hidden>
          {backdrop}
        </div>
      )}
      {onPress ? (
        <button
          type="button"
          onClick={onPress}
          disabled={unavailable}
          aria-pressed={pressed}
          className="tile-press relative -m-1 flex flex-1 flex-col rounded-[1.25rem] p-1 text-left"
        >
          {head}
        </button>
      ) : (
        <div className="relative flex flex-1 flex-col">{head}</div>
      )}
      {children && !unavailable && <div className="relative flex flex-col gap-2">{children}</div>}
    </div>
  )
}
