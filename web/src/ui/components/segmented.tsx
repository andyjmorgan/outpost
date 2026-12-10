import { createContext, useContext, type ComponentProps } from 'react'
import { cn } from '../../lib'

type Size = 'default' | 'sm'
const SizeContext = createContext<Size>('default')

/**
 * A choice of one from a few, side by side. The default size is as tall as a field (and 44px on
 * phones); `sm` is for a panel's header. `wide` fills the row with equal segments.
 */
export function Segmented({ size = 'default', wide = false, className, ...props }: ComponentProps<'div'> & { size?: Size; wide?: boolean }) {
  return (
    <SizeContext.Provider value={size}>
      <div
        role="group"
        className={cn('gap-0.5 rounded-lg border border-border bg-background p-0.5', wide ? 'grid auto-cols-fr grid-flow-col' : 'inline-flex', className)}
        {...props}
      />
    </SizeContext.Provider>
  )
}

/** One choice in a `Segmented`. It is a button, so it can also be a dialog's trigger. */
export function Segment({ selected, className, type = 'button', ...props }: ComponentProps<'button'> & { selected: boolean }) {
  const size = useContext(SizeContext)
  return (
    <button
      type={type}
      aria-pressed={selected}
      className={cn(
        'flex min-w-0 cursor-pointer items-center justify-center gap-1 whitespace-nowrap rounded-md font-medium text-muted-foreground transition-colors duration-150 hover:text-foreground disabled:pointer-events-none disabled:opacity-50 [&>svg]:size-3 [&>svg]:shrink-0',
        size === 'sm' ? 'h-4.5 px-1.5 text-[11px]' : 'h-9.5 px-2 text-xs md:h-6.5',
        selected && 'bg-elevated text-foreground ring-1 ring-inset ring-border-strong',
        className,
      )}
      {...props}
    />
  )
}
