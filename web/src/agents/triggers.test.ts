import { describe, expect, it } from 'vitest'
import { triggerLists, type TriggerSource } from './triggers'

const src = (agent: string, state: Partial<TriggerSource['state']>): TriggerSource<string> => ({
  row: agent, key: 'h1/' + agent, agent, state: { revision: '', schedule: null, wakes: [], ...state },
})

describe('triggerLists', () => {
  const now = Date.parse('2026-12-08T12:00:00Z')

  it('splits schedules from wakes, each soonest first, paused schedules last', () => {
    const { schedules, wakes } = triggerLists([
      src('Navi', { schedule: { kind: 'daily', time: '09:00', zone: 'Europe/Dublin', task: 'brief' }, nextAt: '2026-12-09T09:00:00Z' }),
      src('Paused', { schedule: { kind: 'daily', time: '06:00', zone: 'UTC', paused: true } }),
      src('SRE', { schedule: { kind: 'interval', at: '2026-12-08T10:00:00Z', hours: 6 }, wakes: [{ id: 'w2', at: '2026-12-08T15:00:00Z' }, { id: 'w1', at: '2026-12-08T12:30:00Z', message: 'Check the deploy' }] }),
    ], now)
    expect(schedules.map((s) => [s.agent, s.repeats, s.paused, s.next?.toISOString()])).toEqual([
      ['SRE', 'Every 6 hours', false, '2026-12-08T16:00:00.000Z'],
      ['Navi', 'Daily 09:00 Europe/Dublin', false, '2026-12-09T09:00:00.000Z'],
      ['Paused', 'Daily 06:00 UTC', true, undefined],
    ])
    expect(wakes.map((w) => [w.agent, w.id, w.at.toISOString(), w.message])).toEqual([
      ['SRE', 'w1', '2026-12-08T12:30:00.000Z', 'Check the deploy'],
      ['SRE', 'w2', '2026-12-08T15:00:00.000Z', ''],
    ])
  })

  it('reads the single wake of an older host', () => {
    const { wakes } = triggerLists([src('Older', { wakes: undefined, wakeAt: '2026-12-08T13:00:00Z' })], now)
    expect(wakes.map((w) => [w.agent, w.id, w.at.toISOString()])).toEqual([['Older', '', '2026-12-08T13:00:00.000Z']])
  })

  it('gives nothing for an agent with no triggers', () => {
    expect(triggerLists([src('Idle', {})], now)).toEqual({ schedules: [], wakes: [] })
  })
})
