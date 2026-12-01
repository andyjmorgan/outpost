import { expect, it } from 'vitest'
import { scheduleChange, scheduleDraft, type AgentSchedule } from './ScheduleFields'

it('leaves untouched schedules under their original grant when the profile is saved', () => {
  for (const saved of [null, { kind: 'daily', time: '02:00', zone: 'Europe/Dublin' }, { kind: 'once', at: '2020-03-11T00:00:11.123Z' }] as const) {
    expect(scheduleChange(scheduleDraft(saved), saved)).toBeUndefined()
  }
})

it('preserves the exact stored instant on assignment-only edits and treats Off as cancellation', () => {
  const saved: AgentSchedule = { kind: 'once', at: '2099-10-25T01:30:42.123456+01:00' }
  const draft = { ...scheduleDraft(saved), task: 'Write the report.' }
  expect(scheduleChange(draft, saved)).toEqual({ ...saved, task: draft.task })
  expect(scheduleChange({ ...draft, kind: 'off' }, saved)).toBeNull()
})
