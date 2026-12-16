import type { AgentScheduleSpec, AgentScheduleState, AgentWake } from '@wire/hostWire'
import { format } from 'date-fns'

type Spec = Required<AgentScheduleSpec>
/** A recurring assignment. One-off runs are wakes. */
export type AgentSchedule = (
  | { kind: 'daily'; time: Spec['time']; zone: Spec['zone'] }
  | { kind: 'interval'; at: Spec['at']; hours: Spec['hours'] }
) & { task?: Spec['task']; paused?: boolean; compactAfter?: boolean }
export type ScheduleState = Omit<AgentScheduleState, 'schedule' | 'wakes'> & { schedule: AgentSchedule | null; wakes?: AgentWake[]; namedSchedules?: import('./namedSchedules').NamedSchedule[] }
export type ScheduleDraft = ReturnType<typeof scheduleDraft>
export const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone
const hourMs = 3_600_000
const lastTimestamp = Date.UTC(9999, 11, 31, 23, 59, 59, 999)
const localStamp = (at: Date) => format(at, "yyyy-MM-dd'T'HH:mm")

/** Pending wakes, soonest first. A host from before several wakes reports its one wake without an id. */
export function pendingWakes(state: ScheduleState): AgentWake[] {
  return state.wakes ?? (state.wakeAt ? [{ id: '', at: state.wakeAt }] : [])
}

// A machine from before recurring-only schedules may still hold a one-time schedule: it shows as Off.
const recurring = (saved?: AgentSchedule | null) => saved?.kind === 'daily' || saved?.kind === 'interval' ? saved : undefined

export function scheduleDraft(stored?: AgentSchedule | null) {
  const saved = recurring(stored)
  const first = saved?.kind === 'interval' ? new Date(saved.at) : new Date(Date.now() + 10 * 60_000)
  return {
    kind: (saved?.kind ?? 'off') as 'off' | AgentSchedule['kind'],
    date: format(first, 'yyyy-MM-dd'),
    firstTime: format(first, 'HH:mm'),
    hours: String(saved?.kind === 'interval' ? saved.hours : 6),
    time: saved?.kind === 'daily' ? saved.time : '09:00',
    zone: saved?.kind === 'daily' ? saved.zone : localZone,
    task: saved?.task ?? '',
    compactAfter: !!saved?.compactAfter,
  }
}

// Accept clock times with or without a colon, and an optional am/pm suffix.
export function clockTime(input: string): string | undefined {
  const match = input.trim().match(/^(\d{1,2})(?::?(\d{2}))?\s*(am|pm)?$/i)
  if (!match) return
  let hour = Number(match[1])
  const minutes = match[2] ?? '00'
  const suffix = match[3]?.toLowerCase()
  if (Number(minutes) > 59 || (suffix ? hour < 1 || hour > 12 : hour > 23)) return
  if (suffix) hour = hour % 12 + (suffix === 'pm' ? 12 : 0)
  return String(hour).padStart(2, '0') + ':' + minutes
}

// An untouched definition stays under its original scheduling grant.
export function scheduleChange(draft: ScheduleDraft, stored: AgentSchedule | null, now = Date.now()): AgentSchedule | null | undefined {
  const saved = recurring(stored) ?? null
  if (draft.kind === 'off') return saved ? null : undefined
  const time = clockTime(draft.kind === 'daily' ? draft.time : draft.firstTime)
  if (!time) throw new Error('Enter a time such as 14:30 or 2pm.')
  const sameTask = draft.task === (saved?.task ?? '') && draft.compactAfter === !!saved?.compactAfter
  const compact = draft.compactAfter ? { compactAfter: true } : {}
  if (draft.kind === 'daily') {
    if (saved?.kind === 'daily' && sameTask && time === saved.time && draft.zone === saved.zone) return undefined
    return { kind: 'daily', time, zone: draft.zone, task: draft.task, ...compact }
  }

  // Keep the original seconds and offset, including the second occurrence of a repeated local time.
  const stamp = draft.date + 'T' + time
  const original = saved?.kind === 'interval' && stamp === localStamp(new Date(saved.at)) ? saved.at : undefined
  const at = new Date(original ?? stamp)
  if (!Number.isFinite(+at) || localStamp(at) !== stamp) throw new Error('Choose a time that exists on this date in your time zone.')
  const hours = Number(draft.hours)
  if (!/^\d+$/.test(draft.hours) || hours < 1 || +at + hours * hourMs > lastTimestamp) {
    throw new Error('Enter a positive whole number of hours within the supported date range.')
  }
  if (sameTask && original && saved?.kind === 'interval' && hours === saved.hours) return undefined
  if (+at <= now && !original) throw new Error('Choose a first run in the future.')
  return { kind: 'interval', at: original ?? at.toISOString(), hours, task: draft.task, ...compact }
}

export function upcomingRuns(schedule: Extract<AgentSchedule, { kind: 'interval' }>, now: number): Date[] {
  const anchor = Date.parse(schedule.at)
  const period = schedule.hours * hourMs
  const first = anchor > now ? anchor : anchor + (Math.floor((now - anchor) / period) + 1) * period
  return [first, first + period, first + 2 * period].filter(at => at <= lastTimestamp).map(at => new Date(at))
}
