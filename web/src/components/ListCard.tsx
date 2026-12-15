import type { CSSProperties, HTMLAttributes, PointerEvent as ReactPointerEvent, ReactNode } from 'react'
import { Link } from 'react-router-dom'
import { ChevronRight, EllipsisVertical, GripVertical, LoaderCircle, type LucideIcon } from 'lucide-react'
import { cn } from '../lib'
import { Button } from '../ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { StatusPill, type Tone } from './StatusPill'

// The list "table" (after the sandbox): a bordered card whose rows are CSS grids sharing one
// column template. Below the breakpoint each row stacks into a card and cells show their own
// label, so there's one markup path for desktop and mobile rather than a table plus a card list.

type Breakpoint = 'md' | 'lg'

const gridAt: Record<Breakpoint, string> = {
  md: 'md:grid-cols-[var(--cols)]',
  lg: 'lg:grid-cols-[var(--cols)]',
}
const showAt: Record<Breakpoint, string> = { md: 'hidden md:grid', lg: 'hidden lg:grid' }
const hideAt: Record<Breakpoint, string> = { md: 'md:hidden', lg: 'lg:hidden' }
const itemsAt: Record<Breakpoint, string> = { md: 'md:items-center', lg: 'lg:items-center' }

export function ListCard({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('overflow-hidden rounded-2xl border border-border bg-card', className)} {...props} />
}

