// The machines on your account, and the one connection this browser keeps to each.
//
// There is no pairing step. The server lists your machines and the key each one announced; this
// browser pins that key the first time it connects and refuses a different one afterwards. The
// machine trusts this browser when it is shown your identity token for this browser's key.

import type { Harness, HostHelloParams, HostInfoResult } from '@wire/hostWire'
import { useSyncExternalStore } from 'react'
import { toast } from 'sonner'
import { api, identityToken, IdentityError } from '../auth'
import { ChannelClosed, HostConnection, RpcError, unhex, type Wire } from './connection'
import { localHostKey } from '../desktop'
import { loadIdentity, pinHost, pinnedHosts, unpinHost, type Identity, type PinnedHost } from './keystore'
import { applyMachines, confirmedMachines, levelOf, others, settle } from './machines'
import { checkRelay, relayWire } from './relay'
import { applyMcp, confirmedMcp, decide, rank, settingOf } from './mcp'
import { applyTidy, tidyOf } from './tidy'
import { freshPreferences } from '../preferences'

export interface RelayHost {
  hostId: string
  online: boolean
  name?: string
  /** What the owner renamed it to; wins over every other name. */
  displayName?: string
  hostKey?: string
  connectedAt?: string
  enrolledAt?: string
  os?: string
  arch?: string
  agentVersion?: string
  /** What this machine's agents may do to your other machines. Terminal, from an older server, is steer. */
  level?: MachineLevel
  /** Where the level stands: no proven key yet, an agent too old to prove one, a key that changed, or in effect. */
  access?: 'waiting' | 'update' | 'changed' | 'applied'
}

export type MachineLevel = 'view' | 'steer' | 'terminal'

/**
 * host.info as this browser reads it. host is there for a key with view, which a browser's key
 * has; a machine from before a field was added leaves it out.
 */
export type HostInfo = Omit<HostInfoResult, 'host'> & { host: Partial<HostHelloParams> }

export function supportsGemini(host?: HostInfo['host']): boolean {
  const cli = host?.antigravity
  return !!cli?.version && !!cli.permissionModes?.length
}

/** Grok sessions can start here. A Grok CLI too old to drive is reported with no permission modes. */
export function supportsGrok(host?: HostInfo['host']): boolean {
  const cli = host?.grok
  return !!cli?.version && !!cli.permissionModes?.length
}

/** Every harness a machine may report, in the order they are listed. */
export const HARNESSES = ['claude', 'codex', 'antigravity', 'grok', 'opencode', 'pi'] as const satisfies readonly Harness[]
// Every harness in the contract is listed: one added to wire/host.openrpc.json fails the build
// until it is added above, which offers it everywhere this list is read (the default agent too).
const listsEvery: Exclude<Harness, (typeof HARNESSES)[number]> extends never ? true : never = true
void listsEvery

/** The harnesses offered for new work. Grok, OpenCode and Pi each require their server switch. */
export function offeredHarnesses(grok: boolean, openCode: boolean, pi: boolean): Harness[] {
  return HARNESSES.filter((h) => (grok || h !== 'grok') && (openCode || h !== 'opencode') && (pi || h !== 'pi'))
}

/**
 * What to call a machine: the owner's rename, then the machine's own hostname, then the name it
 * enrolled with.
 */
export function machineLabel(relay: Pick<RelayHost, 'displayName' | 'name'> | undefined, hostname?: string): string {
  return relay?.displayName || hostname || relay?.name || 'Unnamed machine'
}

