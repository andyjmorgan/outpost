import { Clock3, Minus, Plus, X } from 'lucide-react'
import { format } from 'date-fns'
import { Pick, Row, Switch } from '../components/SettingsList'
import { Button } from '../ui/components/button'
import { inputClassName } from '../ui/components/input'
import { clockTime, localZone, pendingWakes, scheduleChange, upcomingRuns, type ScheduleDraft, type ScheduleState } from './schedule'
import { ScheduleDate } from './ScheduleDate'

const zones = Intl.supportedValuesOf?.('timeZone') ?? []
const localTime = (at: string) => new Date(at).toLocaleString(undefined, { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'short' })

function IntervalPreview({ draft, state }: { draft: ScheduleDraft; state: ScheduleState }) {
  const now = Date.now()
  let runs: Date[]
  try {
    const schedule = scheduleChange(draft, state.schedule, now) ?? state.schedule
    if (schedule?.kind !== 'interval') return null
    runs = upcomingRuns(schedule, now)
  } catch (error) {
    return <p className="px-4 py-3 text-xs text-danger">{(error as Error).message}</p>
  }
  return <div className="space-y-2 px-4 py-3">
    <h3 className="text-[13px] font-medium">Upcoming runs</h3>
    <ol aria-label="Upcoming runs" aria-live="polite" className="grid grid-cols-3 divide-x divide-border">
      {runs.map(at => <li key={+at} className="min-w-0 px-2.5 first:pl-0">
        <time dateTime={at.toISOString()} title={localTime(at.toISOString())}>
          <span className="block text-xs text-muted-foreground">{at.toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' })}</span>
          <span className="text-lg font-medium tabular-nums">{format(at, 'HH:mm')}</span>
        </time>
      </li>)}
    </ol>
  </div>
}

function Wakes({ state, removed, onRemove }: { state: ScheduleState; removed: string[]; onRemove?: (id: string) => void }) {
  const wakes = pendingWakes(state).filter(w => !removed.includes(w.id))
  if (!wakes.length) return null
  return <div className="space-y-1.5">
    <h3 className="text-[13px] font-medium">Wakes</h3>
    <ul aria-label="Wakes" className="divide-y divide-border rounded-xl border border-border">
      {wakes.map(w => <li key={w.id || w.at} className="flex items-start gap-2 px-3 py-2">
        <div className="min-w-0 flex-1">
          <time dateTime={w.at} className="block text-xs text-muted-foreground">{localTime(w.at)}</time>
          {w.message && <p className="line-clamp-3 whitespace-pre-wrap break-words text-[13px]">{w.message}</p>}
        </div>
        {w.id && onRemove && <Button variant="ghost" size="iconSm" aria-label={`Remove wake at ${localTime(w.at)}`} title="Remove wake" onClick={() => onRemove(w.id)}><X /></Button>}
      </li>)}
    </ul>
  </div>
}

export function ScheduleFields({ draft, onChange, state, removedWakes = [], onRemoveWake, offerCompact }: {
  draft: ScheduleDraft
  onChange: (draft: ScheduleDraft) => void
  state: ScheduleState
  /** Wakes to cancel when the dialog is saved. */
  removedWakes?: string[]
  onRemoveWake?: (id: string) => void
  /** Offer Compact after run: the account's Labs switch is on and the machine keeps the setting. */
  offerCompact?: boolean
}) {
  const change = (patch: Partial<ScheduleDraft>) => onChange({ ...draft, ...patch })
  const daily = draft.kind === 'daily'
  const time = daily ? draft.time : draft.firstTime
  const changeTime = (value: string) => change(daily ? { time: value } : { firstTime: value })
  const hours = Number(draft.hours)
  const step = (amount: number) => change({ hours: String(Math.max(1, (Number.isSafeInteger(hours) ? hours : 0) + amount)) })
  return <>
    <div className="divide-y divide-border rounded-xl border border-border">
      <Row label="Repeat"><Pick label="Repeat" value={draft.kind} options={[['off', 'Off'], ['daily', 'Every day'], ['interval', 'Every X hours']]} onChange={v => change({ kind: v as ScheduleDraft['kind'] })} /></Row>
      {draft.kind === 'interval' && <Row label="Interval">
        <div className="flex items-center gap-2">
          <div className="flex items-center rounded-lg border border-border bg-elevated transition-[border-color,box-shadow] duration-150 has-[input:focus]:border-accent has-[input:focus]:ring-[3px] has-[input:focus]:ring-accent/15">
            <Button variant="ghost" size="icon" className="size-[42px] md:size-[30px]" aria-label="Fewer hours" disabled={hours <= 1} onClick={() => step(-1)}><Minus /></Button>
            <input aria-label="Interval in hours" required inputMode="numeric" pattern="[0-9]+" value={draft.hours}
              className="h-[42px] w-12 border-x border-border bg-transparent px-1 text-center text-[13px] tabular-nums outline-none md:h-[30px]" onChange={e => change({ hours: e.target.value })} />
            <Button variant="ghost" size="icon" className="size-[42px] md:size-[30px]" aria-label="More hours" onClick={() => step(1)}><Plus /></Button>
          </div>
          <span>{hours === 1 ? 'hour' : 'hours'}</span>
        </div>
      </Row>}
      {draft.kind === 'interval' && <ScheduleDate date={draft.date} onChange={date => change({ date })} />}
      {draft.kind !== 'off' && <Row label="Time" hint={daily ? undefined : localZone}>
        <label className="flex h-11 items-center gap-2 rounded-lg border border-border bg-elevated transition-[border-color,box-shadow] duration-150 px-2.5 focus-within:border-accent focus-within:ring-[3px] focus-within:ring-accent/15 md:h-8">
          <Clock3 aria-hidden="true" className="size-4 text-muted-foreground" />
          <input aria-label="Time" required autoComplete="off" spellCheck={false} value={time} onChange={e => changeTime(e.target.value)}
            onBlur={() => { const normalized = clockTime(time); if (normalized) changeTime(normalized) }}
            className="w-[7ch] bg-transparent text-[13px] tabular-nums outline-none" />
        </label>
      </Row>}
      {daily && <Row label="Time zone"><Pick label="Time zone" value={draft.zone} options={[...new Set([draft.zone, localZone, 'UTC', ...zones])].map(s => [s, s])} onChange={zone => change({ zone })} /></Row>}
      {offerCompact && draft.kind !== 'off' && <Row label="Compact after run" hint="Summarises the chat after each run if it’s over 100K tokens, so the next run starts small.">
        <Switch label="Compact after run" on={draft.compactAfter} onChange={compactAfter => change({ compactAfter })} />
      </Row>}
      {draft.kind === 'interval' && <IntervalPreview draft={draft} state={state} />}
    </div>
    {draft.kind !== 'off' && <label className="block space-y-1.5 text-[13px] font-medium">
      <span>Assignment</span>
      <textarea rows={3} className={inputClassName + ' min-h-20 resize-y py-2 font-normal'} value={draft.task} onChange={e => change({ task: e.target.value })} placeholder="Use the agent’s standing prompt" />
    </label>}
    {state.nextAt && state.schedule?.kind === 'daily' && daily && clockTime(draft.time) === state.schedule.time && draft.zone === state.schedule.zone &&
      <p className="text-xs text-muted-foreground">Next run · {localTime(state.nextAt)}</p>}
    <Wakes state={state} removed={removedWakes} onRemove={onRemoveWake} />
  </>
}
