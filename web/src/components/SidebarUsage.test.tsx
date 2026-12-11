import { renderToStaticMarkup } from 'react-dom/server'
import * as Tooltip from '@radix-ui/react-tooltip'
import { beforeEach, expect, it, vi } from 'vitest'
import { type Account, useAccounts } from '../session/usage'
import { SidebarUsage } from './SidebarUsage'

vi.mock('../session/usage', () => ({ useAccounts: vi.fn() }))

const account = (usedPercent: number): Account => ({
  key: 'codex', machines: ['Laptop'], harness: 'codex',
  usage: { fetchedAt: '2026-12-01T10:00:00Z', limits: [{ id: 'weekly', label: 'Weekly', usedPercent }] },
})
const render = (accounts: Account[] | null) => {
  vi.mocked(useAccounts).mockReturnValue(accounts)
  return renderToStaticMarkup(<Tooltip.Provider><SidebarUsage /></Tooltip.Provider>)
}

beforeEach(() => vi.mocked(useAccounts).mockReset())

it('keeps Usage reachable before accounts load and when no usage is available', () => {
  for (const accounts of [null, []]) {
    const html = render(accounts)
    expect(html).toContain('aria-label="Usage"')
    expect(html).toContain('aria-haspopup="dialog"')
    expect(html).not.toContain('usage-warning')
  }
})

it('warns about the tightest limit, including a partner pool, with accessible text', () => {
  expect(render([account(74)])).not.toContain('usage-warning')
  expect(render([account(75)])).toContain('aria-description="Approaching a limit"')
  const google: Account = { ...account(10), key: 'google', harness: 'antigravity' }
  google.usage.limits.push({ id: '3p-weekly', group: 'Partners', label: 'Weekly', usedPercent: 92 })
  const html = render([account(15), google])
  expect(html).toContain('aria-description="Limit nearly exhausted"')
  expect(html).toContain('text-danger')
})
