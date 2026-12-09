import { AlarmClock, BellOff, BellRing, CalendarClock, CircleCheck, Clock, Ellipsis, Flag, FlagOff, GitFork, Pin, PinOff, RotateCcw, Sunrise } from 'lucide-react'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuSeparator, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import type { Session } from '../outpost/sessions'
import { inAnHour, reminderLabel, tomorrowMorning } from './reminders'
import type { SessionMark } from './sessionMarks'

const hint = 'ml-auto pl-3 font-mono text-[11px] text-faint-foreground'

/** The ⋯ at the end of an Activity row: pin, flag, remind, fork, and mark complete or reopen. */
export function SessionRowMenu({ title, mark, complete, reminder, onMark, onRemind, onCustomReminder, onFork, onArchive }: {
  title: string
  mark: SessionMark
  complete: boolean
  reminder?: Session['reminder']
  onMark: (change: SessionMark) => void
  /** Sets a reminder, or clears it with null. Left out, the machine cannot remind. */
  onRemind?: (at: Date | null) => void
  onCustomReminder?: () => void
  /** Left out, the session cannot be forked from here. */
  onFork?: () => void
  /** Left out, it cannot be marked complete or reopened just now. */
  onArchive?: () => void
}) {
  const now = new Date()
  const hour = inAnHour(now)
  const morning = tomorrowMorning(now)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <button
          type="button"
          aria-label={`More for ${title}`}
          className="list-row-action grid size-11 shrink-0 md:size-7 cursor-pointer place-items-center rounded-lg text-faint-foreground hover:text-foreground data-[state=open]:!opacity-100 data-[state=open]:text-foreground"
        >
          <Ellipsis className="size-4" />
        </button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-60">
        <DropdownMenuItem onSelect={() => onMark({ pinned: !mark.pinned })}>
          {mark.pinned ? <><PinOff /> Unpin</> : <><Pin /> Pin to top</>}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => onMark({ flagged: !mark.flagged })}>
          {mark.flagged ? <><FlagOff /> Remove flag</> : <><Flag /> Flag</>}
        </DropdownMenuItem>
        {onRemind && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuLabel className="pb-1 text-[11px] font-medium text-faint-foreground">Remind me</DropdownMenuLabel>
            <DropdownMenuItem onSelect={() => onRemind(hour)}>
              <Clock /> In an hour<span className={hint}>{reminderLabel(hour, now)}</span>
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => onRemind(morning)}>
              <Sunrise /> Tomorrow<span className={hint}>{reminderLabel(morning, now).replace('Tomorrow ', '')}</span>
            </DropdownMenuItem>
            {onCustomReminder && <DropdownMenuItem onSelect={onCustomReminder}><CalendarClock /> Custom…</DropdownMenuItem>}
            {reminder && (
              <DropdownMenuItem onSelect={() => onRemind(null)}>
                <BellOff /> {reminder.firedAt ? 'Dismiss reminder' : 'Clear reminder'}
                {!reminder.firedAt && <span className={hint}>{reminderLabel(new Date(reminder.at), now)}</span>}
              </DropdownMenuItem>
            )}
          </>
        )}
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

/** A reminder after a title: when it is due, or that it has gone off. The time shows from a tablet up. */
export function ReminderMark({ reminder }: { reminder: NonNullable<Session['reminder']> }) {
  const at = new Date(reminder.at)
  if (reminder.firedAt) {
    return <span className="flex shrink-0 items-center gap-1 text-[11px] font-medium text-accent"><BellRing className="size-3" />Reminder</span>
  }
  return (
    <span className="flex shrink-0 items-center gap-1 whitespace-nowrap font-mono text-[11px] text-faint-foreground" title={`Reminder ${at.toLocaleString()}`}>
      <AlarmClock aria-label="Reminder" className="size-3" />
      <span className="hidden @min-[700px]/activity:inline">{reminderLabel(at, new Date())}</span>
    </span>
  )
}
