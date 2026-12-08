import { expect, it } from 'vitest'
import { groupUsage } from './usage'

it('merges the same seat across hosts and plan changes, using the freshest reading', () => {
  const older = { harness: 'codex' as const, hostId: 'a', machine: 'A', usage: { accountKey: 'one', plan: 'Plus', limits: [], fetchedAt: '2026-01-01T10:00:00Z' } }
  const newer = { ...older, hostId: 'b', machine: 'B', usage: { ...older.usage, plan: 'Pro', fetchedAt: '2026-01-01T10:02:00Z' } }
  expect(groupUsage([newer, older])).toMatchObject([{ machines: ['A', 'B'], usage: { plan: 'Pro' } }])
  const another = { ...newer, usage: { ...newer.usage, accountKey: 'two' } }
  expect(groupUsage([older, another])).toHaveLength(2)
  expect(groupUsage([older, newer].map(r => ({ ...r, usage: { ...r.usage, accountKey: undefined } })))).toHaveLength(2)
})

it('keeps unidentified profiles on the same host separate', () => {
  const reading = { harness: 'claude' as const, hostId: 'host-a', machine: 'A', usage: { limits: [], fetchedAt: '2026-01-01T10:00:00Z' } }
  expect(groupUsage([reading, { ...reading, profile: 'Work' }])).toHaveLength(2)
})

it("lists a Grok subscription after the others, with its plan and one weekly window", () => {
  const weekly = { id: 'weekly', label: 'Weekly', usedPercent: 37, windowSeconds: 604800, resetsAt: '2026-01-05T00:00:00Z' }
  const grok = { harness: 'grok' as const, hostId: 'a', machine: 'A', usage: { plan: 'SuperGrok', limits: [weekly], fetchedAt: '2026-01-01T10:00:00Z' } }
  const gemini = { ...grok, harness: 'antigravity' as const, usage: { limits: [], fetchedAt: '2026-01-01T10:00:00Z' } }
  const accounts = groupUsage([grok, gemini])
  expect(accounts.map((a) => a.harness)).toEqual(['antigravity', 'grok'])
  expect(accounts[1]).toMatchObject({ machines: ['A'], usage: { plan: 'SuperGrok', limits: [weekly] } })
})
