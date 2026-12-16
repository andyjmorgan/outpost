import { useCallback, useEffect, useMemo, useState, type ComponentProps, type ReactNode } from 'react'
import { Pencil, Power, Timer, X } from 'lucide-react'
import { toast } from 'sonner'
import { cancelWake, readSchedule, readNamedTriggerState, saveSchedule } from '../agents/profiles'
import { namedScheduleClient } from '../agents/namedSchedules'
import type { ScheduleState } from '../agents/schedule'
import { triggerLists, when, type ScheduleTrigger, type WakeTrigger } from '../agents/triggers'
import { useAgentEditor } from '../agents/useAgentEditor'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { SessionIcon } from '../components/HarnessIcon'
import { ListCard, ListEmpty, PageRow, RowColumn, RowGroup, RowMenu } from '../components/ListCard'
import { PageHeader } from '../components/PageHeader'
import { Switch } from '../components/SettingsList'
import { cn } from '../lib'
import { listRelayHosts, listTimers, machineLabel, type TimerSummary } from '../outpost/hosts'
import { refusal } from '../outpost/sessions'
import { useActivity, type Activity, type ActivityRow } from '../session/activity'
import { rowKey } from '../session/rowKey'
import { DropdownMenuItem } from '../ui/components/dropdown-menu'

type Host = Activity['hosts'][number]
type Source = { row: ActivityRow; host: Host }

/** A group that starts open. Which are folded matters to nothing else, so each keeps it. */
function Group(props: { label: string; count: number; children: ReactNode }) {
  const [open, setOpen] = useState(true)
  return <RowGroup {...props} open={open} onToggle={() => setOpen(!open)} />
}

