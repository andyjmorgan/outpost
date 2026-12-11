import { beforeEach, expect, it, vi } from 'vitest'

let store: Map<string, string>
beforeEach(() => {
  vi.resetModules()
  store = new Map<string, string>()
  vi.stubGlobal('localStorage', { getItem: (k: string) => store.get(k) ?? null, setItem: (k: string, v: string) => store.set(k, v) })
})

it('starts at Status and keeps a choice on this device', async () => {
  const { activityLayout, setActivityGroupBy } = await import('./activityLayout')
  expect(activityLayout().groupBy).toBe('status')
  setActivityGroupBy('repo')
  expect(activityLayout().groupBy).toBe('repo')
  expect(store.get('outpost.activityGroupBy')).toBe('repo')
  vi.resetModules()
  expect((await import('./activityLayout')).activityLayout().groupBy).toBe('repo')
})

it('ignores a stored choice it does not know', async () => {
  store.set('outpost.activityGroupBy', 'nonsense')
  expect((await import('./activityLayout')).activityLayout().groupBy).toBe('status')
})

it('keeps only folds that differ from the default', async () => {
  const { activityLayout, setActivityFolded } = await import('./activityLayout')
  setActivityFolded('machine:one', true, false)
  setActivityFolded('complete', false, true)
  expect(activityLayout().folded).toEqual({ 'machine:one': true, complete: false })
  setActivityFolded('machine:one', false, false)
  expect(JSON.parse(store.get('outpost.activityFolded')!)).toEqual({ complete: false })
})

it('survives storage that will not read', async () => {
  vi.stubGlobal('localStorage', { getItem: () => { throw new Error('off') }, setItem: () => { throw new Error('off') } })
  const { activityLayout, setActivityGroupBy } = await import('./activityLayout')
  expect(activityLayout()).toEqual({ groupBy: 'status', folded: {} })
  setActivityGroupBy('machine')
  expect(activityLayout().groupBy).toBe('machine')
})
