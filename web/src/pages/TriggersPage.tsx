import { useCallback, useEffect, useMemo, useState, type ReactNode } from 'react'
import { ChevronRight, EllipsisVertical, LoaderCircle, Pencil, Power, Timer, X } from 'lucide-react'
import { addDays, differenceInMinutes, format, isSameDay } from 'date-fns'
import { toast } from 'sonner'
import { cancelWake, readSchedule, saveSchedule } from '../agents/profiles'
import type { ScheduleState } from '../agents/schedule'
import { triggerLists, type ScheduleTrigger, type WakeTrigger } from '../agents/triggers'
import { useAgentEditor } from '../agents/useAgentEditor'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { SessionIcon } from '../components/HarnessIcon'
import { ListCard, ListEmpty, ListRows } from '../components/ListCard'
import { PageHeader } from '../components/PageHeader'
import { Switch } from '../components/SettingsList'
import { cn } from '../lib'
import { listRelayHosts, listTimers, machineLabel, type TimerSummary } from '../outpost/hosts'
import { refusal } from '../outpost/sessions'
import { useActivity, type Activity, type ActivityRow } from '../session/activity'
import { Button } from '../ui/components/button'
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from '../ui/components/dropdown-menu'

type Host = Activity['hosts'][number]
type Source = { row: ActivityRow; host: Host }
const keyOf = (row: ActivityRow) => row.hostId + '/' + row.session.id

/** A time as a row shows it: "in 25 minutes", "today 14:00", "tomorrow 09:00", "Fri 10:00". */
export function when(at: Date, now = new Date()): string {
  const minutes = differenceInMinutes(at, now)
  if (minutes < 1) return 'due now'
  if (minutes < 60) return `in ${minutes} minute${minutes === 1 ? '' : 's'}`
  const clock = format(at, 'HH:mm')
  if (isSameDay(at, now)) return `today ${clock}`
  if (isSameDay(at, addDays(now, 1))) return `tomorrow ${clock}`
  if (minutes < 6 * 24 * 60) return `${format(at, 'EEE')} ${clock}`
  return format(at, 'd MMM HH:mm')
}

function Group({ label, count, children }: { label: string; count: number; children: ReactNode }) {
  const [open, setOpen] = useState(true)
  return (
    <section aria-label={label}>
      <button type="button" aria-expanded={open} onClick={() => setOpen(!open)}
        className="flex w-full cursor-pointer items-center min-h-11 gap-1.5 px-1 text-left text-xs font-medium text-muted-foreground hover:text-foreground">
        <ChevronRight className={cn('size-3 shrink-0 transition-transform', open && 'rotate-90')} />
        {label}
        <span className="font-mono text-[11px] text-faint-foreground">{count}</span>
      </button>
      {open && <ListRows className="@container/triggers -mx-2 divide-border/60 md:-mx-3">{children}</ListRows>}
    </section>
  )
}

/** A list row after the Agents page: on the page, not in a card; hairline dividers; actions in a kebab menu; dimmed when off. */
function Row({ mark, title, sub, machine, time, control, menu, onOpen, dim }: {
  mark: ReactNode; title: string; sub?: ReactNode; machine?: string; time: string; control?: ReactNode; menu?: ReactNode; onOpen?: () => void; dim?: boolean
}) {
  const body = <>
    {mark}
    <span className="min-w-0 flex-1">
      <span className="block truncate text-sm font-semibold">{title}</span>
      {sub && <span className="block truncate text-xs text-muted-foreground">{sub}</span>}
      <span className="block truncate text-xs text-faint-foreground @min-[700px]/triggers:hidden">{machine ? `${machine} · ${time}` : time}</span>
    </span>
    <span className="hidden min-w-0 flex-1 truncate text-sm text-muted-foreground @min-[700px]/triggers:block">{machine}</span>
    <span className="hidden w-36 shrink-0 font-mono text-xs text-muted-foreground @min-[700px]/triggers:block">{time}</span>
  </>
  const cls = cn('flex min-w-0 flex-1 items-center gap-3 py-3 pl-4 pr-2 text-left @min-[700px]/triggers:min-h-[67px]', dim && 'opacity-60')
  return (
    <div className="flex items-center pr-1 hover:bg-elevated focus-within:bg-elevated">
      {onOpen
        ? <button type="button" onClick={onOpen} aria-label={`Edit ${title}'s schedule`} className={cn(cls, 'cursor-pointer focus-visible:-outline-offset-2')}>{body}</button>
        : <div className={cls}>{body}</div>}
      <span className="flex w-10 shrink-0 justify-end">{control}</span>
      <span className="grid w-11 shrink-0 place-items-center">{menu}</span>
    </div>
  )
}

