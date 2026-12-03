import { beforeEach, expect, it, vi } from 'vitest'
import { lowestUsageHarness } from './catalog'
import type { HarnessChoice } from './catalog'

const { call } = vi.hoisted(() => ({ call: vi.fn() }))
vi.mock('./hosts', () => ({ connect: async () => ({ call }) }))

const installed: HarnessChoice[] = [{ id: 'claude' }, { id: 'codex' }]
const limit = (id: string, usedPercent: number) => ({ id, usedPercent })
beforeEach(() => { call.mockReset() })

it('compares the fullest subscription window, excluding model and extra-spend limits', async () => {
  call.mockResolvedValueOnce({ limits: [limit('five_hour', 20), limit('seven_day', 50), limit('monthly_spend', 99), limit('seven_day_opus', 100), limit('seven_day_fable', 95)] })
      .mockResolvedValueOnce({ limits: [limit('primary', 5), limit('secondary', 60)] })
  expect(await lowestUsageHarness('machine', installed)).toEqual({ id: 'claude', usedPercent: 50, fableUsedPercent: 95 })
})

it('prefers a known percentage, including zero, when a probe fails', async () => {
  call.mockRejectedValueOnce(new Error('offline')).mockResolvedValueOnce({ limits: [limit('primary', 0)] })
  expect(await lowestUsageHarness('machine', installed)).toEqual({ id: 'codex', usedPercent: 0 })
})

it('breaks ties in installed order, including when neither agent reports a limit', async () => {
  call.mockResolvedValueOnce({ limits: [limit('five_hour', 30)] }).mockResolvedValueOnce({ limits: [limit('primary', 30)] })
  expect(await lowestUsageHarness('machine', installed)).toEqual({ id: 'claude', usedPercent: 30 })
  call.mockResolvedValue({ limits: [] })
  expect(await lowestUsageHarness('machine', installed)).toEqual({ id: 'claude' })
})

it('reads the quota for a single agent', async () => {
  call.mockResolvedValueOnce({ limits: [limit('primary', 100)] })
  expect(await lowestUsageHarness('machine', [{ id: 'codex' }])).toEqual({ id: 'codex', usedPercent: 100 })
  expect(call).toHaveBeenCalledTimes(1)
})

it('skips probes when there are no installed agents', async () => {
  expect(await lowestUsageHarness('machine', [])).toBeUndefined()
  expect(call).not.toHaveBeenCalled()
})

it('returns the exact profile with the most headroom on one harness', async () => {
  call.mockResolvedValueOnce({ limits: [limit('primary', 80)] }).mockResolvedValueOnce({ limits: [limit('primary', 15)] })
  expect(await lowestUsageHarness('machine', [{ id: 'codex' }, { id: 'codex', profile: 'Work' }])).toMatchObject({ id: 'codex', profile: 'Work', usedPercent: 15 })
  expect(call).toHaveBeenLastCalledWith('usage.read', { harness: 'codex', profile: 'Work' }, 60000)
})
