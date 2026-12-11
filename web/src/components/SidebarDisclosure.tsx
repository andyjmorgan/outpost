import { useState } from 'react'
import { ChevronDown } from 'lucide-react'
import { cn } from '../lib'

/** Remember each sidebar choice independently, including the desktop icon rail. */
export function useSidebarCollapsed(key: string, defaultCollapsed = false) {
  const [collapsed, setCollapsed] = useState(() => {
    try {
      const saved = localStorage.getItem(key)
      return saved === null ? defaultCollapsed : saved === '1'
    } catch {
      return defaultCollapsed
    }
  })
  const toggle = () => {
    setCollapsed(!collapsed)
    try {
      localStorage.setItem(key, collapsed ? '0' : '1')
    } catch {
      // Storage may be unavailable in private browsing.
    }
  }
  return [collapsed, toggle] as const
}

export function SidebarDisclosure({ title, folded, toggle, showTitle = false, label, controls, divider = false, growsUp = false }: {
  title: string; folded: boolean; toggle: () => void; showTitle?: boolean; label?: string; controls?: string; divider?: boolean
  /** Pinned above the footer: point up while folded, down while open. */
  growsUp?: boolean
}) {
  const action = label ?? `${folded ? 'Show' : 'Hide'} ${title}`
  // Agents opens downward. Terminals is pinned above the footer and grows up.
  const pointsUp = growsUp ? folded : !folded
  return (
    <button type="button" aria-label={action} aria-expanded={!folded} aria-controls={controls} title={action} onClick={toggle}
      className={cn('flex min-h-7 min-w-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground hover:bg-elevated hover:text-foreground max-md:min-h-11 max-md:min-w-11',
        showTitle && 'sidebar-heading w-full justify-between px-2', divider && 'w-full gap-1')}>
      {showTitle && title}
      {divider && <span aria-hidden="true" className="h-px min-w-0 flex-1 bg-border" />}
      <ChevronDown aria-hidden="true" className={cn('size-3 shrink-0', pointsUp && 'rotate-180')} />
      {divider && <span aria-hidden="true" className="h-px min-w-0 flex-1 bg-border" />}
    </button>
  )
}
