import type { LabelHTMLAttributes } from 'react'
import { cn } from '../../lib'

export function Label({ className, ...props }: LabelHTMLAttributes<HTMLLabelElement>) {
  return <label className={cn('block text-xs font-semibold text-muted-foreground', className)} {...props} />
}