/** Renames a machine for this account. An empty name goes back to the machine's own. */
export async function renameMachine(hostId: string, displayName: string): Promise<void> {
  const res = await api(`/api/v1/devices/${encodeURIComponent(hostId)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ displayName }),
  })
  if (!res.ok) throw new Error(res.status === 400 ? 'A name is at most 64 characters.' : `the server answered ${res.status}`)
}

/** Sets what a machine's agents may do to your other machines. */
export async function setMachineLevel(hostId: string, level: MachineLevel): Promise<void> {
  const res = await api(`/api/v1/devices/${encodeURIComponent(hostId)}/level`, {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    // Steer holds what terminal did: terminal is never sent.
    body: JSON.stringify({ level: levelOf(level) }),
  })
  if (!res.ok) throw new Error(`the server answered ${res.status}`)
}

/**
 * Removes a machine from this account: the server forgets it and disconnects it, and this
 * browser drops its connection and forgets the key it pinned.
 */
export async function removeMachine(hostId: string): Promise<void> {
  // Before asking: the server drops the machine's socket while it answers, and nothing may try
  // to reconnect, or say it could not, from then on.
  removed.set(hostId, Infinity)
  try {
    const res = await api(`/api/v1/devices/${encodeURIComponent(hostId)}`, { method: 'DELETE' })
    if (!res.ok && res.status !== 404) throw new Error(`the server answered ${res.status}`)
    removed.set(hostId, Date.now())
  } catch (e) {
    removed.delete(hostId)
    throw e
  }
  const pending = open.get(hostId)
  open.delete(hostId)
  clearTimeout(recovering.get(hostId)?.timer)
  recovering.delete(hostId)
  clearGaveUp(hostId)
  unwatch(hostId)
  names.delete(hostId)
  toast.dismiss('connection-' + hostId)
  // Closed by this page, so nothing tries to reconnect.
  pending?.then((c) => c.close(), () => {})
  await unpinHost(hostId)
}

/**
 * Machines removed from this browser, and when the server confirmed it (Infinity while it is
 * being asked): never reconnected to, unless a listing asked for afterwards has them again.
 */
const removed = new Map<string, number>()

let listing: Promise<RelayHost[]> | undefined

// Page refreshes and simultaneous socket drops can all ask the same question at once.
export function listRelayHosts(): Promise<RelayHost[]> {
  listing ??= readRelayHosts()
    .catch((e) => {
      if (e instanceof TypeError || e?.name === 'TimeoutError' || e?.name === 'AbortError') relayDisconnected()
      throw e
    })
    .finally(() => { listing = undefined })
  return listing
}

async function readRelayHosts(): Promise<RelayHost[]> {
  const asked = Date.now()
  const res = await api('/api/v1/hosts', { cache: 'no-store', signal: AbortSignal.timeout(6000) })
  if (!res.ok) {
    if (res.status >= 500) relayDisconnected()
    else relayReconnected()
    if (res.status === 401) throw new ChannelClosed('signed_out')
    throw new Error(`the server answered ${res.status}`)
  }
  const { hosts } = (await res.json()) as { hosts: RelayHost[] }
  // A removed machine enrolled again comes back with the same id: reach it again. Only a
  // listing asked for after the removal can say so.
  for (const h of hosts) if ((removed.get(h.hostId) ?? Infinity) < asked) removed.delete(h.hostId)
  const visible = hosts.filter((h) => !removed.has(h.hostId))
  // A machine removed on another device is no longer listed: drop its badge and stop watching.
  for (const hostId of [...gaveUp]) {
    if (!visible.some((h) => h.hostId === hostId)) {
      unwatch(hostId)
      clearGaveUp(hostId)
    }
  }
  relayReconnected(visible)
  // One asked for before the removal still lists it: leave it out.
  return visible
}

const open = new Map<string, Promise<HostConnection>>()

const connectionToastClasses = {
  content: 'min-w-0 flex-1 flex-row! items-center justify-between gap-3!',
  title: 'truncate',
  description: 'shrink-0 whitespace-nowrap text-xs tabular-nums',
  actionButton: 'shrink-0',
}

async function dial(hostId: string): Promise<HostConnection> {
  const [identity, pinned, relay] = await Promise.all([loadIdentity(), pinnedHosts(), listRelayHosts()])
  const known = pinned.find((h) => h.hostId === hostId)
  const listed = relay.find((h) => h.hostId === hostId)
  if (!listed) throw new ChannelClosed('not_yours')
  names.set(hostId, listed.displayName || listed.name || known?.name || '')
  const recovery = recovering.get(hostId)
  if (recovery && !recovery.quiet && !relayPoll && (!recovery.afterRelay || recovery.attempt > 1)) {
    recovery.afterRelay = false
    toast.loading(`Reconnecting to ${names.get(hostId) || 'your machine'}…`, {
      id: 'connection-' + hostId,
      classNames: connectionToastClasses,
      description: recovery.attempt > 1 ? `Try ${recovery.attempt} of ${ATTEMPTS}` : undefined,
      duration: Infinity, action: undefined,
    })
  }
  // One path to a machine at a time, so nothing arrives twice. In the desktop app, the agent on
  // this computer is reached through the app itself; the relay is for when that cannot be (the
  // agent is not running, or is one from before it listened there), and for every other machine.
  const localKey = await localHostKey(hostId)
  if (localKey) {
    try {
      return await openChannel(hostId, localKey, identity, known, listed.name, () => Promise.resolve({ local: true }), { relay, pinned })
    } catch (e) {
      // Only a socket that never opened, or never answered, falls back. A refusal from the
      // agent is its answer, and the relay would only carry the same one.
      if (!(e instanceof ChannelClosed) || (e.reason !== 'host_offline' && e.reason !== 'timeout')) throw e
    }
  }
  if (!listed.online || !listed.hostKey) throw new ChannelClosed('host_offline')
  // Through the relay: a channel of the socket this browser shares between its machines.
  return openChannel(hostId, listed.hostKey, identity, known, listed.name, async () => ({ wire: await relayWire(hostId) }), { relay, pinned })
}

/**
 * Opens this browser's channel to a machine along one path: as a key the machine knows, or,
 * failing that, by introducing the key with the owner's identity token.
 */
async function openChannel(
  hostId: string,
  hostKeyHex: string,
  identity: Identity,
  known: PinnedHost | undefined,
  name: string | undefined,
  path: () => Promise<{ local: true } | { wire: Wire }>,
  account: { relay: RelayHost[]; pinned: PinnedHost[] },
): Promise<HostConnection> {
  // The key was pinned on first contact. A different one now is either a reinstalled agent or
  // something pretending to be this machine; either way a person decides, not this code.
  if (known && known.hostKey !== hostKeyHex) throw new ChannelClosed('host_key_changed')
  const hostKey = unhex(hostKeyHex)

  if (known) {
    try {
      const conn = await HostConnection.open({ hostId, hostKey, identity, pattern: 'KK', ...(await path()) })
      settleMcp(hostId, conn, false)
      settleMachines(hostId, conn, account)
      settleTidy(conn)
      return conn
    } catch (e) {
      // The machine no longer has this browser's key (it was forgotten there): introduce it again.
      if (!(e instanceof ChannelClosed) || e.reason !== 'unknown_client') throw e
    }
  }
  const token = await identityToken()
  const conn = await HostConnection.open({ hostId, hostKey, identity, pattern: 'IK', ...(await path()) })
  try {
    await conn.call('auth.token', { idToken: token })
  } catch (e) {
    conn.close()
    throw e instanceof RpcError ? new ChannelClosed('not_trusted') : e
  }
  await pinHost({ hostId, hostKey: hostKeyHex, name: name || known?.name || '', pairedAt: known?.pairedAt ?? new Date().toISOString() })
  settleMcp(hostId, conn, true)
  settleMachines(hostId, conn, account)
  settleTidy(conn)
  return conn
}

/**
 * After every connection, along either path, the machine is held to the account's MCP setting,
 * with nothing waiting on it. A machine that holds more than the setting is narrowed to it: it
 * was offline when MCP was turned down or off. A machine this browser was only just trusted on
 * (a newly enrolled one, say) also takes a wider setting, when a person chose that level in this
 * browser. What the server says the setting is never widens a machine by itself.
 */
function settleMcp(hostId: string, conn: HostConnection, trusted: boolean) {
  void (async () => {
    const p = await freshPreferences()
    if (!p) return // only once the setting has been read
    const want = settingOf(p)
    await applyMcp(hostId, conn, want, (has) => (trusted ? decide(want, has, confirmedMcp()) === 'apply' : rank(want) < rank(has)))
  })().catch(() => {})
}

/**
 * After every connection, along either path, the machine is likewise held to the machines this
 * browser vouches for (machines.ts): a level is lowered, a machine that left the account or
 * whose key changed is dropped, and one it does not hold is added only as a person chose in
 * this browser. What the server lists never gives a machine anything by itself.
 */
function settleMachines(hostId: string, conn: HostConnection, account: { relay: RelayHost[]; pinned: PinnedHost[] }) {
  const { want, unpinned } = others(hostId, account.relay, account.pinned)
  void applyMachines(hostId, conn, (has) => settle(want, has, confirmedMachines(), undefined, unpinned)).catch(() => {})
}

/**
 * After every connection the machine also takes the account's session retention (tidy.ts), with
 * nothing waiting on it. A machine ignores a revision older than the one it holds.
 */
function settleTidy(conn: HostConnection) {
  void (async () => {
    const p = await freshPreferences()
    const want = p && tidyOf(p)
    if (want) await applyTidy(conn, want)
  })().catch(() => {})
}

/** The relay closed this path and the machine is still online: connect again, and say nothing. */
export const MOVED = 'relay_moved'

// Reasons that trying again cannot fix: a person has to do something.
export const FINAL = new Set(['browser_key_changed', 'clock_skew', 'no_identity_token', 'not_yours', 'not_trusted', 'host_key_changed', 'host_key_mismatch', 'handshake_failed', 'approval_required', 'signed_out'])

const names = new Map<string, string>()
// quiet: the relay said the machine is still online and only this path closed (relay_moved).
// Nothing is shown unless the first tries fail; quietTries counts them.
const recovering = new Map<string, { attempt: number; running: boolean; afterRelay: boolean; quiet: boolean; quietTries: number; timer?: ReturnType<typeof setTimeout> }>()
// A moved path is back within one round trip. A try can still land on the server that is
// restarting (it answers 503), so two quick ones follow before this becomes an ordinary drop.
const QUIET_WAITS = [300, 900]
const gaveUp = new Set<string>()
const gaveUpListeners = new Set<() => void>()
let unreachable: readonly { hostId: string; name: string }[] = []

function emitGaveUp() {
  unreachable = [...gaveUp].map((hostId) => ({ hostId, name: names.get(hostId) || 'your machine' }))
  gaveUpListeners.forEach((fn) => fn())
}

function markGaveUp(hostId: string) {
  if (gaveUp.has(hostId)) return
  gaveUp.add(hostId)
  emitGaveUp()
}

function clearGaveUp(hostId: string): boolean {
  if (!gaveUp.delete(hostId)) return false
  emitGaveUp()
  return true
}

/** Machines whose reconnect attempts have all failed and are still waiting to come back. */
export const unreachableHosts = () => unreachable

export function useUnreachableHosts(): readonly { hostId: string; name: string }[] {
  return useSyncExternalStore(
    (fn) => {
      gaveUpListeners.add(fn)
      return () => { gaveUpListeners.delete(fn) }
    },
    unreachableHosts,
  )
}
// Five tries, with a longer wait before each: 2 s, 5 s, 10 s and 20 s. A machine that restarts
// its agent is back within the first two; one that is really off is not worth hammering.
const WAITS = [2000, 5000, 10000, 20000]
const ATTEMPTS = WAITS.length + 1
const waiters = new Map<string, Set<() => void>>()
const watching = new Map<string, ReturnType<typeof setInterval>>()

// While the browser cannot reach Outpost, the host list cannot say which machines are down.
// One poll serves all of them, including when there were no open host connections.
let relayPoll: ReturnType<typeof setInterval> | undefined
const relayToast = 'outpost-connection'

function relayDisconnected() {
  if (relayPoll) return
  relayPoll = setInterval(() => void listRelayHosts().catch(() => {}), 5000)
  for (const [hostId, state] of recovering) {
    clearTimeout(state.timer)
    state.attempt = 0
    state.afterRelay = true
    toast.dismiss('connection-' + hostId)
  }
  for (const hostId of gaveUp) {
    unwatch(hostId)
    toast.dismiss('connection-' + hostId)
  }
  toast.loading('Reconnecting to Outpost…', { id: relayToast, classNames: connectionToastClasses, duration: Infinity })
}

function relayReconnected(hosts?: RelayHost[]) {
  if (!relayPoll) return
  clearInterval(relayPoll)
  relayPoll = undefined
  toast.success('Reconnected to Outpost', { id: relayToast, classNames: connectionToastClasses, duration: 2000 })
  for (const hostId of [...recovering.keys()]) void recover(hostId, true)
  for (const hostId of [...gaveUp]) {
    if (recovering.has(hostId)) continue
    if (!hosts || hosts.some((h) => h.hostId === hostId && h.online)) void recover(hostId, true)
    else watchOnline(hostId)
  }
}

/** Calls fn each time a connection to the machine is made again. Returns how to stop. */
export function whenBack(hostId: string, fn: () => void): () => void {
  let set = waiters.get(hostId)
  if (!set) waiters.set(hostId, (set = new Set()))
  set.add(fn)
  return () => set.delete(fn)
}

/** After giving up: a quiet look at the server now and then, and a fresh start when the machine is listed online again. */
function watchOnline(hostId: string) {
  if (watching.has(hostId)) return
  watching.set(
    hostId,
    setInterval(async () => {
      if (!gaveUp.has(hostId)) return unwatch(hostId)
      const hosts = await listRelayHosts().catch(() => [])
      if (hosts.some((h) => h.hostId === hostId && h.online)) recover(hostId)
    }, 30000),
  )
}

function unwatch(hostId: string) {
  clearInterval(watching.get(hostId))
  watching.delete(hostId)
}

/**
 * A connection that drops is reopened here, whatever page is showing, and a small toast says
 * so. Only name the machine once the relay has answered. quiet is for a path the relay closed
 * while the machine stayed online: it is reopened at once and nothing is shown.
 */
export async function recover(hostId: string, now = false, quiet = false) {
  if (removed.has(hostId)) return
  let state = recovering.get(hostId)
  if (state && (!now || state.running)) return
  if (!state) {
    state = { attempt: 0, running: false, afterRelay: !!relayPoll, quiet, quietTries: 0 }
    recovering.set(hostId, state)
  }
  unwatch(hostId)
  clearTimeout(state.timer)
  if (relayPoll) return

  const id = 'connection-' + hostId
  state.attempt++
  state.running = true
  try {
    await connect(hostId)
    recovering.delete(hostId)
    if (removed.has(hostId)) return
    if (!state.quiet && !state.afterRelay && !relayPoll) {
      toast.success(`Reconnected to ${names.get(hostId) || 'your machine'}`, { id, classNames: connectionToastClasses, description: undefined, duration: 2000, action: undefined })
    }
  } catch (e) {
    if (removed.has(hostId)) {
      recovering.delete(hostId)
      return
    }
    if (relayPoll) return
    const reason = reasonOf(e)
    if (state.quiet && !FINAL.has(reason)) {
      const wait = QUIET_WAITS[state.quietTries++]
      if (wait !== undefined) {
        state.attempt--
        state.timer = setTimeout(() => void recover(hostId, true), wait)
        return
      }
      // Not back after all: from here it is a drop like any other, and says so.
      state.quiet = false
      state.attempt = 0
      state.timer = setTimeout(() => void recover(hostId, true), 0)
      return
    }
    if (FINAL.has(reason)) {
      recovering.delete(hostId)
      clearGaveUp(hostId)
      toast.error(explain(reason), { id, classNames: undefined, description: undefined, duration: 8000, action: undefined })
      return
    }
    if (state.attempt >= ATTEMPTS) {
      recovering.delete(hostId)
      markGaveUp(hostId)
      watchOnline(hostId)
      toast.dismiss(id)
      return
    }
    state.timer = setTimeout(() => void recover(hostId, true), WAITS[Math.max(0, state.attempt - 1)])
  } finally {
    state.running = false
  }
}

if (typeof document !== 'undefined') {
  // Back from the background, or back on a network: do not sit out the rest of a back-off, and
  // do not trust a socket that only looks open.
  const wake = () => {
    if (document.visibilityState !== 'visible') return
    if (relayPoll) void listRelayHosts().catch(() => {})
    checkRelay()
    for (const hostId of recovering.keys()) void recover(hostId, true)
    if (gaveUp.size > 0 && !relayPoll) {
      void listRelayHosts().then((hosts) => {
        for (const hostId of [...gaveUp]) {
          if (recovering.has(hostId)) continue
          if (hosts.some((h) => h.hostId === hostId && h.online)) void recover(hostId)
        }
      }, () => {})
    }
    for (const [hostId, pending] of open) {
      void pending.then(
        (c) => {
          if (c.closedReason !== null || recovering.has(hostId)) return
          c.call('host.info', undefined, 4000).catch((e) => {
            if (e instanceof RpcError || c.closedReason !== null) return
            open.delete(hostId)
            c.close()
            recover(hostId)
          })
        },
        () => {},
      )
    }
  }
  document.addEventListener('visibilitychange', wake)
  window.addEventListener('online', wake)
}

/**
 * The one connection to a machine, opened on first use and reopened after it drops. There is
 * never more than one dial to a machine at a time: everyone waiting on a dial gets its result,
 * and a connection found closed is replaced once, by whoever finds it first.
 */
export function connect(hostId: string): Promise<HostConnection> {
  const existing = open.get(hostId)
  if (!existing) return dialOnce(hostId)
  return existing.then((c) => {
    if (c.closedReason === null) return c
    if (open.get(hostId) === existing) open.delete(hostId)
    return connect(hostId)
  })
}

function dialOnce(hostId: string): Promise<HostConnection> {
  const attempt = dial(hostId)
  open.set(hostId, attempt)
  attempt.then(
    (c) => {
      // A page got through after recovery gave up: clear the offline badge.
      if (clearGaveUp(hostId)) toast.dismiss('connection-' + hostId)
      unwatch(hostId)
      waiters.get(hostId)?.forEach((fn) => fn())
      c.onClose((reason) => {
        if (open.get(hostId) === attempt) open.delete(hostId)
        // Closed from the other end or by the network, not by this page.
        if (reason !== 'local_close') recover(hostId, false, reason === MOVED)
      })
    },
    () => open.get(hostId) === attempt && open.delete(hostId),
  )
  return attempt
}

/** Accepts a machine's new key, after the person has said the change is expected. */
export async function acceptNewKey(hostId: string): Promise<void> {
  await unpinHost(hostId)
}

/** What to tell a person for each reason a channel can end. */
export function explain(reason: string): string {
  switch (reason) {
    case 'signed_out':
      return 'Your sign-in has expired. Reload the page to sign in again.'
    case 'browser_key_changed':
      return 'This browser is not keeping its security key between page loads, so the machine cannot recognise it. This happens in private windows and when site storage is blocked or cleared automatically.'
    case 'clock_skew':
      return 'This device’s clock looks wrong, so your sign-in appears expired. Check the date and time, then reload.'
    case 'no_identity_token':
      return 'Your sign-in did not include the proof a machine needs. Sign out and in again.'
    case 'host_offline':
      return 'This machine is offline. It will reconnect by itself when it is back on the network.'
    case 'not_yours':
      return 'This machine is not on your account.'
    case 'not_trusted':
    case 'approval_required':
      return 'This machine did not accept your sign-in. It may be enrolled to a different account.'
    case 'revoked':
      return 'This browser was removed on the machine. Reload to connect again.'
    case 'host_key_changed':
      return 'This machine is using a different key than the last time this browser connected to it.'
    case 'host_key_mismatch':
    case 'handshake_failed':
      return 'The secure connection could not be set up. Nothing was sent.'
    case 'decrypt_failed':
      return 'The encrypted connection was corrupted in transit and has been closed.'
    case 'host_gone':
      return 'The machine went offline.'
    case 'relay_moved':
      return 'The connection is moving to another server. It will be back in a moment.'
    case 'timeout':
      return 'The machine did not answer in time.'
    case 'backpressure':
      return 'This connection fell too far behind and was closed.'
    default:
      return 'The connection closed unexpectedly.'
  }
}

export const reasonOf = (e: unknown) =>
  e instanceof ChannelClosed ? e.reason : e instanceof IdentityError ? e.code : 'error: ' + ((e as Error)?.message ?? String(e))

/** How many timers the server holds for a machine, and when the next is due: all it knows of the
 *  machine's schedules, wakes and reminders. Shown for machines that are offline. */
export interface TimerSummary { device: string; count: number; nextAt: string }

export async function listTimers(): Promise<TimerSummary[]> {
  const res = await api('/api/v1/timers', { cache: 'no-store', signal: AbortSignal.timeout(6000) })
  if (!res.ok) throw new Error(`the server answered ${res.status}`)
  return ((await res.json()) as { machines: TimerSummary[] }).machines
}
