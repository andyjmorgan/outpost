import type { ComponentProps } from 'react'
import { cn } from '../lib'

/**
 * A small count on the corner of an icon: neutral, or red where the count means trouble.
 * Its parent must be `relative`. `ground` names the surface behind it, so the gap around the
 * badge matches.
 */
export function CountBadge({ tone = 'neutral', ground = 'background', className, ...props }: ComponentProps<'span'> & {
  tone?: 'neutral' | 'danger'
  ground?: 'background' | 'sidebar'
}) {
  return (
    <span
      className={cn(
        'absolute -right-1 -top-1 grid h-3.5 min-w-3.5 place-items-center rounded-full px-[3px] font-mono text-[9px] font-semibold leading-none outline-2',
        ground === 'sidebar' ? 'outline-sidebar' : 'outline-background',
        tone === 'danger' ? 'bg-danger text-on-accent' : 'bg-elevated text-foreground ring-1 ring-inset ring-border-strong',
        className,
      )}
      {...props}
    />
  )
}
