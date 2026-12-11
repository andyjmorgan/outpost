import { beforeEach, expect, it, vi } from 'vitest'
import type { Item } from '../outpost/sessions'

const item = (text: string): Item => ({ id: 'm', parentItemId: null, ordinal: 9, type: 'assistant_message', status: 'completed', body: { text } })

beforeEach(() => {
  vi.resetModules()
  const store = new Map<string, string>()
  vi.stubGlobal('localStorage', { getItem: (key: string) => store.get(key) ?? null, setItem: (key: string, value: string) => store.set(key, value) })
})

it('keeps account, machine and session reading positions separate', async () => {
  const { readingKey, savePosition, readPosition } = await import('./readingPosition')
  const key = readingKey('alice', 'host', 'chat')
  const position = { anchor: { id: 'm', ordinal: 3, offset: -40 }, following: false, at: 1 }
  savePosition(key, position)
  expect(readPosition(key)).toEqual(position)
  for (const other of [readingKey('bob', 'host', 'chat'), readingKey('alice', 'other', 'chat'), readingKey('alice', 'host', 'other')]) expect(readPosition(other)).toBeUndefined()
})

it('moves the reading anchor backwards without forgetting later content already seen', async () => {
  const { savePosition, readPosition } = await import('./readingPosition')
  const seen = { id: 'm20', ordinal: 20, stamp: 'same', complete: true }
  savePosition('a', { anchor: { id: 'm18', ordinal: 18, offset: -10 }, seen, following: true, at: 1 })
  savePosition('a', { anchor: { id: 'm4', ordinal: 4, offset: -30 }, seen: { ...seen, id: 'm5', ordinal: 5 }, following: false, at: 2 })
  expect(readPosition('a')?.anchor.id).toBe('m4')
  expect(readPosition('a')?.seen).toEqual(seen)
})

it('treats a streamed continuation under the same ID as unseen', async () => {
  const { readingStamp, unseenOrdinal } = await import('./readingPosition')
  const before = item('Starting')
  const seen = { id: before.id, ordinal: 9, stamp: readingStamp(before), complete: true }
  expect(unseenOrdinal([before], seen)).toBe(9.5)
  expect(unseenOrdinal([item('Starting and now finished')], seen)).toBe(9)
  expect(unseenOrdinal([before], { ...seen, complete: false })).toBe(9)
  expect(unseenOrdinal([], seen)).toBe(9.5)
})

it('does not make a fully seen reply partial when rereading its top', async () => {
  const { fartherSeen } = await import('./readingPosition')
  const seen = { id: 'm', ordinal: 1, stamp: 'same', complete: true }
  expect(fartherSeen(seen, { ...seen, complete: false })).toEqual(seen)
  expect(fartherSeen(seen, { ...seen, stamp: 'changed', complete: false })?.complete).toBe(false)
})

it('survives malformed or unavailable storage', async () => {
  const { readPosition, savePosition } = await import('./readingPosition')
  localStorage.setItem('outpost.readingPositions.v1', '{"bad":{"anchor":null}}')
  expect(readPosition('bad')).toBeUndefined()
  vi.stubGlobal('localStorage', { getItem: () => { throw Error('blocked') }, setItem: () => { throw Error('blocked') } })
  const position = { anchor: { id: 'm', ordinal: 1, offset: 0 }, following: false, at: 1 }
  savePosition('memory', position)
  expect(readPosition('memory')).toEqual(position)
})
