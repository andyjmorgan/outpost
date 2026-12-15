import { beforeEach, expect, it, vi } from 'vitest'
import { lowestUsageHarness, readHarnessUsage } from './catalog'
import type { HarnessChoice, Limit } from './catalog'

const { call } = vi.hoisted(() => ({ call: vi.fn() }))
vi.mock('./hosts', () => ({ connect: async () => ({ call }) }))

const installed: HarnessChoice[] = [{ id: 'claude' }, { id: 'codex' }]
const HOUR = 3600
const DAY = 24 * HOUR
const FIVE_HOURS = 5 * HOUR
const SEVEN_DAYS = 7 * DAY
const NOW = Date.parse('2026-12-15T12:00:00Z')
const after = (seconds: number) => new Date(NOW + seconds * 1000).toISOString()
const limit = (id: string, usedPercent: number, extra: Partial<Limit> = {}) => ({ id, usedPercent, ...extra })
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

it('prefers expiring capacity with room to spare over lower-used subscriptions resetting later', async () => {
  const grokReset = after(6 * HOUR)
  call.mockResolvedValueOnce({ limits: [
    limit('five_hour', 0, { windowSeconds: FIVE_HOURS, resetsAt: after(FIVE_HOURS) }),
    limit('seven_day', 25, { windowSeconds: SEVEN_DAYS, resetsAt: after(5 * DAY) }),
  ] })
      .mockResolvedValueOnce({ limits: [
        limit('primary', 0, { windowSeconds: FIVE_HOURS, resetsAt: after(FIVE_HOURS) }),
        limit('secondary', 5, { windowSeconds: SEVEN_DAYS, resetsAt: after(6 * DAY) }),
      ] })
      .mockResolvedValueOnce({ plan: 'SuperGrok', limits: [limit('weekly', 60, { windowSeconds: SEVEN_DAYS, resetsAt: grokReset })] })
  expect(await lowestUsageHarness('machine', [...installed, { id: 'grok' }], undefined, NOW)).toEqual({
    id: 'grok', usedPercent: 60, resetsAt: grokReset,
  })
})

it('weights remaining time so 80% used wins with 6h left but loses with 2d left', async () => {
  call.mockResolvedValueOnce({ limits: [limit('seven_day', 25, { windowSeconds: SEVEN_DAYS, resetsAt: after(5 * DAY) })] })
      .mockResolvedValueOnce({ limits: [limit('weekly', 80, { windowSeconds: SEVEN_DAYS, resetsAt: after(6 * HOUR) })] })
  expect(await lowestUsageHarness('machine', [{ id: 'claude' }, { id: 'grok' }], undefined, NOW)).toMatchObject({ id: 'grok', usedPercent: 80 })

  call.mockResolvedValueOnce({ limits: [limit('seven_day', 25, { windowSeconds: SEVEN_DAYS, resetsAt: after(5 * DAY) })] })
      .mockResolvedValueOnce({ limits: [limit('weekly', 80, { windowSeconds: SEVEN_DAYS, resetsAt: after(2 * DAY) })] })
  expect(await lowestUsageHarness('machine', [{ id: 'claude' }, { id: 'grok' }], undefined, NOW)).toMatchObject({ id: 'claude', usedPercent: 25 })
})

it('does not boost windows at or below the 10% remaining reserve, and falls back to raw remaining when all are below it', async () => {
  for (const used of [90, 95]) {
    call.mockResolvedValueOnce({ limits: [limit('seven_day', 40, { windowSeconds: SEVEN_DAYS, resetsAt: after(5 * DAY) })] })
        .mockResolvedValueOnce({ limits: [limit('weekly', used, { windowSeconds: SEVEN_DAYS, resetsAt: after(HOUR) })] })
    expect(await lowestUsageHarness('machine', [{ id: 'claude' }, { id: 'grok' }], undefined, NOW)).toMatchObject({ id: 'claude', usedPercent: 40 })
  }

  call.mockResolvedValueOnce({ limits: [limit('seven_day', 92, { windowSeconds: SEVEN_DAYS, resetsAt: after(5 * DAY) })] })
      .mockResolvedValueOnce({ limits: [limit('weekly', 96, { windowSeconds: SEVEN_DAYS, resetsAt: after(HOUR) })] })
  expect(await lowestUsageHarness('machine', [{ id: 'claude' }, { id: 'grok' }], undefined, NOW)).toMatchObject({ id: 'claude', usedPercent: 92 })
})

