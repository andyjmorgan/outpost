import { beforeEach, expect, it, vi } from 'vitest'
import { rowKey } from './rowKey'

beforeEach(() => {
  vi.resetModules()
  const store = new Map<string, string>()
  vi.stubGlobal('localStorage', { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => store.set(k, v) })
})

it('puts higher-ranked rows first and keeps the order otherwise', async () => {
  const { rankFirst } = await import('./sessionMarks')
  expect(rankFirst(['a', 'b', 'c', 'd'], (r) => (r === 'c' || r === 'd' ? 1 : 0))).toEqual(['c', 'd', 'a', 'b'])
  expect(rankFirst(['a', 'b', 'c'], (r) => ({ a: 0, b: 1, c: 2 })[r]!)).toEqual(['c', 'b', 'a'])
  expect(rankFirst(['a', 'b'], () => 0)).toEqual(['a', 'b'])
})

it('stores pins and flags per machine and session, and forgets a session with neither', async () => {
  const { setSessionMark } = await import('./sessionMarks')
  const key = rowKey({ hostId: 'minigpu', session: { id: 'ses_1' } })
  setSessionMark(key, { pinned: true })
  setSessionMark(key, { flagged: true })
  expect(JSON.parse(localStorage.getItem('outpost.sessionMarks')!)).toEqual({ 'minigpu/ses_1': { pinned: true, flagged: true } })
  setSessionMark(key, { pinned: false })
  setSessionMark(key, { flagged: false })
  expect(localStorage.getItem('outpost.sessionMarks')).toBe('{}')
})

it('ignores storage it cannot read', async () => {
  localStorage.setItem('outpost.sessionMarks', 'not json')
  const { setSessionMark } = await import('./sessionMarks')
  setSessionMark(rowKey({ hostId: 'h', session: { id: 's' } }), { flagged: true })
  expect(JSON.parse(localStorage.getItem('outpost.sessionMarks')!)).toEqual({ 'h/s': { flagged: true } })
})