/** A trigger's row: whose it is, where and when, with a cell each for the switch and the menu. Dimmed when off. */
function Row({ title, machine, time, dim, ...slots }: Pick<ComponentProps<typeof PageRow>, 'mark' | 'sub' | 'control' | 'menu' | 'onOpen'> & {
  title: string; machine?: string; time: string; dim?: boolean
}) {
  return (
    <PageRow cells {...slots} title={title} label={`Edit ${title}'s schedule`} dim={dim ? 'main' : undefined}
      narrow={machine ? `${machine} · ${time}` : time}
      columns={<>
        <RowColumn>{machine}</RowColumn>
        <RowColumn fixed className="w-36 font-mono">{time}</RowColumn>
      </>} />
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
  const sourceKeys = sources.map((s) => rowKey(s.row)).sort().join(',')
  const [states, setStates] = useState<Record<string, ScheduleState>>({})
  const [read, setRead] = useState(false)
  const [busy, setBusy] = useState<string>()
  const [confirm, setConfirm] = useState<Confirm & { busy?: boolean; error?: string }>()
  const [elsewhere, setElsewhere] = useState<{ hostId: string; name: string; online: boolean; timers: TimerSummary }[]>([])

  const readSource = ({ row, host }: Source) => (host.multiSchedules ? readNamedTriggerState : readSchedule)(row.hostId, row.session.id)
  const [errors, setErrors] = useState<Record<string, string>>({})
  const readOne = useCallback(async (source: Source) => {
    const { row } = source
    const state = await readSource(source)
    setStates((current) => ({ ...current, [rowKey(row)]: state }))
  }, [])

  // Each agent's machine is asked for its schedule and wakes; nothing of them is kept here or sent
  // to the server. Asked again every minute while the page is open, and after every change.
  useEffect(() => {
    let live = true
    const load = async () => {
      const read = await Promise.allSettled(sources.map(async (s) => [rowKey(s.row), await readSource(s)] as const))
      if (!live) return
      setStates(old => ({ ...old, ...Object.fromEntries(read.flatMap(r => r.status === 'fulfilled' ? [r.value] : [])) }))
      setErrors(Object.fromEntries(read.flatMap((r, i) => r.status === 'rejected' ? [[rowKey(sources[i].row), refusal(r.reason)]] : [])))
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
    const state = states[rowKey(s.row)]
    return state ? [{ row: s, key: rowKey(s.row), agent: s.row.title, state }] : []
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
    act(s.key, s.row, () => s.named ? namedScheduleClient(s.row.row.hostId, s.row.row.session.id).update(s.named, { paused }, crypto.randomUUID()) : saveSchedule(s.row.row.hostId, s.row.row.session.id, { ...s.schedule, paused }, s.state.revision))

  const confirmIt = async () => {
    if (!confirm) return
    setConfirm({ ...confirm, busy: true, error: undefined })
    const { row } = confirm.item
    try {
      if (confirm.kind === 'off') { if (confirm.item.named) await namedScheduleClient(row.row.hostId, row.row.session.id).remove(confirm.item.named, crypto.randomUUID()); else await saveSchedule(row.row.hostId, row.row.session.id, null, confirm.item.state.revision) }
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
      {Object.entries(errors).map(([key, error]) => <p role="alert" key={key} className="p-4 text-[13px] text-danger">Couldn’t read triggers: {error}</p>)}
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
              <Row key={s.key} mark={mark(row)} title={s.named?.spec.name ?? row.title} sub={s.named ? `${row.title} · ${s.repeats}${s.named.latestRun ? ` · Last: ${s.named.latestRun.status}` : ''}` : s.repeats} machine={row.machine} dim={s.paused}
                time={s.paused ? 'paused' : s.next ? when(s.next) : '—'}
                onOpen={() => void editor.edit(row, host, 'Triggers', s.named?.id)}
                control={<span title={host.pauseSchedules ? undefined : `Update Outpost on ${row.machine} to pause schedules.`}>
                  <Switch label={`${s.named?.spec.name ?? row.title}'s schedule ${s.paused ? 'paused' : 'active'}`} on={!s.paused}
                    disabled={!host.pauseSchedules || busy === s.key} onChange={(on) => void setPaused(s, !on)} />
                </span>}
                menu={<RowMenu title={s.named?.spec.name ?? row.title} busy={busy === s.key || editor.opening === rowKey(row)}>
                  <DropdownMenuItem onSelect={() => void editor.edit(row, host, 'Triggers', s.named?.id)}><Pencil /> Edit</DropdownMenuItem>
                  <DropdownMenuItem danger onSelect={() => setConfirm({ kind: 'off', item: s })}><Power /> {s.named ? 'Remove' : 'Turn off'}</DropdownMenuItem>
                </RowMenu>} />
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
                menu={<RowMenu title={row.title} busy={busy === w.key}>
                  <DropdownMenuItem danger onSelect={() => setConfirm({ kind: 'wake', item: w })}><X /> Cancel wake</DropdownMenuItem>
                </RowMenu>} />
            )
          })}
        </Group>
      )}
      {!!elsewhere.length && (
        <Group label={elsewhere.every((e) => !e.online) ? 'Offline' : 'Not shown here'} count={elsewhere.length}>
          {elsewhere.map((e) => (
            <Row key={e.hostId} title={e.name}
              mark={<span aria-hidden="true" className="grid size-9 shrink-0 place-items-center"><span className={cn('size-2 rounded-full', e.online ? 'bg-faint-foreground' : 'bg-warning')} /></span>}
              sub={`${e.timers.count} timer${e.timers.count === 1 ? '' : 's'} registered. ${e.online ? 'Seeing them needs steer access or a newer Outpost.' : 'Details are on the machine.'}`}
              time={new Date(e.timers.nextAt) <= new Date() ? 'runs when back' : 'next ' + when(new Date(e.timers.nextAt))} />
          ))}
        </Group>
      )}
      {editor.dialogs}
      <ConfirmDialog open={!!confirm}
        title={confirm?.kind === 'off' ? `Remove ${confirm.item.named?.spec.name ?? confirm.item.row.row.title + "'s schedule"}?` : `Cancel this wake for ${confirm?.item.row.row.title ?? 'this agent'}?`}
        description={confirm?.kind === 'off' ? 'The schedule is removed from the machine. Pause it instead to keep it for later.' : 'It is removed from the machine and will not run.'}
        confirmLabel={confirm?.kind === 'off' ? 'Turn off' : 'Cancel wake'} cancelLabel="Keep"
        busy={confirm?.busy} error={confirm?.error} onCancel={() => !confirm?.busy && setConfirm(undefined)} onConfirm={() => void confirmIt()} />
    </>
  )
}
