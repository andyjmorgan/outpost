import { CircleCheck, Ellipsis, Flag, FlagOff, GitFork, Pin, PinOff, RotateCcw } from 'lucide-react'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import type { SessionMark } from './sessionMarks'

/** The ⋯ at the end of an Activity row: pin, flag, fork, and mark complete or reopen. */
export function SessionRowMenu({ title, mark, complete, onMark, onFork, onArchive }: {
  title: string
  mark: SessionMark
  complete: boolean
  onMark: (change: SessionMark) => void
  /** Left out, the session cannot be forked from here. */
  onFork?: () => void
  /** Left out, it cannot be marked complete or reopened just now. */
  onArchive?: () => void
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={`More for ${title}`}
          className="list-row-action grid size-11 shrink-0 cursor-pointer place-items-center rounded-lg text-faint-foreground hover:text-foreground data-[state=open]:!opacity-100 data-[state=open]:text-foreground"
        >
          <Ellipsis className="size-4" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <DropdownMenuItem onSelect={() => onMark({ pinned: !mark.pinned })}>
          {mark.pinned ? <><PinOff /> Unpin</> : <><Pin /> Pin to top</>}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => onMark({ flagged: !mark.flagged })}>
          {mark.flagged ? <><FlagOff /> Remove flag</> : <><Flag /> Flag</>}
        </DropdownMenuItem>
        {(onFork || onArchive) && <DropdownMenuSeparator />}
        {onFork && <DropdownMenuItem onSelect={onFork}><GitFork /> Fork…</DropdownMenuItem>}
        {onArchive && (
          <DropdownMenuItem onSelect={onArchive}>
            {complete ? <><RotateCcw /> Reopen</> : <><CircleCheck /> Mark complete</>}
          </DropdownMenuItem>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

/** The pinned mark after a title. */
export function PinnedMark() {
  return <Pin aria-label="Pinned" className="size-3 shrink-0 rotate-45 text-faint-foreground" />
}

/** The flag before a title. */
export function FlagMark() {
  return <Flag aria-label="Flagged" className="size-3 shrink-0 fill-current text-warning" />
}
