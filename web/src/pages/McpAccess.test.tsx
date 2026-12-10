import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it, vi } from 'vitest'

const prefs = vi.hoisted(() => ({ mcp: false, mcpSteer: false }))

vi.mock('../preferences', () => ({
  usePreferences: () => ({ defaultMode: 'ask', mcp: prefs.mcp, mcpSteer: prefs.mcpSteer }),
  getPreferences: () => ({ defaultMode: 'ask', mcp: prefs.mcp, mcpSteer: prefs.mcpSteer }),
  freshPreferences: async () => ({ defaultMode: 'ask', mcp: prefs.mcp, mcpSteer: prefs.mcpSteer }),
  savePreferences: async () => ({ defaultMode: 'ask', mcp: prefs.mcp, mcpSteer: prefs.mcpSteer }),
}))

vi.mock('../features', () => ({ useFeature: () => false }))

vi.mock('../outpost/hosts', () => ({
  connect: async () => ({}),
  listRelayHosts: async () => [],
  machineLabel: (h: { name?: string }) => h.name ?? '',
}))

vi.mock('../outpost/keystore', () => ({ pinnedHosts: async () => [] }))

import { McpAccess } from './McpAccess'

it('shows the MCP URL only while Allow MCP is on', () => {
  prefs.mcp = false
  expect(renderToStaticMarkup(<McpAccess />)).not.toContain('https://mcp.agentoutpost.app/mcp')
  prefs.mcp = true
  prefs.mcpSteer = true
  const on = renderToStaticMarkup(<McpAccess />)
  expect(on).toContain('https://mcp.agentoutpost.app/mcp')
  expect(on).toContain('Add this in ChatGPT, Claude or another client, then sign in with this account.')
  expect(on).toContain('aria-label="Copy"')
})
