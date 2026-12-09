import { cva } from 'class-variance-authority'

// Every variant shares one quiet shape, a hairline and a faint fill; only the text colour differs.
// Button merges these with tailwind-merge, which is what lets ghost drop the border and fill.
export const buttonVariants = cva(
  'inline-flex cursor-pointer items-center justify-center gap-1.5 whitespace-nowrap rounded-lg border border-border bg-elevated/60 text-[13px] font-medium transition-colors duration-150 hover:border-border-strong hover:bg-elevated disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:size-3.5 [&_svg]:shrink-0',
  {
    variants: {
      variant: {
        primary: 'text-accent hover:text-accent-strong',
        secondary: 'text-muted-foreground hover:text-foreground',
        outline: 'text-foreground',
        ghost: 'border-transparent bg-transparent text-muted-foreground hover:border-transparent hover:bg-elevated hover:text-foreground',
        danger: 'text-danger hover:text-danger-strong',
      },
      size: {
        default: 'h-7 px-2.5',
        sm: 'h-6 gap-1 px-2 text-xs [&_svg]:size-3',
        icon: 'size-7 px-0',
        iconSm: 'size-6 px-0',
      },
    },
    defaultVariants: {
      variant: 'secondary',
      size: 'default',
    },
  },
)
