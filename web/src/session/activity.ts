// Every session on every online machine, kept live for as long as something on screen is
// showing it. The Activity page and the sidebar read the same watch.

import type { SessionMode } from '@wire/hostWire'
import { useSyncExternalStore } from 'react'
import { connect, FINAL, listRelayHosts, machineLabel, MOVED, reasonOf, supportsGemini, supportsGrok, whenBack, type HostInfo, type RelayHost } from '../outpost/hosts'
import { needsYou, watchSessions, type Session } from '../outpost/sessions'
import { watchInbox, type InboxNote, type InboxQuestion } from '../outpost/inbox'
import { sessionTitle } from '../pages/SessionPage'
import { tilde, whileVisible } from '../lib'
import type { OperatorNotice } from './operatorNotice'
import { rowKey } from './rowKey'

export interface ActivityRow {
  hostId: string
  machine: string
  stale?: boolean
  session: Session
  title: string
  folder: string
}

export interface InboxNoteRow {
  hostId: string
  machine: string
  note: InboxNote
}

export interface InboxQuestionRow {
  hostId: string
  machine: string
  question: InboxQuestion
}

export interface Activity {
  loaded: boolean
  /** Active sessions first, each held where it landed when it became active; then the rest
   *  by when each last moved. */
  rows: ActivityRow[]
  /** Durable agent notes across all online machines that support inbox.watch, newest first. */
  notes: InboxNoteRow[]
  /** The questions named agents filed, across the same machines, newest asked first. */
  questions: InboxQuestionRow[]
  machines: { total: number; online: number; unreachable: number } | null
  /** The machines being watched, and whether this browser may open a terminal on each. */
  hosts: { hostId: string; machine: string; gemini: boolean; geminiModes?: SessionMode[]; grok?: boolean; grokModes?: SessionMode[]; openCodeModes?: SessionMode[]; piModes?: SessionMode[]; manageAgents: boolean; agentHome?: string; agentTransfers?: boolean; favoriteAgents: boolean; deleteAgents: boolean; manageSchedules: boolean; multiSchedules?: boolean; pauseSchedules?: boolean; compactSchedules?: boolean; terminal: boolean; remind?: boolean; inbox?: boolean; answerQuestions?: boolean; snoozeQuestions?: boolean; delegateQuestions?: boolean }[]
}

// Notices the machines' agents send the person themselves (operatorNotice.ts), as they arrive
// on the connections kept here.
const noticeListeners = new Set<(n: OperatorNotice) => void>()

/** Calls fn with each notice a session's agent sends, from any machine being watched. */
export function onOperatorNotice(fn: (n: OperatorNotice) => void): () => void {
  noticeListeners.add(fn)
  return () => void noticeListeners.delete(fn)
}

const RANK: Record<string, number> = { failed: 0, idle: 1 }
const ACTIVE = new Set(['waiting', 'running', 'starting'])
const isActive = (s: Session) => ACTIVE.has(s.status) || needsYou(s)

export const isBusyAgent = (s: Session) => isActive(s) || !!s.backgroundTasks?.length

/** Named agents in the sidebar, alphabetical within the active and idle groups. */
export function sidebarAgents(rows: ActivityRow[]): ActivityRow[] {
  return rows
    .filter(({ session }) => session.agent && !session.archivedAt)
    .sort((a, b) => Number(isBusyAgent(b.session)) - Number(isBusyAgent(a.session)) || a.title.localeCompare(b.title))
}

/** Promote every favorite. Keep only work and failures above the disclosure. */
export function sidebarAgentGroups(rows: ActivityRow[]) {
  const agents = sidebarAgents(rows)
  const favorites = agents.filter((row) => row.session.agent?.favoritedAt).sort((a, b) => {
    const byTime = Date.parse(b.session.agent!.favoritedAt!) - Date.parse(a.session.agent!.favoritedAt!)
    return byTime || (rowKey(a) < rowKey(b) ? -1 : rowKey(a) > rowKey(b) ? 1 : 0)
  })
  const promoted = new Set(favorites.map(rowKey))
  const active: ActivityRow[] = [], idle: ActivityRow[] = []
  for (const row of agents) {
    if (promoted.has(rowKey(row))) continue
    const visible = isBusyAgent(row.session) || row.session.status === 'failed'
    if (visible) active.push(row)
    else idle.push(row)
  }
  return { favorites, active, idle }
}

/**
 * Orders the rows without letting active ones shuffle. A session that becomes active lands at
 * the top of the active group once and then stays put, however often it moves or flips between
 * working and waiting. `pins` remembers each active session's landing and is updated in place.
 */
