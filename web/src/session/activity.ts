// Every session on every online machine, kept live for as long as something on screen is
// showing it. The Activity page and the sidebar read the same watch.

import { useSyncExternalStore } from 'react'
import { connect, FINAL, listRelayHosts, machineLabel, reasonOf, supportsGemini, type HostInfo, type RelayHost } from '../outpost/hosts'
import { needsYou, watchSessions, type Session } from '../outpost/sessions'
import { sessionTitle } from '../pages/SessionPage'
import { tilde, whileVisible } from '../lib'

export interface ActivityRow {
  hostId: string
  machine: string
  stale?: boolean
  session: Session
  title: string
  folder: string
}

export interface Activity {
  loaded: boolean
  /** Active sessions first, each held where it landed when it became active; then the rest
   *  by when each last moved. */
  rows: ActivityRow[]
  machines: { total: number; online: number; unreachable: number } | null
  /** The machines being watched, and whether this browser may open a terminal on each. */
  hosts: { hostId: string; machine: string; gemini: boolean; manageAgents: boolean; deleteAgents: boolean; manageSchedules: boolean; terminal: boolean }[]
}

const RANK: Record<string, number> = { failed: 0, idle: 1 }
const ACTIVE = new Set(['waiting', 'running', 'starting'])
const isActive = (s: Session) => ACTIVE.has(s.status) || needsYou(s)
const keyOf = (r: ActivityRow) => r.hostId + '/' + r.session.id

export const isBusyAgent = (s: Session) => isActive(s) || !!s.backgroundTasks?.length

/** Named agents in the sidebar, alphabetical within the active and idle groups. */
export function sidebarAgents(rows: ActivityRow[]): ActivityRow[] {
  return rows
    .filter(({ session }) => session.agent && !session.archivedAt)
    .sort((a, b) => Number(isBusyAgent(b.session)) - Number(isBusyAgent(a.session)) || a.title.localeCompare(b.title))
}

/**
 * Orders the rows without letting active ones shuffle. A session that becomes active lands at
 * the top of the active group once and then stays put, however often it moves or flips between
 * working and waiting. `pins` remembers each active session's landing and is updated in place.
 */
export function orderRows(rows: ActivityRow[], pins: Map<string, number>): ActivityRow[] {
  const active = rows.filter((r) => isActive(r.session))
  const activeKeys = new Set(active.map(keyOf))
  for (const k of [...pins.keys()]) if (!activeKeys.has(k)) pins.delete(k)
  let top = Math.max(0, ...pins.values())
  active
    .filter((r) => !pins.has(keyOf(r)))
    .sort((a, b) => a.session.updatedAt.localeCompare(b.session.updatedAt))
    .forEach((r) => pins.set(keyOf(r), ++top))
  const rest = rows
    .filter((r) => !activeKeys.has(keyOf(r)))
    .sort((a, b) => (RANK[a.session.status] ?? 9) - (RANK[b.session.status] ?? 9) || b.session.updatedAt.localeCompare(a.session.updatedAt))
  return [...active.sort((a, b) => pins.get(keyOf(b))! - pins.get(keyOf(a))!), ...rest]
}

const pins = new Map<string, number>()

let state: Activity = { loaded: false, rows: [], machines: null, hosts: [] }
let known: Record<string, Activity['hosts'][number]> = {}
let byHost: Record<string, ActivityRow[]> = {}
const listeners = new Set<() => void>()
let stop: (() => void) | undefined

function publish(patch: Partial<Omit<Activity, 'rows'>> = {}) {
  const rows = orderRows(Object.values(byHost).flat(), pins)
  state = { ...state, ...patch, rows }
  listeners.forEach((l) => l())
}

