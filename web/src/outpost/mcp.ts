// Outpost MCP access (AGENTS.md "MCP service"). The account has one MCP key, held by the Outpost MCP
// service. Whether it may reach the account's machines, and whether it may steer or only read, is
// a Preferences setting; but the setting itself grants nothing. Each machine trusts the key
// only when a browser it already trusts tells it to (mcp.set), and the machine fetches the key
// from its own MCP service. So this browser applies the setting: on every machine when it
// changes, and on a machine as soon as this browser is trusted there.
//
// The setting is read from the server, which is not trusted to say what a machine should grant.
// So what the server says is only ever enough to take access away. Giving a machine more than
// it holds takes a person having said so in this browser (confirmedMcp).

import type { McpSetting, McpState } from '@wire/hostWire'
import { accountSubject } from '../auth'
import type { HostConnection } from './connection'
import type { Preferences } from '../preferences'

export type { McpSetting, McpState }

/** How far the MCP key reaches: off, reading, or steering too. */
export type McpLevel = Pick<McpSetting, 'enabled' | 'steer'>

export const settingOf = (p: Preferences): McpSetting => {
  const steer = p.mcp === true && p.mcpSteer === true
  return {
    enabled: p.mcp === true,
    steer,
    // Steering includes starting sessions in full access. A machine from when that was a
    // setting of its own grants it on this field.
    fullAccess: steer,
    revision: typeof p.mcpRevision === 'number' ? p.mcpRevision : 0,
  }
}

/** Off, then reading, then steering: each holds everything the one before it does. */
export const rank = (l: McpLevel | null | undefined): 0 | 1 | 2 => (!l?.enabled ? 0 : l.steer ? 2 : 1)

/**
 * What to do with a machine without anyone having asked just now, given the account's setting,
 * what the machine holds and the level a person confirmed in this browser. Taking access away
 * is always applied. Giving more is applied only up to what was confirmed here; past that it
 * waits for someone to confirm it.
 */
export function decide(want: McpLevel, has: McpLevel, confirmed: McpLevel | null): 'apply' | 'skip' | 'confirm' {
  const to = rank(want)
  const from = rank(has)
  if (to < from) return 'apply'
  if (to === from) return 'skip'
  return to <= rank(confirmed) ? 'apply' : 'confirm'
}

const CONFIRMED = 'outpost-mcp-confirmed:'

/**
 * The level a person chose for this account in this browser, or null when they never did. Kept
 * in this browser only: nothing the server returns can set it.
 */
export function confirmedMcp(): McpLevel | null {
  try {
    const sub = accountSubject()
    const kept = sub ? JSON.parse(localStorage.getItem(CONFIRMED + sub) ?? 'null') : null
    return kept && typeof kept === 'object' ? { enabled: kept.enabled === true, steer: kept.enabled === true && kept.steer === true } : null
  } catch {
    return null
  }
}

/** Records the level a person has just chosen here. Only ever called from their own click. */
export function confirmMcp(level: McpLevel) {
  try {
    const sub = accountSubject()
    if (sub) localStorage.setItem(CONFIRMED + sub, JSON.stringify({ enabled: level.enabled, steer: level.enabled && level.steer }))
  } catch {
    // No storage here: a wider setting is confirmed each time.
  }
}

/**
 * What a machine's status row says of the state it holds. One that holds more than want, the
 * account's setting, is flagged: it was told to give access up and has not.
 */
export function describeState(st: McpState, want?: McpLevel): { text: string; tone?: 'ok' | 'bad' } {
  if (want && rank(st) > rank(want)) return { text: st.steer ? 'Still read and steer' : 'Still read only', tone: 'bad' }
  if (!st.configured) return { text: 'No MCP service set up', tone: 'bad' }
  if (!st.enabled) return { text: 'Off' }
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
 *
 * when, given what the machine holds, says whether to send it at all: for an application nobody
 * asked for just now. Left out, it is sent: a person changed the setting here.
 */
export function applyMcp(hostId: string, conn: HostConnection, want: McpSetting, when?: (has: McpState) => boolean): Promise<McpState | null> {
  const run = async () => {
    const has = await readMcp(conn)
    if (!has) return null
    // A newer off is sent to a machine that is off too: one that is still turning it on for
    // another browser says off until it has, and this is ordered after that.
    const offAgain = !want.enabled && !has.enabled && (has.revision ?? 0) < (want.revision ?? 0)
    if (when && !when(has) && !offAgain) return has
    // A machine with no MCP service has nothing to turn on.
    if (want.enabled && !has.configured) return has
    // A machine drops a setting older than the last it took. One that takes access away is
    // never older: the server's count may be stale, or made to look it.
    const revision = rank(want) < rank(has) ? Math.max(want.revision ?? 0, has.revision ?? 0) : want.revision
    return await conn.call('mcp.set', { ...want, revision })
  }
  const next = (queue.get(hostId) ?? Promise.resolve()).catch(() => {}).then(run)
  queue.set(hostId, next)
  void next.finally(() => { if (queue.get(hostId) === next) queue.delete(hostId) }).catch(() => {})
  return next
}
