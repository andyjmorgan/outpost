import { createContext, useContext, type ReactNode } from 'react'
import { Plus } from 'lucide-react'
import { Button } from '../ui/components/button'

/** The drawer opener goes in the page's title row on phones. */
export const MobileMenuContext = createContext<ReactNode>(null)

export function PageAddButton({ label, disabled, onClick }: { label: string; disabled?: boolean; onClick: () => void }) {
  return (
    <Button variant="outline" size="sm" aria-label={label} title={label} disabled={disabled} onClick={onClick}>
      <Plus aria-hidden="true" /> <span>Add</span>
    </Button>
  )
}

export function PageHeader({
  title,
  description,
  actions,
}: {
  title: string
  description?: string
  actions?: ReactNode
}) {
  const mobileMenu = useContext(MobileMenuContext)
  return (
    // Phone first: the title and its action share one row, and the action is just its icon (its
    // label, wrapped in a span by the page, is still read out).
    <div className="flex min-h-8 items-center gap-2 md:gap-5">
      {mobileMenu}
      <div className="min-w-0 flex-1">
        <h1 className="truncate text-lg font-semibold tracking-tight md:text-2xl">{title}</h1>
        {description && <p className="mt-0.5 max-w-2xl text-xs leading-5 text-muted-foreground md:mt-2 md:text-sm md:leading-6">{description}</p>}
      </div>
      {actions && (
        <div className="flex shrink-0 flex-wrap justify-end gap-2 max-md:[&_button]:size-8 max-md:[&_button]:rounded-lg max-md:[&_button]:px-0 max-md:[&_button>span:not([aria-hidden])]:sr-only">
          {actions}
        </div>
      )}
    </div>
  )
}
