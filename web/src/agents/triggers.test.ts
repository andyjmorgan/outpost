import { describe, expect, it } from 'vitest'
import { triggerLists, when, type TriggerSource } from './triggers'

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

describe('when', () => {
  // A Tuesday morning, by this computer's clock, as the page reads it.
  const now = new Date(2026, 11, 8, 9, 0, 0)
  const at = (day: number, hours: number, minutes: number, seconds = 0) => new Date(2026, 11, day, hours, minutes, seconds)

  it('says due now for what is past or under a minute away', () => {
    expect(when(at(8, 9, 0), now)).toBe('due now')
    expect(when(at(8, 9, 0, 59), now)).toBe('due now')
    expect(when(at(7, 23, 0), now)).toBe('due now')
  })

  it('counts whole minutes for the hour ahead, across midnight too', () => {
    expect(when(at(8, 9, 1), now)).toBe('in 1 minute')
    expect(when(at(8, 9, 25, 30), now)).toBe('in 25 minutes')
    expect(when(at(8, 9, 59, 59), now)).toBe('in 59 minutes')
    expect(when(at(9, 0, 10), at(8, 23, 30))).toBe('in 40 minutes')
  })

  it('names today and tomorrow, in lower case, on a 24-hour clock', () => {
    expect(when(at(8, 10, 0), now)).toBe('today 10:00')
    expect(when(at(8, 23, 59), now)).toBe('today 23:59')
    expect(when(at(9, 0, 0), now)).toBe('tomorrow 00:00')
    expect(when(at(9, 9, 0), now)).toBe('tomorrow 09:00')
    expect(when(at(9, 14, 5), now)).toBe('tomorrow 14:05')
  })

  it('names the weekday for the six days ahead, then the date', () => {
    expect(when(at(10, 0, 0), now)).toBe('Thu 00:00')
    expect(when(at(11, 10, 0), now)).toBe('Fri 10:00')
    expect(when(at(14, 8, 59), now)).toBe('Mon 08:59')
    expect(when(at(14, 9, 0), now)).toBe('14 Dec 09:00')
    expect(when(new Date(2027, 0, 20, 10, 0), now)).toBe('20 Jan 10:00')
  })

  it('reads the clock itself when not given a time', () => {
    expect(when(new Date(Date.now() - 1000))).toBe('due now')
    expect(when(new Date(Date.now() + 10 * 60_000 + 5000))).toBe('in 10 minutes')
  })
})
