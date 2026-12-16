import { differenceInMinutes, format } from 'date-fns'
import { scheduleSummary, type NamedSchedule } from './namedSchedules'
import { nearDay } from '../lib'
import { pendingWakes, upcomingRuns, type AgentSchedule, type ScheduleState } from './schedule'

/** An agent, where it lives, and what its machine told us of its schedule and wakes. */
export interface TriggerSource<R = unknown> {
  row: R
  key: string
  agent: string
  state: ScheduleState
}

export interface ScheduleTrigger<R = unknown> {
  key: string
  row: R
  state: ScheduleState
  named?: NamedSchedule
  schedule: AgentSchedule
  /** How it repeats: "Daily 09:00 Europe/Dublin", "Every 6 hours". */
  repeats: string
  paused: boolean
  /** The next run; none while paused, or when the machine did not say. */
  next?: Date
}

export interface WakeTrigger<R = unknown> {
  key: string
  row: R
  id: string
  at: Date
  /** Empty for the fixed reminder. */
  message: string
}

export function repeats(s: AgentSchedule): string {
  if (s.kind === 'daily') return `Daily ${s.time} ${s.zone}`
  return s.hours === 1 ? 'Every hour' : `Every ${s.hours} hours`
}

/** When a trigger is due, as its row shows it: "due now", "in 25 minutes", "today 14:00", "tomorrow 09:00", "Fri 10:00", "20 Jan 10:00". */
export function when(at: Date, now = new Date()): string {
  const minutes = differenceInMinutes(at, now)
  if (minutes < 1) return 'due now'
  if (minutes < 60) return `in ${minutes} minute${minutes === 1 ? '' : 's'}`
  const clock = format(at, 'HH:mm')
  const day = nearDay(at, now)
  if (day) return `${day} ${clock}`
  if (minutes < 6 * 24 * 60) return `${format(at, 'EEE')} ${clock}`
  return format(at, 'd MMM HH:mm')
}

const time = (d?: Date) => (d && Number.isFinite(+d) ? +d : Infinity)

/**
 * The schedules and pending wakes of the given agents. Schedules run soonest first, paused ones
 * last; wakes soonest first. Ties go by agent name.
 */
export function triggerLists<R>(sources: TriggerSource<R>[], now = Date.now()) {
  const schedules: (ScheduleTrigger<R> & { agent: string })[] = []
  const wakes: (WakeTrigger<R> & { agent: string })[] = []
  for (const { row, key, agent, state } of sources) {
    for (const named of state.namedSchedules ?? []) {
      const spec = named.spec
      schedules.push({ key: `${key}/schedule/${named.id}`, row, agent, state, named, schedule: spec as AgentSchedule, repeats: scheduleSummary(spec), paused: !!spec.paused, next: named.nextAt ? new Date(named.nextAt) : undefined })
    }
    const s = state.schedule
    if (s?.kind === 'daily' || s?.kind === 'interval') {
      const paused = !!s.paused
      const next = paused ? undefined : state.nextAt ? new Date(state.nextAt) : s.kind === 'interval' ? upcomingRuns(s, now)[0] : undefined
      schedules.push({ key: `${key}/schedule`, row, agent, state, schedule: s, repeats: repeats(s), paused, next })
    }
    pendingWakes(state).forEach((w, i) => {
      wakes.push({ key: `${key}/wake/${w.id || i}`, row, agent, id: w.id, at: new Date(w.at), message: w.message ?? '' })
    })
  }
  schedules.sort((a, b) => Number(a.paused) - Number(b.paused) || time(a.next) - time(b.next) || a.agent.localeCompare(b.agent))
  wakes.sort((a, b) => time(a.at) - time(b.at) || a.agent.localeCompare(b.agent) || a.key.localeCompare(b.key))
  return { schedules, wakes }
}
