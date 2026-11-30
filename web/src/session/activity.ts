// Every session on every online machine, kept live for as long as something on screen is
// showing it. The Activity page and the sidebar read the same watch.

import { useSyncExternalStore } from 'react'
import { connect, listRelayHosts, type HostInfo } from '../outpost/hosts'
import { watchSessions, type Session } from '../outpost/sessions'
import { sessionTitle } from '../pages/SessionPage'

export interface ActivityRow {
  hostId: string
  machine: string
  session: Session
  title: string
  folder: string
}

export interface Activity {
  loaded: boolean
  /** Sessions that needs you first, then working, then the rest by when each last moved. */
  rows: ActivityRow[]
  machines: { total: number; online: number; unreachable: number } | null
  /** The machines being watched, and whether this browser may open a terminal on each. */
  hosts: { hostId: string; machine: string; terminal: boolean }[]
}

const tilde = (path: string, home?: string) => (home && (path === home || path.startsWith(home + '/')) ? '~' + path.slice(home.length) : path)

const RANK: Record<string, number> = { waiting: 0, running: 1, starting: 1, failed: 2, idle: 3 }

let state: Activity = { loaded: false, rows: [], machines: null, hosts: [] }
let known: Record<string, Activity['hosts'][number]> = {}
let byHost: Record<string, ActivityRow[]> = {}
const listeners = new Set<() => void>()
let stop: (() => void) | undefined

function publish(patch: Partial<Omit<Activity, 'rows'>> = {}) {
  const rows = Object.values(byHost)
    .flat()
    .sort((a, b) => (RANK[a.session.status] ?? 9) - (RANK[b.session.status] ?? 9) || b.session.updatedAt.localeCompare(a.session.updatedAt))
  state = { ...state, ...patch, rows }
  listeners.forEach((l) => l())
}

// One live watch per online machine. The server is asked which machines are online; each
// machine then pushes its own sessions as they change.
function start(): () => void {
  let live = true
  const watches = new Map<string, () => void>()
  const failed = new Set<string>()
  const drop = (hostId: string) => {
    watches.get(hostId)?.()
    watches.delete(hostId)
  }
  const watch = async (hostId: string, name?: string) => {
    watches.set(hostId, () => {})
    try {
      const conn = await connect(hostId)
      const info = await conn.call<HostInfo>('host.info')
      if (!live || !watches.has(hostId)) return
      failed.delete(hostId)
      const machine = info.host.hostname || name || 'Unnamed machine'
      known = { ...known, [hostId]: { hostId, machine, terminal: info.scopes?.includes('terminal') ?? false } }
      const off = watchSessions(conn, (sessions) => {
        if (!live) return
        byHost = { ...byHost, [hostId]: sessions.map((s) => ({ hostId, machine, session: s, title: sessionTitle(s), folder: tilde(s.cwd, info.host.home) })) }
        publish()
      })
      const offClose = conn.onClose(() => drop(hostId))
      watches.set(hostId, () => {
        off()
        offClose()
      })
    } catch {
      failed.add(hostId)
      watches.delete(hostId)
    }
  }
  const load = async () => {
    try {
      const hosts = await listRelayHosts()
      if (!live) return
      const online = hosts.filter((h) => h.online)
      for (const id of [...watches.keys()]) if (!online.some((h) => h.hostId === id)) drop(id)
      await Promise.all(online.filter((h) => !watches.has(h.hostId)).map((h) => watch(h.hostId, h.name)))
      if (!live) return
      byHost = Object.fromEntries(Object.entries(byHost).filter(([id]) => watches.has(id)))
      known = Object.fromEntries(Object.entries(known).filter(([id]) => watches.has(id)))
      const seen = Object.values(known)
      publish({ hosts: sameHosts(seen, state.hosts) ? state.hosts : seen, loaded: true, machines: { total: hosts.length, online: online.length, unreachable: failed.size } })
      return
    } catch {
      // The server could not be asked; what is on screen stays.
    }
    if (live && !state.loaded) publish({ loaded: true })
  }
  void load()
  const timer = setInterval(load, 5000)
  return () => {
    live = false
    clearInterval(timer)
    watches.forEach((off) => off())
  }
}

const sameHosts = (a: Activity['hosts'], b: Activity['hosts']) => a.length === b.length && a.every((h, i) => h.hostId === b[i].hostId && h.machine === b[i].machine && h.terminal === b[i].terminal)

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
