import { beforeEach, expect, it, vi } from 'vitest'

beforeEach(() => {
  vi.resetModules()
  const store = new Map<string, string>()
  vi.stubGlobal('localStorage', {
    getItem: (k: string) => store.get(k) ?? null,
    setItem: (k: string, v: string) => store.set(k, v),
    removeItem: (k: string) => store.delete(k),
  })
})

const note = (id: string, body = 'Done') => ({
  id, title: 'DevOps', body, steer: id.endsWith('s'), path: '/machines/box/sessions/' + id,
  machine: 'easternkingdoms', at: '2026-12-11T11:48:00Z',
})

it('keeps each note until it is opened, newest first, and survives a reload', async () => {
  const first = await import('./notes')
  first.rememberNote(note('a'))
  first.rememberNote(note('b', 'The batch is merged'))
  expect(JSON.parse(localStorage.getItem('outpost-notes')!).map((n: { id: string }) => n.id)).toEqual(['b', 'a'])
  first.dismissNote('b')
  vi.resetModules()
  const again = await import('./notes')
  expect(JSON.parse(localStorage.getItem('outpost-notes')!).map((n: { id: string }) => n.id)).toEqual(['a'])
  again.clearNotes()
  expect(localStorage.getItem('outpost-notes')).toBe('[]')
})

it('replaces a note that arrives again and drops the oldest past forty', async () => {
  const { rememberNote } = await import('./notes')
  for (let i = 0; i < 41; i++) rememberNote(note(String(i)))
  rememberNote(note('0', 'again'))
  const kept = JSON.parse(localStorage.getItem('outpost-notes')!) as { id: string; body: string }[]
  expect(kept).toHaveLength(40)
  expect(kept[0]).toMatchObject({ id: '0', body: 'again' })
  expect(kept.some((n) => n.id === '1')).toBe(false)
})

it('ignores storage it cannot read', async () => {
  localStorage.setItem('outpost-notes', 'not json')
  const { rememberNote } = await import('./notes')
  rememberNote(note('a'))
  expect(JSON.parse(localStorage.getItem('outpost-notes')!)).toHaveLength(1)
})