export function orderRows(rows: ActivityRow[], pins: Map<string, number>): ActivityRow[] {
  const active = rows.filter((r) => isActive(r.session))
  const activeKeys = new Set(active.map(rowKey))
  for (const k of [...pins.keys()]) if (!activeKeys.has(k)) pins.delete(k)
  let top = Math.max(0, ...pins.values())
  active
    .filter((r) => !pins.has(rowKey(r)))
    .sort((a, b) => a.session.updatedAt.localeCompare(b.session.updatedAt))
    .forEach((r) => pins.set(rowKey(r), ++top))
  const rest = rows
    .filter((r) => !activeKeys.has(rowKey(r)))
    .sort((a, b) => (RANK[a.session.status] ?? 9) - (RANK[b.session.status] ?? 9) || b.session.updatedAt.localeCompare(a.session.updatedAt))
  return [...active.sort((a, b) => pins.get(rowKey(b))! - pins.get(rowKey(a))!), ...rest]
}

const pins = new Map<string, number>()

/** How long a machine whose path moved keeps its rows as they were, waiting for it to be back. */
export const MOVE_GRACE = 5000

let state: Activity = { loaded: false, rows: [], notes: [], questions: [], machines: null, hosts: [] }
let known: Record<string, Activity['hosts'][number]> = {}
let byHost: Record<string, ActivityRow[]> = {}
let notesByHost: Record<string, InboxNoteRow[]> = {}
let questionsByHost: Record<string, InboxQuestionRow[]> = {}
const listeners = new Set<() => void>()
let stop: (() => void) | undefined

