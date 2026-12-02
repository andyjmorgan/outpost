import { expect, it } from 'vitest'
import { clockTime, pendingWakes, upcomingRuns, scheduleChange, scheduleDraft, type AgentSchedule } from './schedule'

it('leaves untouched schedules under their original grant when the profile is saved', () => {
  for (const saved of [null, { kind: 'daily', time: '02:00', zone: 'Europe/Dublin' }, { kind: 'interval', at: '2020-03-11T00:00:11.123Z', hours: 4 }] as const) {
    expect(scheduleChange(scheduleDraft(saved), saved)).toBeUndefined()
  }
})

it('preserves the exact stored instant on assignment-only edits and treats Off as cancellation', () => {
  const saved: AgentSchedule = { kind: 'interval', at: '2099-10-25T01:30:42.123456+01:00', hours: 3 }
  const draft = { ...scheduleDraft(saved), task: 'Write the report.' }
  expect(scheduleChange(draft, saved)).toEqual({ ...saved, task: draft.task })
  expect(scheduleChange({ ...draft, kind: 'off' }, saved)).toBeNull()
})

it('shows a one-time schedule from an older machine as Off and leaves it alone', () => {
  const legacy = { kind: 'once', at: '2099-10-25T01:30:00Z' } as unknown as AgentSchedule
  const draft = scheduleDraft(legacy)
  expect(draft.kind).toBe('off')
  expect(scheduleChange(draft, legacy)).toBeUndefined()
})

it('lists wakes, and the one wake of an older machine', () => {
  const wakes = [{ id: 'w1', at: '2099-01-01T00:00:00Z', message: 'Check.' }]
  expect(pendingWakes({ schedule: null, revision: '', wakes })).toEqual(wakes)
  expect(pendingWakes({ schedule: null, revision: '', wakeAt: '2099-01-01T00:00:00Z' })).toEqual([{ id: '', at: '2099-01-01T00:00:00Z' }])
  expect(pendingWakes({ schedule: null, revision: '' })).toEqual([])
})

it('accepts typed clock times and rejects invalid or ambiguous text', () => {
  for (const [input, expected] of [['2pm', '14:00'], ['2:15 PM', '14:15'], ['12am', '00:00'], ['1430', '14:30'], ['930', '09:30'], ['9', '09:00']]) {
    expect(clockTime(input)).toBe(expected)
  }
  for (const input of ['', '24:00', '13pm', '2:80', '2:3', '90', 'now']) expect(clockTime(input)).toBeUndefined()
})

it('preserves a running interval on edits and previews the anchored slots after downtime', () => {
  const saved = { kind: 'interval', hours: 6, at: '2026-03-28T22:00:40.123456Z', task: 'Review' } as const
  const now = Date.parse('2026-03-29T04:30:00Z')
  const draft = scheduleDraft(saved)
  expect(scheduleChange(draft, saved, now)).toBeUndefined()
  expect(scheduleChange({ ...draft, hours: '5' }, saved, now)).toEqual({ ...saved, hours: 5 })
  expect(upcomingRuns(saved, now).map(at => at.toISOString())).toEqual([
    '2026-03-29T10:00:40.123Z', '2026-03-29T16:00:40.123Z', '2026-03-29T22:00:40.123Z',
  ])
  expect(() => scheduleChange(draft, null, now)).toThrow('future')
  for (const hours of ['0', '-1', '1.5', '', '1e8']) expect(() => scheduleChange({ ...draft, hours }, saved, now)).toThrow('whole number')
})