function Menu({ title, busy, children }: { title: string; busy?: boolean; children: ReactNode }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon" className="size-11 text-muted-foreground" aria-label={`Actions for ${title}`} disabled={busy}>
          {busy ? <LoaderCircle className="animate-spin" /> : <EllipsisVertical />}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="[&_[role=menuitem]]:min-h-11">{children}</DropdownMenuContent>
    </DropdownMenu>
  )
}

type Confirm = { kind: 'off'; item: ScheduleTrigger<Source> } | { kind: 'wake'; item: WakeTrigger<Source> }

export function TriggersPage() {
  const { rows, hosts, loaded } = useActivity()
  // Agents whose machine will show this browser their schedule: steer access on a connected machine.
  const sources = useMemo(() => rows.flatMap((row) => {
    const host = hosts.find((h) => h.hostId === row.hostId)
    return row.session.agent && host?.manageSchedules && !row.stale ? [{ row, host }] : []
  }), [rows, hosts])
  const sourceKeys = sources.map((s) => keyOf(s.row)).sort().join(',')
  const [states, setStates] = useState<Record<string, ScheduleState>>({})
  const [read, setRead] = useState(false)
  const [busy, setBusy] = useState<string>()
  const [confirm, setConfirm] = useState<Confirm & { busy?: boolean; error?: string }>()
  const [elsewhere, setElsewhere] = useState<{ hostId: string; name: string; online: boolean; timers: TimerSummary }[]>([])

  const readOne = useCallback(async ({ row }: Source) => {
    const state = await readSchedule(row.hostId, row.session.id)
    setStates((current) => ({ ...current, [keyOf(row)]: state }))
  }, [])

  // Each agent's machine is asked for its schedule and wakes; nothing of them is kept here or sent
  // to the server. Asked again every minute while the page is open, and after every change.
  useEffect(() => {
    let live = true
    const load = async () => {
      const read = await Promise.allSettled(sources.map(async (s) => [keyOf(s.row), await readSchedule(s.row.hostId, s.row.session.id)] as const))
      if (!live) return
      setStates(Object.fromEntries(read.flatMap((r) => (r.status === 'fulfilled' ? [r.value] : []))))
      setRead(true)
    }
    void load()
    const timer = setInterval(() => void load(), 60_000)
    return () => { live = false; clearInterval(timer) }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [sourceKeys])

  // Machines this browser cannot read: the server's count and next time is all that is shown.
  const readable = useMemo(() => new Set(hosts.filter((h) => h.manageSchedules).map((h) => h.hostId)), [hosts])
  useEffect(() => {
    let live = true
    Promise.all([listRelayHosts(), listTimers()]).then(([relay, timers]) => {
      if (!live) return
      setElsewhere(timers.flatMap((t) => {
        const r = relay.find((h) => h.hostId === t.device)
        return r && !readable.has(r.hostId) ? [{ hostId: r.hostId, name: machineLabel(r), online: r.online, timers: t }] : []
      }))
    }, () => {})
    return () => { live = false }
  }, [readable])

  const { schedules, wakes } = useMemo(() => triggerLists(sources.flatMap((s) => {
    const state = states[keyOf(s.row)]
    return state ? [{ row: s, key: keyOf(s.row), agent: s.row.title, state }] : []
  })), [sources, states])

  const editor = useAgentEditor(undefined, () => void Promise.allSettled(sources.map(readOne)))

  const act = async (key: string, source: Source, change: () => Promise<unknown>) => {
    setBusy(key)
    try {
      await change()
      await readOne(source)
    } catch (e) {
      toast.error(refusal(e))
    } finally {
      setBusy(undefined)
    }
  }
  const setPaused = (s: ScheduleTrigger<Source>, paused: boolean) =>
    act(s.key, s.row, () => saveSchedule(s.row.row.hostId, s.row.row.session.id, { ...s.schedule, paused }, s.state.revision))

  const confirmIt = async () => {
    if (!confirm) return
    setConfirm({ ...confirm, busy: true, error: undefined })
    const { row } = confirm.item
    try {
      if (confirm.kind === 'off') await saveSchedule(row.row.hostId, row.row.session.id, null, confirm.item.state.revision)
      else await cancelWake(row.row.hostId, row.row.session.id, confirm.item.id)
      await readOne(row)
      setConfirm(undefined)
    } catch (e) {
      setConfirm({ ...confirm, busy: false, error: refusal(e) })
    }
  }

  const mark = (row: ActivityRow) => <SessionIcon session={row.session} size="lg" />
  const empty = !schedules.length && !wakes.length && !elsewhere.length
  return (
    <>
      <PageHeader title="Triggers" />
      {empty && (
        <ListCard>
          <ListEmpty icon={Timer} title={!loaded || (sources.length && !read) ? 'Loading triggers…' : 'Nothing scheduled'}
            hint={!loaded || (sources.length && !read) ? undefined : 'Schedules and wakes you give your agents appear here.'} />
        </ListCard>
      )}
      {!!schedules.length && (
        <Group label="Schedules" count={schedules.length}>
          {schedules.map((s) => {
            const { row, host } = s.row
            return (
              <Row key={s.key} mark={mark(row)} title={row.title} sub={s.repeats} machine={row.machine} dim={s.paused}
                time={s.paused ? 'paused' : s.next ? when(s.next) : '—'}
                onOpen={() => void editor.edit(row, host, 'Schedule')}
                control={<span title={host.pauseSchedules ? undefined : `Update Outpost on ${row.machine} to pause schedules.`}>
                  <Switch label={`${row.title}'s schedule ${s.paused ? 'paused' : 'active'}`} on={!s.paused}
                    disabled={!host.pauseSchedules || busy === s.key} onChange={(on) => void setPaused(s, !on)} />
                </span>}
                menu={<Menu title={row.title} busy={busy === s.key || editor.opening === keyOf(row)}>
                  <DropdownMenuItem onSelect={() => void editor.edit(row, host, 'Schedule')}><Pencil /> Edit</DropdownMenuItem>
                  <DropdownMenuItem className="text-danger [&_svg]:text-danger" onSelect={() => setConfirm({ kind: 'off', item: s })}><Power /> Turn off</DropdownMenuItem>
                </Menu>} />
            )
          })}
        </Group>
      )}
      {!!wakes.length && (
        <Group label="Pending wakes" count={wakes.length}>
          {wakes.map((w) => {
            const { row } = w.row
            return (
              <Row key={w.key} mark={mark(row)} title={row.title} machine={row.machine} time={when(w.at)}
                sub={w.message || <span className="italic">Fixed reminder</span>}
                menu={<Menu title={row.title} busy={busy === w.key}>
                  <DropdownMenuItem className="text-danger [&_svg]:text-danger" onSelect={() => setConfirm({ kind: 'wake', item: w })}><X /> Cancel wake</DropdownMenuItem>
                </Menu>} />
            )
          })}
        </Group>
      )}
      {!!elsewhere.length && (
        <Group label={elsewhere.every((e) => !e.online) ? 'Offline' : 'Not shown here'} count={elsewhere.length}>
          {elsewhere.map((e) => (
            <Row key={e.hostId} title={e.name}
              mark={<span aria-hidden="true" className="grid size-9 shrink-0 place-items-center"><span className={cn('size-2 rounded-full', e.online ? 'bg-faint-foreground' : 'bg-warning')} /></span>}
              sub={`${e.timers.count} trigger${e.timers.count === 1 ? '' : 's'}. ${e.online ? 'Seeing them needs steer access or a newer Outpost.' : 'Details are on the machine.'}`}
              time={new Date(e.timers.nextAt) <= new Date() ? 'runs when back' : 'next ' + when(new Date(e.timers.nextAt))} />
          ))}
        </Group>
      )}
      {editor.dialogs}
      <ConfirmDialog open={!!confirm}
        title={confirm?.kind === 'off' ? `Turn off ${confirm.item.row.row.title}'s schedule?` : `Cancel this wake for ${confirm?.item.row.row.title ?? 'this agent'}?`}
        description={confirm?.kind === 'off' ? 'The schedule is removed from the machine. Pause it instead to keep it for later.' : 'It is removed from the machine and will not run.'}
        confirmLabel={confirm?.kind === 'off' ? 'Turn off' : 'Cancel wake'} cancelLabel="Keep"
        busy={confirm?.busy} error={confirm?.error} onCancel={() => !confirm?.busy && setConfirm(undefined)} onConfirm={() => void confirmIt()} />
    </>
  )
}