function publish(patch: Partial<Omit<Activity, 'rows' | 'notes' | 'questions'>> = {}) {
  const rows = orderRows(Object.values(byHost).flat(), pins)
  const notes = Object.values(notesByHost).flat().sort((a, b) => b.note.createdAt.localeCompare(a.note.createdAt) || a.note.id.localeCompare(b.note.id))
  const questions = Object.values(questionsByHost).flat().sort((a, b) => b.question.askedAt.localeCompare(a.question.askedAt) || a.question.id.localeCompare(b.question.id))
  state = { ...state, ...patch, rows, notes, questions }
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
  // What the server last said about each machine, so a machine watched again after a move is
  // named as it is now, not as it was when first watched.
  const relays = new Map<string, RelayHost>()
  const drop = (hostId: string, only?: Watch) => {
    const w = watches.get(hostId)
    if (!w || (only && w !== only)) return
    w.off()
    watches.delete(hostId)
  }
  const disconnected = (hostId: string, forget = false) => {
    const rows = forget ? [] : (byHost[hostId] ?? []).filter((row) => row.session.preparation).map((row) => ({ ...row, stale: true }))
    byHost = { ...byHost, [hostId]: rows }
    notesByHost = { ...notesByHost, [hostId]: [] }
    questionsByHost = { ...questionsByHost, [hostId]: [] }
    publish()
  }
  // A moved path that did not come straight back: the rows stay as they were while hosts.ts
  // tries again quietly. The machine is watched again as soon as it is back; if it is not back
  // within MOVE_GRACE it is a drop like any other, and the next look starts it again.
  const awaitMove = (hostId: string, relay: RelayHost, self: Watch) => {
    const stop = () => {
      offBack()
      clearTimeout(timer)
    }
    const offBack = whenBack(hostId, () => {
      if (!live || watches.get(hostId) !== self) return
      stop()
      void watch(hostId, relays.get(hostId) ?? relay)
    })
    const timer = setTimeout(() => {
      if (!live || watches.get(hostId) !== self) return
      stop()
      failed.add(hostId)
      watches.delete(hostId)
      disconnected(hostId)
    }, MOVE_GRACE)
    self.off = stop
  }
  // moved: this replaces a watch whose path the relay moved, so what is on screen stays until
  // the new snapshot replaces it.
  const watch = async (hostId: string, relay: RelayHost, moved = false) => {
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
        hostId, machine, gemini: supportsGemini(info.host), geminiModes: info.host.antigravity?.permissionModes,
        openCodeModes: info.host.opencode?.version ? info.host.opencode.permissionModes : undefined,
        piModes: info.host.pi?.version ? info.host.pi.permissionModes : undefined,
        grok: supportsGrok(info.host), grokModes: info.host.grok?.permissionModes,
        agentHome: info.host.capabilities?.includes('agents.cwd') ? info.host.home : undefined,
        agentTransfers: info.scopes?.includes('admin') && ['agents.backup', 'agents.restore', 'agents.finishMove', 'agents.applyTimers'].every(method => info.host.capabilities?.includes(method)),
        manageAgents: !!(info.scopes?.includes('admin') && info.host.capabilities?.includes('agents.saveProfile')),
        favoriteAgents: !!(info.scopes?.includes('admin') && info.host.capabilities?.includes('agents.setFavorite')),
        deleteAgents: !!(info.scopes?.includes('admin') && info.host.capabilities?.includes('agents.delete')),
        manageSchedules: !!(info.scopes?.includes('steer') && info.host.capabilities?.includes('agents.getSchedule')),
        // Only a machine that keeps a paused schedule: an older one would drop the flag and run it.
        multiSchedules: !!(info.scopes?.includes('steer') && info.host.capabilities?.includes('agents.multiSchedules')),
        pauseSchedules: !!(info.scopes?.includes('steer') && info.host.capabilities?.includes('agents.pauseSchedule')),
        // Only a machine that keeps Compact after run: an older one would drop it.
        compactSchedules: !!(info.scopes?.includes('steer') && info.host.capabilities?.includes('agents.compactAfter')),
        terminal: info.scopes?.includes('terminal') ?? false,
        remind: !!(info.scopes?.includes('steer') && info.host.capabilities?.includes('session.remind')),
        inbox: !!(info.scopes?.includes('steer') && info.host.capabilities?.includes('inbox.watch')),
        answerQuestions: !!(info.scopes?.includes('steer') && info.host.capabilities?.includes('questions.answer')),
        snoozeQuestions: !!(info.scopes?.includes('steer') && info.host.capabilities?.includes('questions.snooze')),
        delegateQuestions: !!(info.scopes?.includes('steer') && info.host.capabilities?.includes('questions.delegate')),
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
      const offInbox = info.host.capabilities?.includes('inbox.watch')
        ? watchInbox(conn, (notes, questions) => {
            if (!live || watches.get(hostId) !== self) return
            const name = known[hostId]?.machine ?? machine
            notesByHost = { ...notesByHost, [hostId]: notes.map((note) => ({ hostId, machine: name, note })) }
            questionsByHost = { ...questionsByHost, [hostId]: questions.map((question) => ({ hostId, machine: name, question })) }
            publish()
          })
        : () => {}
      const offNotice = conn.on('operator.notice', (p) => {
        if (!live || watches.get(hostId) !== self) return
        const notice = { ...p, hostId, machine: known[hostId]?.machine ?? machine }
        for (const fn of noticeListeners) fn(notice)
      })
      const offClose = conn.onClose((reason) => {
        if (watches.get(hostId) !== self) return
        drop(hostId, self)
        // A planned move: the machine is still online and hosts.ts is already opening a new
        // path. Nothing changes on screen; the machine is watched again at once, and its new
        // snapshot replaces the rows.
        if (reason === MOVED) return void watch(hostId, relays.get(hostId) ?? relay, true)
        disconnected(hostId, FINAL.has(reason) || reason === 'revoked')
      })
      self.off = () => {
        off()
        offInbox()
        offNotice()
        offClose()
      }
    } catch (e) {
      if (!live || watches.get(hostId) !== self) return
      const reason = reasonOf(e)
      const final = FINAL.has(reason) || reason === 'revoked'
      if ((moved || reason === MOVED) && !final) return awaitMove(hostId, relay, self)
      failed.add(hostId)
      watches.delete(hostId)
      disconnected(hostId, final)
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
        relays.set(h.hostId, h)
        const was = known[h.hostId]
        const name = was && machineLabel(h, hostnames.get(h.hostId))
        if (!was || !name || name === was.machine) continue
        known = { ...known, [h.hostId]: { ...was, machine: name } }
        if (byHost[h.hostId]) byHost = { ...byHost, [h.hostId]: byHost[h.hostId].map((row) => ({ ...row, machine: name })) }
        if (notesByHost[h.hostId]) notesByHost = { ...notesByHost, [h.hostId]: notesByHost[h.hostId].map((row) => ({ ...row, machine: name })) }
        if (questionsByHost[h.hostId]) questionsByHost = { ...questionsByHost, [h.hostId]: questionsByHost[h.hostId].map((row) => ({ ...row, machine: name })) }
      }
      await Promise.all(online.filter((h) => !watches.has(h.hostId)).map((h) => watch(h.hostId, h)))
      if (!live) return
      byHost = Object.fromEntries(Object.entries(byHost).filter(([id]) => hosts.some((h) => h.hostId === id)))
      notesByHost = Object.fromEntries(Object.entries(notesByHost).filter(([id]) => hosts.some((h) => h.hostId === id)))
      questionsByHost = Object.fromEntries(Object.entries(questionsByHost).filter(([id]) => hosts.some((h) => h.hostId === id)))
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

// Every field counts, so one added to a host is compared without a change here: a machine that
// comes back with a newer agent or a newly installed CLI is published with what it can now do.
export const sameHosts = (a: Activity['hosts'], b: Activity['hosts']) => a.length === b.length && a.every((h, i) => sameHost(h, b[i]))

function sameHost(a: Activity['hosts'][number], b: Activity['hosts'][number]) {
  const keys = new Set([...Object.keys(a), ...Object.keys(b)]) as Set<keyof typeof a>
  for (const k of keys) {
    const x = a[k], y = b[k]
    // The mode lists are the only fields that are not plain values.
    if (Array.isArray(x) || Array.isArray(y) ? String(x) !== String(y) : x !== y) return false
  }
  return true
}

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

const snapshot = () => state

export const useActivity = () => useSyncExternalStore(subscribe, snapshot)

/** The same store outside React, for tests. */
export const activityStore = { subscribe, snapshot }
