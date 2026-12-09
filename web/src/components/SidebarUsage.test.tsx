import { renderToStaticMarkup } from 'react-dom/server'
import { beforeEach, expect, it, vi } from 'vitest'
import { type Account, useAccounts } from '../session/usage'
import { SidebarUsage } from './SidebarUsage'

vi.mock('../session/usage', () => ({ useAccounts: vi.fn() }))

const google: Account = {
  key: 'google', machines: ['Laptop'], harness: 'antigravity',
  usage: {
    fetchedAt: '2026-12-01T10:00:00Z',
    limits: [
      { id: '3p-5h', group: 'Partners', label: 'Five hours', usedPercent: 12 },
      { id: 'gemini-weekly', group: 'Gemini Models', label: 'Weekly', usedPercent: 23 },
      { id: '3p-weekly', group: 'Partners', label: 'Weekly', usedPercent: 92 },
      { id: 'gemini-5h', group: 'Gemini Models', label: 'Five hours', usedPercent: 51 },
    ],
  },
}
const codex: Account = { ...google, key: 'codex', harness: 'codex', usage: { ...google.usage, limits: [{ id: 'primary', label: 'Session', usedPercent: 7 }] } }
const render = (accounts: Account[]) => {
  vi.mocked(useAccounts).mockReturnValue(accounts)
  return renderToStaticMarkup(<SidebarUsage />)
}

beforeEach(() => vi.mocked(useAccounts).mockReset())

it('shows labeled bars through two accounts, taking the tightest window in each Google pool', () => {
  expect(render([])).toBe('')
  const html = render([google, codex])
  expect(html.match(/data-testid="usage-card"/g)).toHaveLength(2)
  expect(html.match(/role="meter"/g)).toHaveLength(3)
  expect(html).toMatch(/aria-label="Partners"[^>]+aria-valuenow="92"/)
  expect(html).toMatch(/aria-label="Gemini Models"[^>]+aria-valuenow="51"/)
})

it('keeps the Google and partner rings in their slots when windows are reordered or missing', () => {
  // Three accounts or more are drawn as wheels.
  const others = [codex, { ...codex, key: 'codex-2' }]
  expect(render([google, ...others]).match(/data-ring="[^"]+"/g)?.slice(0, 2)).toEqual(['data-ring="gemini-5h"', 'data-ring="3p-weekly"'])
  const partnerOnly = { ...google, usage: { ...google.usage, limits: google.usage.limits.filter(l => l.group === 'Partners') } }
  expect(render([partnerOnly, ...others])).toMatch(/data-ring="3p-weekly"><circle[^>]+r="8.5"/)
})

it("draws Grok's one weekly window as one bar, and as one outer ring among wheels", () => {
  const grok: Account = { key: 'grok', machines: ['Laptop'], harness: 'grok', usage: { fetchedAt: google.usage.fetchedAt, plan: 'SuperGrok', limits: [{ id: 'weekly', label: 'Weekly', usedPercent: 37, windowSeconds: 604800 }] } }
  const bars = render([codex, grok])
  expect(bars).toContain('aria-label="Grok · Laptop usage"')
  expect(bars.match(/role="meter"/g)).toHaveLength(2)
  expect(bars).toMatch(/aria-label="Weekly"[^>]+aria-valuenow="37"/)
  const wheels = render([codex, { ...codex, key: 'codex-2' }, grok])
  expect(wheels).toMatch(/aria-label="Grok · Laptop usage"[^>]+aria-valuenow="37" aria-valuetext="Weekly 37%"/)
  expect(wheels.match(/data-ring="weekly"/g)).toHaveLength(1)
  expect(wheels).toMatch(/data-ring="weekly"><circle[^>]+r="13.5"/)
})

it('shows four seats directly and reserves the fourth slot for overflow from five onwards', () => {
  const seats = Array.from({ length: 5 }, (_, i) => ({ ...codex, key: String(i), machines: [`Machine ${i}`] }))
  expect(render(seats.slice(0, 4)).match(/data-testid="usage-pair"/g)).toHaveLength(4)
  const html = render(seats)
  expect(html.match(/data-testid="usage-pair"/g)).toHaveLength(3)
  expect(html).toContain('Show all 5 subscriptions')
})
