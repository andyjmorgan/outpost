import type { ReactNode } from 'react'

export function PageHeader({
  eyebrow,
  title,
  description,
  actions,
}: {
  eyebrow?: string
  title: string
  description?: string
  actions?: ReactNode
}) {
  return (
    // Phone first: the title and its action share one row, and the action is just its icon (its
    // label, wrapped in a span by the page, is still read out).
    <div className="flex items-start justify-between gap-3 md:items-center md:gap-5">
      <div className="min-w-0">
        {eyebrow && <p className="mb-1 text-[11px] font-semibold uppercase tracking-[0.2em] text-accent md:mb-2 md:text-xs">{eyebrow}</p>}
        <h1 className="truncate text-lg font-semibold tracking-tight md:text-2xl">{title}</h1>
        {description && <p className="mt-0.5 max-w-2xl text-xs leading-5 text-muted-foreground md:mt-2 md:text-sm md:leading-6">{description}</p>}
      </div>
      {actions && (
        <div className="flex shrink-0 flex-wrap justify-end gap-2 max-md:[&_button]:size-8 max-md:[&_button]:rounded-lg max-md:[&_button]:px-0 max-md:[&_button>span]:sr-only">
          {actions}
        </div>
      )}
    </div>
  )
}