it('lets a healthy 5h window pass weekly surplus through, while a hot or exhausted 5h window throttles it', async () => {
  // Healthy 5h window (0% used) does not cap Claude's expiring weekly surplus.
  call.mockResolvedValueOnce({ limits: [
    limit('five_hour', 0, { windowSeconds: FIVE_HOURS, resetsAt: after(FIVE_HOURS) }),
    limit('seven_day', 10, { windowSeconds: SEVEN_DAYS, resetsAt: after(DAY) }),
  ] })
      .mockResolvedValueOnce({ limits: [limit('weekly', 60, { windowSeconds: SEVEN_DAYS, resetsAt: after(12 * HOUR) })] })
  expect(await lowestUsageHarness('machine', [{ id: 'claude' }, { id: 'grok' }], undefined, NOW)).toMatchObject({ id: 'claude', usedPercent: 10 })

  // Hot 5h window (85% used with 4h left) throttles Claude behind Codex.
  call.mockResolvedValueOnce({ limits: [
    limit('five_hour', 85, { windowSeconds: FIVE_HOURS, resetsAt: after(4 * HOUR) }),
    limit('seven_day', 10, { windowSeconds: SEVEN_DAYS, resetsAt: after(DAY) }),
  ] })
      .mockResolvedValueOnce({ limits: [
        limit('primary', 10, { windowSeconds: FIVE_HOURS, resetsAt: after(4 * HOUR) }),
        limit('secondary', 30, { windowSeconds: SEVEN_DAYS, resetsAt: after(5 * DAY) }),
      ] })
  expect(await lowestUsageHarness('machine', installed, undefined, NOW)).toMatchObject({ id: 'codex', usedPercent: 30 })

  // 5h window below 10% reserve drops the subscription to the fallback tier.
  call.mockResolvedValueOnce({ limits: [
    limit('five_hour', 92, { windowSeconds: FIVE_HOURS, resetsAt: after(30 * 60) }),
    limit('seven_day', 10, { windowSeconds: SEVEN_DAYS, resetsAt: after(DAY) }),
  ] })
      .mockResolvedValueOnce({ limits: [limit('primary', 50, { windowSeconds: FIVE_HOURS, resetsAt: after(4 * HOUR) })] })
  expect(await lowestUsageHarness('machine', installed, undefined, NOW)).toMatchObject({ id: 'codex', usedPercent: 50 })

  // 5h window resetting very soon with room to spare does not penalize the weekly score.
  call.mockResolvedValueOnce({ limits: [
    limit('five_hour', 70, { windowSeconds: FIVE_HOURS, resetsAt: after(30 * 60) }),
    limit('seven_day', 20, { windowSeconds: SEVEN_DAYS, resetsAt: after(DAY) }),
  ] })
      .mockResolvedValueOnce({ limits: [limit('secondary', 25, { windowSeconds: SEVEN_DAYS, resetsAt: after(5 * DAY) })] })
  expect(await lowestUsageHarness('machine', installed, undefined, NOW)).toMatchObject({ id: 'claude', usedPercent: 70 })
})

it('treats missing or past reset times as a full window and pairs the tightest window with its own reset time', async () => {
  const past = new Date(NOW - HOUR * 1000).toISOString()
  call.mockResolvedValueOnce({ limits: [limit('five_hour', 42, { windowSeconds: FIVE_HOURS, resetsAt: past })] })
      .mockResolvedValueOnce({ limits: [limit('primary', 30, { windowSeconds: FIVE_HOURS })] })
  expect(await lowestUsageHarness('machine', installed, undefined, NOW)).toEqual({ id: 'codex', usedPercent: 30 })

  // Tie on usedPercent picks the tighter window's reset time (longer window left).
  const shortReset = after(HOUR)
  const weeklyReset = after(5 * DAY)
  call.mockResolvedValueOnce({ limits: [
    limit('five_hour', 50, { windowSeconds: FIVE_HOURS, resetsAt: shortReset }),
    limit('seven_day', 50, { windowSeconds: SEVEN_DAYS, resetsAt: weeklyReset }),
  ] })
  expect(await readHarnessUsage('machine', { id: 'claude' }, NOW)).toEqual({
    id: 'claude', usedPercent: 50, resetsAt: weeklyReset,
  })

  // Gemini pools carry each pool's tightest reset time.
  const poolReset = after(4 * DAY)
  call.mockResolvedValueOnce({ limits: [
    limit('gemini-5h', 10, { group: 'Gemini Models', windowSeconds: FIVE_HOURS, resetsAt: shortReset }),
    limit('gemini-weekly', 30, { group: 'Gemini Models', windowSeconds: SEVEN_DAYS, resetsAt: poolReset }),
  ] })
  expect(await readHarnessUsage('machine', { id: 'antigravity' }, NOW)).toEqual({
    id: 'antigravity',
    usedPercent: 30,
    resetsAt: poolReset,
    pools: [{ name: 'Gemini Models', usedPercent: 30, resetsAt: poolReset }],
  })
})
