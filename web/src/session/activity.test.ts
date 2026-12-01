import { describe, expect, it } from 'vitest'
import { orderRows, type ActivityRow } from './activity'

const row = (id: string, status: string, updatedAt: string) =>
  ({ hostId: 'h', machine: 'm', title: id, folder: '~', session: { id, status, updatedAt } }) as unknown as ActivityRow
const ids = (rows: ActivityRow[]) => rows.map((r) => r.session.id)

describe('orderRows', () => {
  it('keeps active sessions where they landed as they move', () => {
    const pins = new Map<string, number>()
    expect(ids(orderRows([row('a', 'running', '1'), row('b', 'running', '2'), row('c', 'idle', '3')], pins))).toEqual(['b', 'a', 'c'])
    // a moves and flips to waiting: nothing reorders.
    expect(ids(orderRows([row('a', 'waiting', '9'), row('b', 'running', '2'), row('c', 'idle', '3')], pins))).toEqual(['b', 'a', 'c'])
  })

  it('lands a newly active session on top, then holds it', () => {
    const pins = new Map<string, number>()
    orderRows([row('a', 'running', '1'), row('b', 'running', '2'), row('c', 'idle', '3')], pins)
    expect(ids(orderRows([row('a', 'running', '5'), row('b', 'running', '6'), row('c', 'running', '4')], pins))).toEqual(['c', 'b', 'a'])
    expect(ids(orderRows([row('a', 'running', '9'), row('b', 'running', '6'), row('c', 'running', '4')], pins))).toEqual(['c', 'b', 'a'])
  })

  it('sends a session that stops back among the rest', () => {
    const pins = new Map<string, number>()
    orderRows([row('a', 'running', '1'), row('b', 'running', '2')], pins)
    expect(ids(orderRows([row('a', 'running', '1'), row('b', 'idle', '3'), row('c', 'failed', '0')], pins))).toEqual(['a', 'c', 'b'])
  })
})
