import type { AgentScheduleSpec, AgentScheduleState } from '@wire/hostWire'
import { format } from 'date-fns'

type Spec = Required<AgentScheduleSpec>
export type AgentSchedule = (
  | { kind: 'once'; at: Spec['at'] }
  | { kind: 'daily'; time: Spec['time']; zone: Spec['zone'] }
  | { kind: 'interval'; at: Spec['at']; hours: Spec['hours'] }
) & { task?: Spec['task'] }
export type ScheduleState = Omit<AgentScheduleState, 'schedule'> & { schedule: AgentSchedule | null }
export type ScheduleDraft = ReturnType<typeof scheduleDraft>
export const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone
const hourMs = 3_600_000
const lastTimestamp = Date.UTC(9999, 11, 31, 23, 59, 59, 999)
const localStamp = (at: Date) => format(at, "yyyy-MM-dd'T'HH:mm")

export function scheduleDraft(saved?: AgentSchedule | null) {
  const first = saved && saved.kind !== 'daily' ? new Date(saved.at) : new Date(Date.now() + 10 * 60_000)
  return {
    kind: saved?.kind ?? 'off' as const,
    date: format(first, 'yyyy-MM-dd'),
    firstTime: format(first, 'HH:mm'),
    hours: String(saved?.kind === 'interval' ? saved.hours : 6),
    time: saved?.kind === 'daily' ? saved.time : '09:00',
    zone: saved?.kind === 'daily' ? saved.zone : localZone,
    task: saved?.task ?? '',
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
export function scheduleChange(draft: ScheduleDraft, saved: AgentSchedule | null, now = Date.now()): AgentSchedule | null | undefined {
  if (draft.kind === 'off') return saved ? null : undefined
  const time = clockTime(draft.kind === 'daily' ? draft.time : draft.firstTime)
  if (!time) throw new Error('Enter a time such as 14:30 or 2pm.')
  const sameTask = draft.task === (saved?.task ?? '')
  if (draft.kind === 'daily') {
    if (saved?.kind === 'daily' && sameTask && time === saved.time && draft.zone === saved.zone) return undefined
    return { kind: 'daily', time, zone: draft.zone, task: draft.task }
  }

  // Keep the original seconds and offset, including the second occurrence of a repeated local time.
  const stamp = draft.date + 'T' + time
  const original = saved && saved.kind !== 'daily' && stamp === localStamp(new Date(saved.at)) ? saved.at : undefined
  const at = new Date(original ?? stamp)
  if (!Number.isFinite(+at) || localStamp(at) !== stamp) throw new Error('Choose a time that exists on this date in your time zone.')
  const hours = Number(draft.hours)
  if (draft.kind === 'interval' && (!/^\d+$/.test(draft.hours) || hours < 1 || +at + hours * hourMs > lastTimestamp)) {
    throw new Error('Enter a positive whole number of hours within the supported date range.')
  }
  if (sameTask && original && (draft.kind === 'once' && saved?.kind === 'once' ||
    draft.kind === 'interval' && saved?.kind === 'interval' && hours === saved.hours)) return undefined
  const keepAnchor = original && saved?.kind === 'interval' && draft.kind === 'interval'
  if (+at <= now && !keepAnchor) throw new Error('Choose a first run in the future.')
  const instant = original ?? at.toISOString()
  return draft.kind === 'interval'
    ? { kind: 'interval', at: instant, hours, task: draft.task }
    : { kind: 'once', at: instant, task: draft.task }
}

export function upcomingRuns(schedule: Extract<AgentSchedule, { kind: 'interval' }>, now: number): Date[] {
  const anchor = Date.parse(schedule.at)
  const period = schedule.hours * hourMs
  const first = anchor > now ? anchor : anchor + (Math.floor((now - anchor) / period) + 1) * period
  return [first, first + period, first + 2 * period].filter(at => at <= lastTimestamp).map(at => new Date(at))
}
