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
  /** The server's revision of the setting: a machine refuses one older than it already took. */
  revision?: number
}

export interface McpState extends McpSetting {
  revision: number
  clientId?: string
  /** False on a machine with no Outpost MCP service to fetch the key from. */
  configured: boolean
}

export const settingOf = (p: Preferences): McpSetting => ({
  enabled: p.mcp === true,
  steer: p.mcp === true && p.mcpSteer === true,
  revision: typeof p.mcpRevision === 'number' ? p.mcpRevision : 0,
})

/** The machine's MCP state, or null when its Outpost predates the setting. */
export async function readMcp(conn: HostConnection): Promise<McpState | null> {
  const res = await conn.call<{ mcp?: McpState }>('grants.list')
  return res.mcp ?? null
}

// One application at a time per machine, in the order asked: a later setting is always
// applied after an earlier one, never overtaken by it.
const queue = new Map<string, Promise<unknown>>()

/**
 * Applies the setting to one machine, and answers with what the machine holds (null when its
 * Outpost predates the setting). Turning on always goes to the machine, which fetches the key
 * again and changes nothing when it is the same: so a rotated MCP secret is picked up.
 */
export function applyMcp(hostId: string, conn: HostConnection, want: McpSetting): Promise<McpState | null> {
  const run = async () => {
    const has = await readMcp(conn)
    if (!has) return null
    // Off is always sent, so it is ordered after any change another browser has under way.
    // A machine with no MCP service has nothing to turn on.
    if (want.enabled && !has.configured) return has
    return await conn.call<McpState>('mcp.set', want)
  }
  const next = (queue.get(hostId) ?? Promise.resolve()).catch(() => {}).then(run)
  queue.set(hostId, next)
  void next.finally(() => { if (queue.get(hostId) === next) queue.delete(hostId) }).catch(() => {})
  return next
}
