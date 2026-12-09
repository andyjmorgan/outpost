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

const withGemini: HarnessChoice[] = [...installed, { id: 'antigravity' }]
const geminiCatalog = [
  { id: 'partner', label: 'Partner', default: true },
  { id: 'gemini-one', label: 'Gemini One' },
  { id: 'gemini-two', label: 'Gemini Two' },
]

it.each([
  ['partner', 'gemini-one'], ['gemini-two', 'gemini-two'],
])('uses only native Gemini windows and picks a native model with %s saved', async (saved, expected) => {
  call.mockResolvedValueOnce({ limits: [limit('five_hour', 50)] })
      .mockResolvedValueOnce({ limits: [limit('primary', 40)] })
      .mockResolvedValueOnce({ limits: [limit('3p-weekly', 100), limit('gemini-weekly', 10), limit('gemini-5h', 0)] })
      .mockResolvedValueOnce({ models: geminiCatalog })
  expect(await lowestUsageHarness('machine', withGemini, saved)).toMatchObject({
    id: 'antigravity', usedPercent: 10, gemini: { suggestedModel: expected },
  })
})

it.each([
  { name: 'missing', limits: [limit('3p-weekly', 0)] },
  { name: 'exhausted', limits: [limit('3p-weekly', 0), limit('gemini-5h', 10), limit('gemini-weekly', 100)] },
])('keeps a measured Codex profile ahead of $name native quota', async ({ limits }) => {
  call.mockResolvedValueOnce({ limits: [limit('primary', 50)] }).mockResolvedValueOnce({ limits })
  expect(await lowestUsageHarness('machine', [{ id: 'codex', profile: 'Work' }, { id: 'antigravity' }]))
    .toMatchObject({ id: 'codex', profile: 'Work' })
  expect(call).toHaveBeenCalledTimes(2)
})

it('tries the next subscription when Gemini only offers partner models', async () => {
  call.mockResolvedValueOnce({ limits: [limit('primary', 50)] })
      .mockResolvedValueOnce({ limits: [limit('gemini-5h', 0)] })
      .mockResolvedValueOnce({ models: [geminiCatalog[0]] })
  expect(await lowestUsageHarness('machine', [{ id: 'codex' }, { id: 'antigravity' }])).toMatchObject({ id: 'codex' })
})

it("measures Grok by its one weekly window, and takes it when it has the most headroom", async () => {
  call.mockResolvedValueOnce({ limits: [limit('five_hour', 50)] })
      .mockResolvedValueOnce({ limits: [limit('primary', 40)] })
      .mockResolvedValueOnce({ plan: 'SuperGrok', limits: [limit('weekly', 12)] })
  expect(await lowestUsageHarness('machine', [...installed, { id: 'grok' }])).toEqual({ id: 'grok', usedPercent: 12 })
  expect(call).toHaveBeenLastCalledWith('usage.read', { harness: 'grok', profile: undefined }, 60000)
  // Nothing else is asked of it: any of its models runs on the plan.
  expect(call).toHaveBeenCalledTimes(3)
})

it('ranks a Grok account with no plan window behind a measured one', async () => {
  call.mockResolvedValueOnce({ limits: [limit('primary', 90)] }).mockResolvedValueOnce({ limits: [], reason: 'unsupported' })
  expect(await lowestUsageHarness('machine', [{ id: 'codex' }, { id: 'grok' }])).toMatchObject({ id: 'codex', usedPercent: 90 })
})