/** The strip above the header row: a count on the left, filters/search on the right. */
export function ListBar({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return (
    <div
      className={cn('flex flex-wrap items-center justify-between gap-3 border-b border-border px-4 py-2 text-xs text-muted-foreground md:px-5 md:py-3', className)}
      {...props}
    />
  )
}

export function ListHead({ cols, at = 'md', className, children }: { cols: string; at?: Breakpoint; className?: string; children: ReactNode }) {
  return (
    <div
      style={{ '--cols': cols } as CSSProperties}
      className={cn(
        showAt[at],
        gridAt[at],
        'gap-4 border-b border-border px-5 py-3 text-[10px] font-semibold uppercase tracking-[0.16em] text-muted-foreground',
        className,
      )}
    >
      {children}
    </div>
  )
}

export function ListRows({ className, ...props }: HTMLAttributes<HTMLDivElement>) {
  return <div className={cn('divide-y divide-border', className)} {...props} />
}

export function ListRow({
  cols,
  at = 'md',
  onClick,
  className,
  children,
}: {
  cols: string
  at?: Breakpoint
  onClick?: () => void
  className?: string
  children: ReactNode
}) {
  const interactive = !!onClick
  return (
    <div
      style={{ '--cols': cols } as CSSProperties}
      role={interactive ? 'button' : undefined}
      tabIndex={interactive ? 0 : undefined}
      onClick={onClick}
      onKeyDown={interactive ? (e) => { if (e.key === 'Enter' || e.key === ' ') { e.preventDefault(); onClick() } } : undefined}
      className={cn(
        'grid gap-4 p-5 transition-colors',
        gridAt[at],
        itemsAt[at],
        interactive && 'cursor-pointer hover:bg-elevated/45 focus-visible:bg-elevated/45',
        className,
      )}
    >
      {children}
    </div>
  )
}

/** A cell that shows its column label when the row is stacked. */
export function Cell({ label, at = 'md', className, children }: { label: string; at?: Breakpoint; className?: string; children: ReactNode }) {
  return (
    <div className={cn('min-w-0', className)}>
      <span className={cn('mb-1 block text-[10px] font-semibold uppercase tracking-[0.16em] text-muted-foreground', hideAt[at])}>{label}</span>
      {children}
    </div>
  )
}

export function ListEmpty({ icon: Icon, title, hint, action }: { icon?: LucideIcon; title: string; hint?: ReactNode; action?: ReactNode }) {
  return (
    <div className="flex flex-col items-center px-5 py-14 text-center">
      {Icon && (
        <div className="mb-4 grid size-11 place-items-center rounded-2xl bg-elevated text-muted-foreground">
          <Icon className="size-5" />
        </div>
      )}
      <p className="text-sm font-medium">{title}</p>
      {hint && <p className="mt-1 max-w-sm text-xs leading-5 text-muted-foreground">{hint}</p>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  )
}

/** Name + secondary line, the usual first cell. */
export function Primary({ title, subtitle, mono = false }: { title: ReactNode; subtitle?: ReactNode; mono?: boolean }) {
  return (
    <div className="min-w-0">
      <div className="truncate text-sm font-medium">{title}</div>
      {subtitle && <div className={cn('mt-0.5 truncate text-xs text-muted-foreground', mono && 'font-mono')}>{subtitle}</div>}
    </div>
  )
}

// Rows on the page, not in a card (Agents, Machines, Triggers): hairline dividers, the actions in
// a kebab menu, and columns that show once the list is 700px wide. Narrower, a row is its mark,
// its title and the lines under it.

// Activity's rows lay themselves out (.session-summary in index.css) under a name of their own.
const containers = { rows: '@container/rows', activity: '@container/activity' }
type Container = keyof typeof containers

export function PageRows({ container = 'rows', children }: { container?: Container; children: ReactNode }) {
  return <ListRows className={cn(containers[container], '-mx-2 divide-border/60 md:-mx-3')}>{children}</ListRows>
}

/**
 * Rows under a heading that folds. Whether it is open is the page's to keep. `aside` sits at the
 * heading's right (a summary), `menu` after it, and `waiting` puts a dot and a count on a folded
 * heading for rows that wait on the person.
 */
export function RowGroup({ id, label, count, open, onToggle, container, aside, menu, waiting = 0, unread = 0, plain = false, drop, dropping = false, reorder, children }: {
  id?: string; label: string; count: number; open: boolean; onToggle: () => void; container?: Container
  aside?: ReactNode; menu?: ReactNode; waiting?: number; unread?: number
  /** Children drawn as they are rather than as rows, such as cards. */
  plain?: boolean
  /** Rows can be dragged onto it: what a drop here is called (`data-drop`). `dropping` while one is over it, which fills it like a row under the pointer. */
  drop?: string
  dropping?: boolean
  /** The heading can be dragged to reorder (`data-group-order`): its pointer handler, and whether this group is the one being dragged. */
  reorder?: { handle: { onPointerDown: (e: ReactPointerEvent) => void }; lifted: boolean; grip?: boolean }
  children: ReactNode
}) {
  const heading = (
    <button type="button" aria-expanded={open} onClick={onToggle}
      className="flex min-w-0 flex-1 cursor-pointer items-center min-h-11 gap-1.5 px-1 text-left md:min-h-8 text-xs font-medium text-muted-foreground hover:text-foreground">
      <ChevronRight className={cn('size-3 shrink-0 transition-transform', open && 'rotate-90')} />
      <span className="truncate">{label}</span>
      <span className="font-mono text-[11px] text-faint-foreground">{count}</span>
      {!open && waiting > 0 && (
        <span data-group-waiting className="flex shrink-0 items-center gap-1 pl-1 text-warning">
          <span aria-hidden="true" className="size-1.5 rounded-full bg-warning" />
          {waiting} waiting
        </span>
      )}
      {!open && unread > 0 && (
        <span data-group-unread className="flex shrink-0 items-center gap-1 pl-1 text-info">
          <span aria-hidden="true" className="size-1.5 rounded-full bg-info" />
          {unread} unread
        </span>
      )}
      {aside && <span className="ml-auto shrink-0 truncate pl-3 font-normal text-faint-foreground">{aside}</span>}
    </button>
  )
  const head = menu ? <div className="flex items-center">{heading}{menu}</div> : heading
  return (
    <section aria-label={label} data-group={id} data-drop={drop} data-group-order={reorder ? id : undefined}
      className={cn(drop && 'rounded-xl', dropping && 'bg-elevated', reorder?.lifted && 'opacity-40')}>
      {reorder ? (
        <div {...reorder.handle} className="group/heading relative">
          {/* The grip sits in the gutter, so the heading keeps its place. */}
          <GripVertical aria-hidden="true" data-group-grip className="absolute top-1/2 -left-4 size-3.5 -translate-y-1/2 cursor-grab text-muted-foreground opacity-0 group-hover/heading:opacity-100 max-md:hidden" />
          {reorder.grip ? <div className="-ml-2 flex items-center"><TouchGrip />{head}</div> : head}
        </div>
      ) : head}
      {open && (plain ? children : <PageRows container={container}>{children}</PageRows>)}
    </section>
  )
}

/**
 * A grip shown while arranging on a phone. A drag starts the moment it is touched, so iOS never
 * gets a press to select text or call out on.
 */
export function TouchGrip() {
  return (
    <span aria-hidden="true" data-touch-grip className="flex h-11 w-7 shrink-0 cursor-grab touch-none select-none items-center justify-center text-muted-foreground [-webkit-touch-callout:none]">
      <GripVertical className="size-4" />
    </span>
  )
}

/**
 * One row. Its main area is a link (`to`), a button (`onOpen`) or neither, and `label` says what
 * following it does. A wide list shows `columns` and `status` beside the title; a narrow one
 * shows the `narrow` line under it instead.
 */
export function PageRow({ to, onOpen, label, description, mark, title, badge, sub, narrow, columns, status, control, menu, cells, dim }: {
  to?: string
  onOpen?: () => void
  label?: string
  description?: string
  mark: ReactNode
  title: ReactNode
  /** A small mark after the title. A list that marks only some rows gives null for the rest, so its titles are all laid out alike. */
  badge?: ReactNode
  sub?: ReactNode
  narrow: ReactNode
  /** RowColumn elements. */
  columns?: ReactNode
  status?: { tone: Tone; label: string }
  /** With `cells`: what sits before the menu, such as a switch. */
  control?: ReactNode
  menu?: ReactNode
  /** Fixed cells for the control and the menu, kept when empty so the rows line up. Without it the menu is the second column of a grid. */
  cells?: boolean
  /** Dimmed: the whole row, or its main area only, leaving the control and the menu as they are. */
  dim?: 'row' | 'main'
}) {
  const body = <>
    {mark}
    <span className="min-w-0 flex-1">
      {badge === undefined
        ? <span className="block truncate text-sm font-semibold">{title}</span>
        : <span className="flex items-center gap-1 text-sm font-semibold"><span className="truncate">{title}</span>{badge}</span>}
      {sub && <span className="block truncate text-xs text-muted-foreground">{sub}</span>}
      <span className="block truncate text-xs text-faint-foreground @min-[700px]/rows:hidden">{narrow}</span>
    </span>
    {columns}
    {status && (
      <span className="text-right @min-[700px]/rows:w-[72px] @min-[700px]/rows:text-left">
        <StatusPill tone={status.tone} className={status.tone === 'muted' ? 'font-medium' : undefined}>{status.label}</StatusPill>
      </span>
    )}
  </>
  const main = cn('flex min-w-0 flex-1 items-center gap-3 py-3 pl-4 pr-2 @min-[700px]/rows:min-h-[67px]', dim === 'main' && 'opacity-60')
  const focus = 'focus-visible:-outline-offset-2'
  return (
    <div className={cn(cells ? 'flex' : 'grid grid-cols-[minmax(0,1fr)_2.75rem]', 'items-center pr-1 hover:bg-elevated focus-within:bg-elevated', dim === 'row' && 'opacity-60')}>
      {to ? <Link to={to} aria-label={label} aria-description={description} className={cn(main, focus)}>{body}</Link>
        : onOpen ? <button type="button" onClick={onOpen} aria-label={label} className={cn(main, focus, 'cursor-pointer text-left')}>{body}</button>
          : <div className={cn(main, 'text-left')}>{body}</div>}
      {cells ? <>
        <span className="flex w-10 shrink-0 justify-end">{control}</span>
        <span className="grid w-11 shrink-0 place-items-center">{menu}</span>
      </> : menu}
    </div>
  )
}

/** A column of a wide list: the one that takes the room left over, or with `fixed` a narrow one after it. */
export function RowColumn({ fixed = false, className, title, children }: { fixed?: boolean; className?: string; title?: string; children: ReactNode }) {
  return (
    <span className={cn('hidden text-muted-foreground @min-[700px]/rows:block', fixed ? 'w-28 shrink-0 text-xs' : 'min-w-0 flex-1 truncate text-sm', className)} title={title}>
      {children}
    </span>
  )
}

/** A row's actions behind a kebab: DropdownMenuItem children. While `busy` it spins and cannot be opened. */
export function RowMenu({ title, busy, disabled, children }: { title: string; busy?: boolean; disabled?: boolean; children: ReactNode }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" className="size-11 text-muted-foreground md:size-7" aria-label={`Actions for ${title}`} disabled={busy || disabled}>
          {busy ? <LoaderCircle className="animate-spin" /> : <EllipsisVertical />}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">{children}</DropdownMenuContent>
    </DropdownMenu>
  )
}
