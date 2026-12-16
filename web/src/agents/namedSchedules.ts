import type { NamedSchedule, NamedScheduleSpec, NamedSchedulePatch, ScheduleRunsResult } from '@wire/hostWire'
import { connect } from '../outpost/hosts'
export type { NamedSchedule, NamedScheduleSpec, ScheduleRunsResult }
export const scheduleSummary = (s: NamedScheduleSpec) => s.kind === 'interval' ? `Every ${s.hours} hours` : !['daily', 'weekly'].includes(s.kind) ? `Unsupported schedule (${s.kind})` : `${s.kind === 'weekly' ? ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'][s.day ?? 0] : 'Daily'} ${s.time} ${s.zone}`
export const namedScheduleClient = (machine: string, sessionId: string) => ({
  list: async () => (await (await connect(machine)).call('agents.listSchedules', { sessionId })).schedules,
  create: async (spec: NamedScheduleSpec, requestId: string) => (await connect(machine)).call('agents.createSchedule', { sessionId, spec, requestId }),
  update: async (row: NamedSchedule, patch: NamedSchedulePatch, requestId: string) => (await connect(machine)).call('agents.updateSchedule', { sessionId, id: row.id, revision: row.revision, patch, requestId }),
  remove: async (row: NamedSchedule, requestId: string) => { await (await connect(machine)).call('agents.deleteSchedule', { sessionId, id: row.id, revision: row.revision, requestId }) },
  history: async (scheduleId?: string, before?: number): Promise<ScheduleRunsResult> => (await connect(machine)).call('agents.listScheduleRuns', { sessionId, scheduleId, before, limit: 25 }),
  cancelRun: async (id: string, revision: string) => (await connect(machine)).call('agents.cancelScheduleRun', { sessionId, id, revision }),
  conversation: `/agents/${machine}/${sessionId}`,
})
export type NamedScheduleClient = ReturnType<typeof namedScheduleClient>