// One live watch per online machine. The server is asked which machines are online; each
// machine then pushes its own sessions as they change.
function start(): () => void {
  let live = true
  // Each attempt is its own entry. A slow attempt that answers after it was replaced (the
  // machine dropped and was watched again) finds a different entry and leaves it alone.
  type Watch = { off: () => void }
  const watches = new Map<string, Watch>()
  const failed = new Set<string>()
  // Each watched machine's own hostname, so a rename on the server can be shown without
  // asking the machine again.
  const hostnames = new Map<string, string>()
  const drop = (hostId: string, only?: Watch) => {
    const w = watches.get(hostId)
    if (!w || (only && w !== only)) return
    w.off()
    watches.delete(hostId)
  }
  const disconnected = (hostId: string, forget = false) => {
    const rows = forget ? [] : (byHost[hostId] ?? []).filter((row) => row.session.preparation).map((row) => ({ ...row, stale: true }))
    byHost = { ...byHost, [hostId]: rows }
    publish()
  }
  const watch = async (hostId: string, relay: RelayHost) => {
    const self: Watch = { off: () => {} }
    watches.set(hostId, self)
    try {
      const conn = await connect(hostId)
      const info = (await conn.call('host.info')) as HostInfo
      if (!live || watches.get(hostId) !== self) return
      failed.delete(hostId)
      hostnames.set(hostId, info.host.hostname ?? '')
      const machine = machineLabel(relay, info.host.hostname)
      known = { ...known, [hostId]: {
        hostId, machine, gemini: supportsGemini(info.host),
        manageAgents: !!(info.scopes?.includes('admin') && info.host.capabilities?.includes('agents.saveProfile')),
        deleteAgents: !!(info.scopes?.includes('admin') && info.host.capabilities?.includes('agents.delete')),
        manageSchedules: !!(info.scopes?.includes('steer') && info.host.capabilities?.includes('agents.getSchedule')),
        terminal: info.scopes?.includes('terminal') ?? false,
      } }
      const off = watchSessions(
        conn,
        (sessions) => {
          if (!live || watches.get(hostId) !== self) return
          const name = known[hostId]?.machine ?? machine
          byHost = { ...byHost, [hostId]: sessions.map((s) => ({ hostId, machine: name, session: s, title: sessionTitle(s), folder: tilde(s.cwd, info.host.home) })) }
          publish()
        },
        // The machine would not start the watch: forget it, and the next look starts it again.
        () => {
          if (watches.get(hostId) !== self) return
          failed.add(hostId)
          disconnected(hostId, true)
          drop(hostId, self)
        },
      )
      const offClose = conn.onClose((reason) => {
        if (watches.get(hostId) !== self) return
        drop(hostId, self)
        disconnected(hostId, FINAL.has(reason) || reason === 'revoked')
      })
      self.off = () => {
        off()
        offClose()
      }
    } catch (e) {
      if (watches.get(hostId) !== self) return
      failed.add(hostId)
      watches.delete(hostId)
      disconnected(hostId, FINAL.has(reasonOf(e)) || reasonOf(e) === 'revoked')
    }
  }
  const load = async () => {
    try {
      const hosts = await listRelayHosts()
      if (!live) return
      const online = hosts.filter((h) => h.online)
      for (const id of [...watches.keys()]) if (!online.some((h) => h.hostId === id)) {
        drop(id)
        disconnected(id)
      }
      // A machine renamed since it was watched: the new name, on its entry and its sessions.
      for (const h of online) {
        const was = known[h.hostId]
        const name = was && machineLabel(h, hostnames.get(h.hostId))
        if (!was || !name || name === was.machine) continue
        known = { ...known, [h.hostId]: { ...was, machine: name } }
        if (byHost[h.hostId]) byHost = { ...byHost, [h.hostId]: byHost[h.hostId].map((row) => ({ ...row, machine: name })) }
      }
      await Promise.all(online.filter((h) => !watches.has(h.hostId)).map((h) => watch(h.hostId, h)))
      if (!live) return
      byHost = Object.fromEntries(Object.entries(byHost).filter(([id]) => hosts.some((h) => h.hostId === id)))
      known = Object.fromEntries(Object.entries(known).filter(([id]) => watches.has(id)))
      const seen = Object.values(known)
      publish({ hosts: sameHosts(seen, state.hosts) ? state.hosts : seen, loaded: true, machines: { total: hosts.length, online: online.length, unreachable: failed.size } })
      return
    } catch {
      // The server could not be asked; what is on screen stays.
    }
    if (live && !state.loaded) publish({ loaded: true })
  }
  // The live watches carry on by themselves; only the look for machines coming and going waits
  // while the page is hidden.
  const stopPolling = whileVisible(() => void load(), 5000)
  return () => {
    live = false
    stopPolling()
    watches.forEach((w) => w.off())
  }
}

const sameHosts = (a: Activity['hosts'], b: Activity['hosts']) => a.length === b.length && a.every((h, i) => h.hostId === b[i].hostId && h.machine === b[i].machine && h.terminal === b[i].terminal && h.manageAgents === b[i].manageAgents && h.deleteAgents === b[i].deleteAgents && h.manageSchedules === b[i].manageSchedules)

function subscribe(fn: () => void) {
  listeners.add(fn)
  if (listeners.size === 1) stop = start()
  return () => {
    listeners.delete(fn)
    if (listeners.size === 0) {
      stop?.()
      stop = undefined
    }
  }
}

export const useActivity = () => useSyncExternalStore(subscribe, () => state)
