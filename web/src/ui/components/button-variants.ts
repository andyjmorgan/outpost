import { cva } from 'class-variance-authority'

// Brand buttons: a flat Sage primary (no gradients — those belong to the mark), bordered
// secondary/outline, quiet ghost, and a tinted danger. Radius matches the sandbox (12px).
export const buttonVariants = cva(
  'inline-flex cursor-pointer items-center justify-center gap-2 whitespace-nowrap rounded-lg text-[13px] font-medium transition-colors duration-150 disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:size-3.5 [&_svg]:shrink-0',
  {
    variants: {
      variant: {
        primary: 'bg-accent text-on-accent hover:bg-accent-strong',
        secondary: 'border border-border bg-card text-foreground hover:bg-elevated',
        outline: 'border border-border bg-transparent text-foreground hover:bg-elevated',
        ghost: 'text-muted-foreground hover:bg-elevated hover:text-foreground',
        danger: 'border border-danger/20 bg-danger/10 text-danger hover:bg-danger/20',
        link: 'h-auto rounded-none p-0 font-medium text-foreground underline decoration-accent underline-offset-[3px] hover:text-accent',
      },
      size: {
        default: 'h-8 px-3',
        sm: 'h-7 px-2.5 text-xs',
        lg: 'h-9 px-4',
        icon: 'size-8 px-0',
        iconSm: 'size-7 px-0',
      },
    },
    defaultVariants: {
      variant: 'secondary',
      size: 'default',
    },
  },
)
