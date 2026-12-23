import type { SelectHTMLAttributes } from 'react'
import { ChevronDown } from 'lucide-react'
import clsx from 'clsx'
import { control } from '../auth/styles'

const heights = {
  /** Beside the usual buttons and text boxes, which are h-11. */
  md: 'h-11',
  /** Beside h-10 buttons. */
  sm: 'h-10',
  /** In a toolbar of small text. */
  xs: 'h-9',
}

interface SelectProps extends Omit<SelectHTMLAttributes<HTMLSelectElement>, 'size' | 'className'> {
  size?: keyof typeof heights
  /** As wide as its options, instead of the whole row. */
  inline?: boolean
}

/**
 * A select drawn like the text boxes, with the same height, border, and
 * padding in every browser and theme. The browser's own arrow is replaced,
 * because it would otherwise decide the select's look and size.
 */
export default function Select({ size = 'md', inline = false, children, ...props }: SelectProps) {
  return (
    <span className={clsx('relative', inline ? 'inline-block' : 'block')}>
      <select {...props} className={clsx(control, heights[size], 'w-full cursor-pointer appearance-none pr-10')}>
        {children}
      </select>
      <ChevronDown aria-hidden="true" className="pointer-events-none absolute right-3 top-1/2 h-4 w-4 -translate-y-1/2 text-gray-500 dark:text-slate-400" />
    </span>
  )
}
