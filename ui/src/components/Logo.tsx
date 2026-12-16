interface LogoFullProps {
  iconSize?: number
}

export function LogoFull({ iconSize = 36 }: LogoFullProps) {
  return (
    <div className="flex items-center gap-2.5">
      <img src="/favicon.svg" width={iconSize} height={iconSize} alt="" />
      <span className="select-none text-lg font-bold leading-none tracking-tight text-indigo-700 dark:text-indigo-300">
        my-home
      </span>
    </div>
  )
}
