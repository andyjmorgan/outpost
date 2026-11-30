import { cn } from '../lib'

/** The product mark and name. The light/dark pair follows the theme. */
export function Logo({
  compact = false,
  className,
  imageClassName,
}: {
  compact?: boolean
  className?: string
  imageClassName?: string
}) {
  // The light square (#FAFAF9) sits on a near-identical page tone, so it keeps the guide's subtle shadow.
  const mark = cn('size-8 shrink-0 rounded-[21%] drop-shadow-sm dark:drop-shadow-none', imageClassName)
  return (
    <div className={cn('flex items-center gap-2.5', className)}>
      <img src="/brand/am-ai-sage-light.svg" alt="" className={cn(mark, 'dark:hidden')} />
      <img src="/brand/am-ai-sage-dark.svg" alt="" className={cn(mark, 'hidden dark:block')} />
      {!compact && <span className="text-base font-semibold tracking-tight">Outpost</span>}
    </div>
  )
}
