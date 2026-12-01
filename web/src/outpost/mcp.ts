// Outpost MCP access (docs/mcp.md). The account has one MCP key, held by the Outpost MCP
// service. Whether it may reach the account's machines, and whether it may steer or only read,
// is a Preferences setting; but the setting itself grants nothing. Each machine trusts the key
// only when a browser it already trusts tells it to (mcp.set), and the machine fetches the key
// from its own MCP service. So this browser applies the setting: on every machine when it
// changes, and on a machine as soon as this browser is trusted there.

import type { HostConnection } from './connection'
import type { Preferences } from '../preferences'

export interface McpSetting {
  enabled: boolean
  steer: boolean
}

export interface McpState extends McpSetting {
  clientId?: string
  /** False on a machine with no Outpost MCP service to fetch the key from. */
  configured: boolean
}

export const settingOf = (p: Preferences): McpSetting => ({ enabled: p.mcp === true, steer: p.mcp === true && p.mcpSteer === true })

/** The machine's MCP state, or null when its Outpost predates the setting. */
export async function readMcp(conn: HostConnection): Promise<McpState | null> {
  const res = await conn.call<{ mcp?: McpState }>('grants.list')
  return res.mcp ?? null
}

/** Applies the setting to one machine when it differs, and answers with what the machine holds. */
export async function applyMcp(conn: HostConnection, want: McpSetting): Promise<McpState | null> {
  const has = await readMcp(conn)
  if (!has) return null
  if (has.enabled === want.enabled && (!want.enabled || has.steer === want.steer)) return has
  // A machine with no MCP service has nothing to turn on.
  if (want.enabled && !has.configured) return has
  return await conn.call<McpState>('mcp.set', want)
}
