import type { ReactElement } from 'react'
import * as Tooltip from '@radix-ui/react-tooltip'

export const sidebarControl = 'group flex size-11 shrink-0 cursor-pointer items-center justify-center rounded-lg text-muted-foreground'
export const sidebarIcon = 'relative flex size-7 items-center justify-center rounded-lg group-hover:bg-elevated group-hover:text-foreground group-aria-[current=page]:bg-elevated group-aria-[current=page]:text-foreground'

/** Footer controls share a tooltip on hover and keyboard focus; touch opens the control. */
export function SidebarControl({ label, children }: { label: string; children: ReactElement }) {
  return (
    <Tooltip.Root>
      <Tooltip.Trigger asChild>{children}</Tooltip.Trigger>
      <Tooltip.Portal>
        <Tooltip.Content side="top" sideOffset={6} collisionPadding={8}
          className="z-[70] rounded-md border border-border bg-card px-2 py-1 text-xs text-foreground shadow-sm">
          {label}
        </Tooltip.Content>
      </Tooltip.Portal>
    </Tooltip.Root>
  )
}
