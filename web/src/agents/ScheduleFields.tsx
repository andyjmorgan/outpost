import type { AgentScheduleSpec, AgentScheduleState } from '@wire/hostWire'
import { format } from 'date-fns'
import { cn } from '../lib'
import { Pick, Row, plain } from '../components/SettingsList'
import { inputClassName } from '../ui/components/input'

// The schema's schedule spec, narrowed by kind to the fields each kind needs.
type Spec = Required<AgentScheduleSpec>
export type AgentSchedule = ({ kind: 'once'; at: Spec['at'] } | { kind: 'daily'; time: Spec['time']; zone: Spec['zone'] }) & { task?: Spec['task'] }
export type ScheduleState = Omit<AgentScheduleState, 'schedule'> & { schedule: AgentSchedule | null }

const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone
const zones = Intl.supportedValuesOf?.('timeZone') ?? []
const localInput = (at: Date) => format(at, "yyyy-MM-dd'T'HH:mm")

type Draft = { kind: 'off' | 'once' | 'daily'; at: string; time: string; zone: string; task: string }

export function scheduleDraft(saved?: AgentSchedule | null): Draft {
  return {
    kind: saved?.kind ?? 'off',
    at: localInput(saved?.kind === 'once' ? new Date(saved.at) : new Date(Date.now() + 10 * 60_000)),
    time: saved?.kind === 'daily' ? saved.time : '09:00',
    zone: saved?.kind === 'daily' ? saved.zone : localZone,
    task: saved?.task ?? '',
  }
}

// undefined means the user left the saved schedule alone. In particular, saving a
// profile must never take over a schedule an MCP client set: saved from here, it
// would run as the owner's.
export function scheduleChange(draft: Draft, saved: AgentSchedule | null): AgentSchedule | null | undefined {
  if (draft.kind === 'off') return saved ? null : undefined
  const sameTask = draft.task === (saved?.task ?? '')
  if (draft.kind === 'daily') {
    if (saved?.kind === 'daily' && sameTask && draft.time === saved.time && draft.zone === saved.zone) return undefined
    return { kind: 'daily', time: draft.time, zone: draft.zone, task: draft.task }
  }
  // Preserve the original precision and offset, including the second occurrence
  // of a repeated local time, when the user has only edited the assignment.
  const sameTime = saved?.kind === 'once' && draft.at === localInput(new Date(saved.at))
  if (sameTime && sameTask) return undefined
  const at = sameTime ? new Date(saved.at) : new Date(draft.at)
  if (!(at.getTime() > Date.now())) throw new Error('Choose a time in the future.')
  return { kind: 'once', at: sameTime ? saved.at : at.toISOString(), task: draft.task }
}

export function ScheduleFields({ draft, onChange, state }: { draft: Draft; onChange: (draft: Draft) => void; state: ScheduleState }) {
  const change = (patch: Partial<Draft>) => onChange({ ...draft, ...patch })
  const localTime = (at: string) => new Date(at).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short' })
  return (
    <>
      <div className="divide-y divide-border rounded-lg border border-border [&>div:focus-within]:bg-elevated">
        <Row label="Repeat"><Pick label="Repeat" value={draft.kind} options={[['off', 'Off'], ['once', 'Once'], ['daily', 'Every day']]} onChange={(v) => change({ kind: v as Draft['kind'] })} /></Row>
        {draft.kind === 'once' && <Row label="Run at" hint={localZone}>
          <input aria-label="Run at" required type="datetime-local" value={draft.at} className={cn(plain, 'w-auto max-w-full')} onChange={(e) => change({ at: e.target.value })} />
        </Row>}
        {draft.kind === 'daily' && <>
          <Row label="Time"><input aria-label="Time" type="time" required value={draft.time} className={cn(plain, 'w-auto max-w-full')} onChange={(e) => change({ time: e.target.value })} /></Row>
          <Row label="Time zone"><Pick label="Time zone" value={draft.zone} options={[...new Set([draft.zone, localZone, 'UTC', ...zones])].map((s) => [s, s])} onChange={(zone) => change({ zone })} /></Row>
        </>}
      </div>
      {draft.kind !== 'off' && <label className="block space-y-1.5 text-[13px] font-medium">
        <span>Assignment</span>
        <textarea rows={3} className={inputClassName + ' min-h-20 resize-y py-2 font-normal'} value={draft.task} onChange={(e) => change({ task: e.target.value })} placeholder="Use the agent’s standing prompt" />
      </label>}
      {state.nextAt && state.schedule?.kind === 'daily' && draft.kind === 'daily' && draft.time === state.schedule.time && draft.zone === state.schedule.zone &&
        <p className="text-xs text-muted-foreground">Next run · {localTime(state.nextAt)}</p>}
      {state.wakeAt && <p className="text-xs text-muted-foreground">Temporary wake · {localTime(state.wakeAt)}</p>}
    </>
  )
}
