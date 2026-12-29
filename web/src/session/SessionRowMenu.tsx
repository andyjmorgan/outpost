import { AlarmClock, BellOff, BellRing, CalendarClock, CircleCheck, Clock, Ellipsis, Flag, FlagOff, GitFork, Layers, Mail, MailOpen, Pin, PinOff, Plus, RotateCcw, Sunrise } from 'lucide-react'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuLabel, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuSeparator, DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger, DropdownMenuTrigger } from '../ui/components/dropdown-menu'
import { Button } from '../ui/components/button'
import type { Session } from '../outpost/sessions'
import { inAnHour, reminderLabel, tomorrowMorning } from './reminders'
import type { SessionMark } from './sessionMarks'
import type { Group } from './groups'
import { DESKTOP, useMedia } from '../lib'

const hint = 'ml-auto pl-3 font-mono text-[11px] text-faint-foreground'
const NONE = ':none'

/** The person's groups, for Move to group. */
export interface RowGroups {
  list: Group[]
  /** The group the session is in. */
  current?: string
  onMove: (groupId: string | null) => void
  onNew: () => void
}

/** The ⋯ at the end of an Activity row: read/unread, pin, flag, move to a group, remind, fork, and mark complete or reopen. */
export function SessionRowMenu({ title, mark, complete, unread = false, onToggleUnread, reminder, groups, onMark, onRemind, onCustomReminder, onFork, onArchive }: {
  title: string
  mark: SessionMark
  complete: boolean
  unread?: boolean
  /** Left out when Inbox is off, the machine lacks inbox.watch, or the session is not an idle worker. */
  onToggleUnread?: () => void
  reminder?: Session['reminder']
  /** Left out, groups are off. */
  groups?: RowGroups
  onMark: (change: SessionMark) => void
  /** Sets a reminder, or clears it with null. Left out, the machine cannot remind. */
  onRemind?: (at: Date | null) => void
  onCustomReminder?: () => void
  /** Left out, the session cannot be forked from here. */
  onFork?: () => void
  /** Left out, it cannot be marked complete or reopened just now. */
  onArchive?: () => void
}) {
  const desktop = useMedia(DESKTOP)
  const now = new Date()
  const hour = inAnHour(now)
  const morning = tomorrowMorning(now)
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          aria-label={`More for ${title}`}
          className="list-row-action size-11 shrink-0 md:size-7 data-[state=open]:!opacity-100 data-[state=open]:text-foreground [&_svg]:size-4"
        >
          <Ellipsis />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-60">
        {onToggleUnread && (
          <>
            <DropdownMenuItem onSelect={onToggleUnread}>
              {unread ? <><MailOpen /> Mark as read</> : <><Mail /> Mark as unread</>}
            </DropdownMenuItem>
            <DropdownMenuSeparator />
          </>
        )}
        <DropdownMenuItem onSelect={() => onMark({ pinned: !mark.pinned })}>
          {mark.pinned ? <><PinOff /> Unpin</> : <><Pin /> Pin to top</>}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => onMark({ flagged: !mark.flagged })}>
          {mark.flagged ? <><FlagOff /> Remove flag</> : <><Flag /> Flag</>}
        </DropdownMenuItem>
        {groups && <MoveToGroup groups={groups} desktop={desktop} />}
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

/** A reminder after a title: when it is due, or that it has gone off. The time shows from a tablet up, or always `withTime`. */
export function ReminderMark({ reminder, withTime = false }: { reminder: NonNullable<Session['reminder']>; withTime?: boolean }) {
  const at = new Date(reminder.at)
  if (reminder.firedAt) {
    return <span className="flex shrink-0 items-center gap-1 text-[11px] font-medium text-foreground"><BellRing className="size-3" />Reminder</span>
  }
  return (
    <span className="flex shrink-0 items-center gap-1 whitespace-nowrap font-mono text-[11px] text-faint-foreground" title={`Reminder ${at.toLocaleString()}`}>
      <AlarmClock aria-label="Reminder" className="size-3" />
      <span className={withTime ? undefined : 'hidden @min-[700px]/activity:inline'}>{reminderLabel(at, new Date())}</span>
    </span>
  )
}

/**
 * Move to group in a menu, for the Activity row and the session's own menu: a submenu on a
 * desktop, and on a phone the groups listed in the menu under a hairline and a label.
 */
export function MoveToGroup({ groups, desktop }: { groups: RowGroups; desktop: boolean }) {
  return desktop ? (
    <DropdownMenuSub>
      <DropdownMenuSubTrigger><Layers /> Move to group</DropdownMenuSubTrigger>
      <DropdownMenuSubContent className="w-56">
        <GroupItems groups={groups} />
      </DropdownMenuSubContent>
    </DropdownMenuSub>
  ) : (
    // A phone has no room beside the menu: the groups are listed in it, like Remind me.
    <>
      <DropdownMenuSeparator />
      <DropdownMenuLabel className="pb-1 text-[11px] font-medium text-faint-foreground">Move to group</DropdownMenuLabel>
      <GroupItems groups={groups} />
    </>
  )
}

/** Move to group's choices: the groups, None, then New group… under a hairline. */
function GroupItems({ groups }: { groups: RowGroups }) {
  return (
    <>
      <DropdownMenuRadioGroup value={groups.current ?? NONE} onValueChange={(id) => groups.onMove(id === NONE ? null : id)}>
        {groups.list.map((g) => (
          <DropdownMenuRadioItem key={g.id} value={g.id}><span className="truncate">{g.name}</span></DropdownMenuRadioItem>
        ))}
        <DropdownMenuRadioItem value={NONE}>None</DropdownMenuRadioItem>
      </DropdownMenuRadioGroup>
      <DropdownMenuSeparator />
      <DropdownMenuItem onSelect={groups.onNew}><Plus /> New group…</DropdownMenuItem>
    </>
  )
}
