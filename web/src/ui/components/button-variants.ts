import { cva } from 'class-variance-authority'

export const buttonVariants = cva(
  'inline-flex cursor-pointer items-center justify-center gap-2 whitespace-nowrap rounded-lg text-[13px] font-medium transition-colors duration-150 disabled:pointer-events-none disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:size-3.5 [&_svg]:shrink-0',
  {
    variants: {
      variant: {
        primary: 'border border-current bg-transparent text-accent hover:text-accent-strong',
        send: 'text-accent hover:text-accent-strong [&_svg]:size-4',
        navigation: 'border border-current bg-transparent text-foreground hover:bg-elevated',
        secondary: 'border border-current bg-transparent text-muted-foreground hover:text-foreground',
        outline: 'border border-border bg-transparent text-foreground hover:bg-elevated',
        ghost: 'text-muted-foreground hover:bg-elevated hover:text-foreground',
        danger: 'border border-current bg-transparent text-danger hover:text-danger-strong',
      },
      size: {
        default: 'h-8 px-3',
        sm: 'h-7 px-2.5 text-xs',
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
