// Outpost MCP access (docs/mcp.md). The account has one MCP key, held by the Outpost MCP
// service. Whether it may reach the account's machines, whether it may steer or only read, and
// whether it may start sessions in full access, is a Preferences setting; but the setting itself grants nothing. Each machine trusts the key
// only when a browser it already trusts tells it to (mcp.set), and the machine fetches the key
// from its own MCP service. So this browser applies the setting: on every machine when it
// changes, and on a machine as soon as this browser is trusted there.

import type { McpSetting, McpState } from '@wire/hostWire'
import type { HostConnection } from './connection'
import type { Preferences } from '../preferences'

export type { McpSetting, McpState }

export const settingOf = (p: Preferences): McpSetting => ({
  enabled: p.mcp === true,
  steer: p.mcp === true && p.mcpSteer === true,
  fullAccess: p.mcp === true && p.mcpSteer === true && p.mcpFullAccess === true,
  revision: typeof p.mcpRevision === 'number' ? p.mcpRevision : 0,
})

/** What a machine's status row says of the state it holds, given the account's setting. */
export function describeState(st: McpState, want: McpSetting): { text: string; tone?: 'ok' | 'bad' } {
  if (!st.configured) return { text: 'No MCP service set up', tone: 'bad' }
  if (!st.enabled) return { text: 'Off' }
  if (st.fullAccess) return { text: 'Full access', tone: 'ok' }
  // Full access is allowed, but this machine holds the key without it: its Outpost predates the
  // setting (it leaves fullAccess out, and grants view and steer only), or it has not taken it yet.
  if (want.fullAccess && st.steer) {
    return { text: st.fullAccess === undefined ? 'Read and steer · update Outpost here for full access' : 'Read and steer · full access not taken yet', tone: 'bad' }
  }
  return { text: st.steer ? 'Read and steer' : 'Read only', tone: 'ok' }
}

/** The machine's MCP state, or null when its Outpost predates the setting. */
export async function readMcp(conn: HostConnection): Promise<McpState | null> {
  // An Outpost from before the setting answers without mcp.
  const res: { mcp?: McpState } = await conn.call('grants.list')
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
    return await conn.call('mcp.set', want)
  }
  const next = (queue.get(hostId) ?? Promise.resolve()).catch(() => {}).then(run)
  queue.set(hostId, next)
  void next.finally(() => { if (queue.get(hostId) === next) queue.delete(hostId) }).catch(() => {})
  return next
}
