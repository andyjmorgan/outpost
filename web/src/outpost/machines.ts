// Which of the account's machines each machine trusts (AGENTS.md "MCP service").
// The server lists the machines, their keys and their levels, and is not trusted to: a machine
// that believed the list would let in any key the server chose to add. So a machine honours
// another only when a browser it trusts has vouched for it (machines.set), by the key that
// browser pinned itself, and then only as far as the server's list agrees.
//
// This browser does the vouching, by the same rule as for Outpost MCP (mcp.ts). What the server
// says is only ever enough to take access away. Vouching for a machine, for a higher level or
// for a different key takes a person having said so in this browser (confirmedMachines).

import type { MachineLevel, TrustedMachine } from '@wire/hostWire'
import { accountSubject } from '../auth'
import type { HostConnection } from './connection'

export type { MachineLevel, TrustedMachine }

/** The levels there are. Terminal was a third, above steer; steer now holds all it did. */
export type Level = 'view' | 'steer'
const LEVELS: readonly Level[] = ['view', 'steer']

/**
 * Nothing, then view, then steer. Terminal, from a machine, a record or a server from when it
 * was a level, counts as steer; anything else as nothing.
 */
export const levelRank = (l: MachineLevel | null | undefined): number => (l === 'view' ? 1 : l === 'steer' || l === 'terminal' ? 2 : 0)

/** A level as it is said now: terminal is steer. Only view and steer are ever sent anywhere. */
export const levelOf = (l: MachineLevel | null | undefined): Level => LEVELS[Math.max(levelRank(l), 1) - 1]

/** A machine this browser could vouch for: at the level the account gives it, by the key pinned here. */
export interface Vouched {
  deviceId: string
  level: Level
  /** Hex: the key this browser pinned for it. Never one read from the server's list. */
  key: string
}

/** What a person chose in this browser, by machine: the level, and the key it was chosen for. */
export type Confirmed = Record<string, { level: Level; key: string }>

const same = (a: string, b: string) => a.toLowerCase() === b.toLowerCase()

/**
 * The machines one machine, self, could be told about: every other machine on the account that
 * this browser has pinned, at the account's level for it. unpinned are the other listed ones,
 * which this browser cannot vouch for, with their levels.
 */
export function others(
  self: string,
  listed: readonly { hostId: string; level?: MachineLevel }[],
  pins: readonly { hostId: string; hostKey: string }[],
): { want: Vouched[]; unpinned: Map<string, Level> } {
  const want: Vouched[] = []
  const unpinned = new Map<string, Level>()
  for (const h of listed) {
    if (h.hostId === self) continue
    const level = levelOf(h.level)
    const pin = pins.find((p) => p.hostId === h.hostId)
    if (pin?.hostKey) want.push({ deviceId: h.hostId, level, key: pin.hostKey })
    else unpinned.set(h.hostId, level)
  }
  return { want, unpinned }
}

/**
 * What to tell a machine, given what it holds (has), without anyone having asked just now.
 *
 * - A machine it holds, by the key pinned here, stays, lowered to the account's level. It is
 *   never raised: a level it holds may have been lowered from another browser since.
 * - One it does not hold by that key (not at all, or by a key that has changed) goes only as a
 *   person chose in this browser, for this key (confirmed), no higher than the account's level.
 *   Otherwise it is left out, which drops a key that changed.
 * - One the account no longer lists is dropped. One listed that this browser has not pinned is
 *   left as the machine holds it, lowered to the account's level.
 *
 * said are the machines a person has just chosen a level for here: those go as wanted.
 *
 * send is the whole list for machines.set, and changed whether it differs from has. waiting are
 * the machines that would be given more than this sends: they wait for a person to say so.
 */
