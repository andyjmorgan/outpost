import { Circle } from 'lucide-react'
import type { ReactNode } from 'react'
import { cn } from '../lib'

export type Tone = 'success' | 'warning' | 'danger' | 'info' | 'accent' | 'muted'

const tones: Record<Tone, string> = {
  success: 'text-success',
  warning: 'text-warning',
  danger: 'text-danger',
  info: 'text-info',
  accent: 'text-accent',
  muted: 'text-muted-foreground',
}

/** A state: a dot plus a label, so it never relies on colour alone. No capsule around it. */
export function StatusPill({ tone, children, className }: { tone: Tone; children: ReactNode; className?: string }) {
  return (
    <span className={cn('inline-flex items-center gap-1.5 whitespace-nowrap text-xs font-semibold', tones[tone], className)}>
      <Circle className="size-1.5 fill-current" />
      {children}
    </span>
  )
}
