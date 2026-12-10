import { useState } from 'react'
import { ChevronRight } from 'lucide-react'
import { cn } from '../lib'

/** Remember each sidebar choice independently, including the desktop icon rail. */
export function useSidebarCollapsed(key: string) {
  const [collapsed, setCollapsed] = useState(() => {
    try {
      return localStorage.getItem(key) === '1'
    } catch {
      return false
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

export function SidebarDisclosure({ title, folded, toggle, showTitle = false }: {
  title: string; folded: boolean; toggle: () => void; showTitle?: boolean
}) {
  const label = `${folded ? 'Show' : 'Hide'} ${title}`
  return (
    <button type="button" aria-label={label} aria-expanded={!folded} title={label} onClick={toggle}
      className={cn('flex min-h-7 min-w-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-muted-foreground hover:bg-elevated hover:text-foreground max-md:min-h-11 max-md:min-w-11',
        showTitle && 'sidebar-heading w-full justify-between px-2')}>
      {showTitle && title}
      <ChevronRight aria-hidden="true" className={cn('size-3', !folded && 'rotate-90')} />
    </button>
  )
}