export function settle(
  want: readonly Vouched[],
  has: readonly TrustedMachine[],
  confirmed: Confirmed,
  said: ReadonlySet<string> = new Set(),
  unpinned: ReadonlyMap<string, MachineLevel> = new Map(),
): { send: TrustedMachine[]; changed: boolean; waiting: Vouched[] } {
  const send: TrustedMachine[] = []
  const waiting: Vouched[] = []
  const held = new Map(has.map((m) => [m.deviceId, m]))
  for (const w of want) {
    const h = held.get(w.deviceId)
    const c = confirmed[w.deviceId]
    const to = levelRank(w.level)
    const from = h && same(h.noisePub, w.key) ? levelRank(h.level) : c && same(c.key, w.key) ? levelRank(c.level) : 0
    const level = said.has(w.deviceId) ? to : Math.min(to, from)
    if (level > 0) send.push({ deviceId: w.deviceId, noisePub: w.key.toLowerCase(), level: LEVELS[level - 1] })
    if (level < to) waiting.push(w)
  }
  for (const [deviceId, level] of unpinned) {
    const h = held.get(deviceId)
    if (h) send.push({ deviceId, noisePub: h.noisePub, level: LEVELS[Math.min(levelRank(h.level), levelRank(level)) - 1] })
  }
  // A machine that still says terminal holds what is sent as steer: that alone is no change.
  const line = (list: readonly TrustedMachine[]) => list.map((m) => `${m.deviceId} ${m.noisePub.toLowerCase()} ${levelRank(m.level)}`).sort().join('\n')
  return { send, changed: line(send) !== line(has), waiting }
}

const CONFIRMED = 'outpost-machines-confirmed:'

/**
 * What a person chose for this account's machines in this browser. Kept in this browser only:
 * nothing the server returns can set it.
 */
export function confirmedMachines(): Confirmed {
  const out: Confirmed = {}
  try {
    const sub = accountSubject()
    const kept: unknown = sub ? JSON.parse(localStorage.getItem(CONFIRMED + sub) ?? '{}') : {}
    if (!kept || typeof kept !== 'object') return out
    for (const [id, v] of Object.entries(kept as Record<string, { level?: unknown; key?: unknown }>)) {
      if (v && typeof v.key === 'string' && /^[0-9a-f]{64}$/i.test(v.key) && levelRank(v.level as MachineLevel)) out[id] = { level: levelOf(v.level as MachineLevel), key: v.key }
    }
  } catch {
    // Unreadable is the same as never chosen.
  }
  return out
}

/** Records what a person has just chosen here. Only ever called from their own click. */
export function confirmMachines(chosen: readonly Vouched[]) {
  try {
    const sub = accountSubject()
    if (!sub || !chosen.length) return
    const next = confirmedMachines()
    for (const m of chosen) next[m.deviceId] = { level: m.level, key: m.key }
    localStorage.setItem(CONFIRMED + sub, JSON.stringify(next))
  } catch {
    // No storage here: each machine is confirmed each time.
  }
}

/** The machines a machine trusts, or null when its Outpost is from before it kept its own list. */
async function readMachines(conn: HostConnection): Promise<TrustedMachine[] | null> {
  return (await conn.call('grants.list')).machines ?? null
}

// One application at a time per machine, in the order asked: each is worked out from what the
// one before it left.
const queue = new Map<string, Promise<unknown>>()

/**
 * Tells one machine which machines to trust, worked out by plan from what it holds, and answers
 * what it holds afterwards (null when its Outpost is from before this). Nothing is sent when
 * nothing would change.
 */
export function applyMachines(hostId: string, conn: HostConnection, plan: (has: TrustedMachine[]) => { send: TrustedMachine[]; changed: boolean }): Promise<TrustedMachine[] | null> {
  const run = async () => {
    const has = await readMachines(conn)
    if (!has) return null
    const { send, changed } = plan(has)
    return changed ? (await conn.call('machines.set', { machines: send })).machines : has
  }
  const next = (queue.get(hostId) ?? Promise.resolve()).catch(() => {}).then(run)
  queue.set(hostId, next)
  void next.finally(() => { if (queue.get(hostId) === next) queue.delete(hostId) }).catch(() => {})
  return next
}
