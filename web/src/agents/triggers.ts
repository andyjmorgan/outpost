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

const time = (d?: Date) => (d && Number.isFinite(+d) ? +d : Infinity)

/**
 * The schedules and pending wakes of the given agents. Schedules run soonest first, paused ones
 * last; wakes soonest first. Ties go by agent name.
 */
export function triggerLists<R>(sources: TriggerSource<R>[], now = Date.now()) {
  const schedules: (ScheduleTrigger<R> & { agent: string })[] = []
  const wakes: (WakeTrigger<R> & { agent: string })[] = []
  for (const { row, key, agent, state } of sources) {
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
