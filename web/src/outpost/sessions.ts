// The session contract (docs/contract.md) as the browser uses it. The machine owns every
// session; this file watches the list, opens one at its newest end, follows its events, reads
// older items a page at a time, and sends commands. It never speaks a CLI's own protocol.

import { ChannelClosed, RpcError, type HostConnection } from './connection'
import { connect } from './hosts'
import { getPreferences } from '../preferences'

export type Harness = 'claude' | 'codex'
export type Mode = 'ask' | 'accept-edits' | 'auto' | 'full-access'
export type SessionStatus = 'idle' | 'starting' | 'running' | 'waiting' | 'failed'
export type TurnStatus = 'queued' | 'starting' | 'running' | 'waiting' | 'completed' | 'interrupted' | 'failed'
export type ItemStatus = 'running' | 'waiting' | 'completed' | 'failed' | 'interrupted' | 'declined'

export interface Failure {
  class: 'usage_limit' | 'provider' | 'transport' | 'permission' | 'unknown' | string
  message: string
  resetAt?: string
}

export interface Preparation {
  phase: 'preparing' | 'fetch' | 'import' | 'checkout' | 'finalizing' | 'cancelling' | 'cancelled' | 'failed'
  attempt: string
  from: string
  branch: string
  startedAt: string
  reportedAt: string
  operation?: string
  done?: number
  total?: number
  commit?: string
  error?: string
  fetchFailed?: boolean
}

export interface Session {
  preparation?: Preparation
  agent?: { job: string; iconUrl: string; revision: string }
  id: string
  harness: Harness
  title: string | null
  cwd: string
  git: { repo: string; branch: string | null; worktree: string | null } | null
  model: string | null
  effort: string | null
  mode: Mode
  plan: boolean
  status: SessionStatus
  activeTurnId: string | null
  pendingRequest: { id: string; kind: string; createdAt: string } | null
  backgroundTasks: BackgroundTask[] | null
  lastError: Failure | null
  contextUsage: { used: number; window: number } | null
  external: boolean
  createdAt: string
  updatedAt: string
  archivedAt: string | null
  /** Set on a session branched off another: where it came from. */
  forkedFrom?: { sessionId: string; title: string; itemId?: string } | null
}

/** Something the session left running beside the conversation: a command or a sub-agent. */
export interface BackgroundTask {
  id: string
  kind: 'command' | 'subagent' | string
  title: string
  /** The card of the call that started it. */
  itemId?: string
  startedAt?: string
  agentType?: string
  tools?: number
  lastTool?: string
  /** A command's latest line of output. */
  output?: string
}

export const chatPath = (hostId: string, session: Pick<Session, 'id' | 'agent'>) =>
  session.agent ? `/agents/${encodeURIComponent(hostId)}/${encodeURIComponent(session.id)}` : `/machines/${encodeURIComponent(hostId)}/sessions/${encodeURIComponent(session.id)}`

export interface Turn {
  id: string
  sessionId: string
  ordinal: number
  status: TurnStatus
  trigger: 'user' | 'steer' | 'background' | 'continuation' | string
  /** The agent's own id for the turn, when it has one. */
  nativeId?: string | null
  startedAt: string
  endedAt: string | null
  usage: { input: number; output: number; cacheRead: number; cacheWrite: number; reasoning: number } | null
  failure: Failure | null
}

export interface Item {
  id: string
  sessionId?: string
  turnId?: string
  parentItemId: string | null
  ordinal?: number
  type: string
  status: ItemStatus
  startedAt?: string
  endedAt?: string | null
  body: any
}

export interface RequestOption {
  decision: 'accept' | 'accept_session' | 'decline' | 'cancel' | string
  label: string
  warning?: string
}

export interface Question {
  id: string
  text: string
  header?: string
  options: { label: string; description?: string }[] | null
  multi: boolean
  freeText: boolean
  /** May be left unanswered (a form field the tool server does not require). */
  optional?: boolean
  /** Filled in to start with: option labels, or the text of a typed answer. */
  default?: string[]
  /** What a typed answer must be. */
  input?: 'number' | 'integer'
}

export interface Request {
  id: string
  sessionId?: string
  turnId?: string
  itemId?: string
  kind: 'command' | 'file_change' | 'tool' | 'question' | 'elicitation' | 'plan' | string
  status: 'pending' | 'resolved' | 'expired' | 'cancelled'
  title: string
  detail: any
  options: RequestOption[]
  questions: Question[]
  answer: 'live' | 'message' | 'none'
  resolution: { decision?: string; answers?: Record<string, string[]>; feedback?: string; by: string; at: string } | null
  createdAt?: string
}

/** What a session is running with, asked of its agent on demand (`session.inspect`). */
export interface SessionDetails {
  fetchedAt: string
  context: {
    used: number
    window: number
    autoCompactAt?: number
    /** used counts against the window; reserved is held back; deferred is loaded only when needed. */
    parts: { name: string; tokens: number; kind: 'used' | 'reserved' | 'deferred' | string }[]
    memoryFiles: { path: string; tokens: number }[]
    mcpTools: number
    skills: number
    commands: number
  } | null
  /** signIn: reached over the network, so it can be signed in from here (`session.mcpSignIn`). */
  mcpServers: { name: string; status: string; tools: number; scope?: string; error?: string; signIn?: boolean }[]
  total: Usage | null
  lastTurn: Usage | null
  /** The agent was not running and, as asked (ifRunning), was not started: only what is stored. */
  dormant?: boolean
}

/** A tool server's sign-in, as the agent started it (`session.mcpSignIn`). callback: it ends on a localhost address on the machine. */
export interface MCPSignIn {
  url: string
  callback: boolean
}

export interface Usage {
  input: number
  output: number
  cacheRead: number
  cacheWrite: number
  reasoning: number
}

export interface SessionEvent {
  seq: number
  type: 'session.updated' | 'session.removed' | 'turn.updated' | 'turn.removed' | 'item.updated' | 'request.updated'
  sessionId: string
  entity: any
}

interface Snapshot {
  seq: number
  session: Session
  // Lists are arrays; a machine from before that was fixed sends null for an empty one.
  turns: Turn[] | null
  items: Item[] | null
  requests: Request[] | null
  hasMore: boolean
}

export interface Answer {
  decision: string
  answers?: Record<string, string[]>
  feedback?: string
}

/**
 * Sends a command. The id makes a retry after a dropped connection safe: it happens once. A
 * caller that may send the same thing again after this gives up (a message after a timeout)
 * passes its own id, so the second try is the same command and not a second message.
 */
export async function command(hostId: string, op: string, sessionId: string | undefined, args: unknown, id: string = crypto.randomUUID()): Promise<void> {
  const cmd = { id, sessionId, op, args }
  for (let attempt = 0; ; attempt++) {
    try {
      const conn = await connect(hostId)
      // A new process can finish its handshake and first turn before its page opens.
      if ((op === 'session.start' || op === 'session.fork') && getPreferences().wireDebug === true) {
        const target = (args as { sessionId?: string })?.sessionId
        if (target) await conn.call('session.debug', { sessionId: target, action: 'prime' }, 3000).catch(() => {})
      }
      await conn.call('command', cmd)
      return
    } catch (e) {
      if (!(e instanceof ChannelClosed) || attempt >= 2) throw e
      await new Promise((r) => setTimeout(r, 500 * (attempt + 1)))
    }
  }
}

/** What to say when a command is refused. */
export const refusal = (e: unknown) => (e instanceof RpcError ? e.message : e instanceof ChannelClosed ? 'The machine is not reachable right now.' : ((e as Error)?.message ?? String(e)))

// ---- forking ----

// Where each agent can branch a conversation (docs/contract.md, "Forking"): Codex at the end of
// any finished turn it has an id for, Claude Code only its whole conversation, so its latest
// reply. The machine has the last word; this only decides where the button is offered.
const FORK_AT: Record<string, 'turn' | 'latest'> = { codex: 'turn', claude: 'latest' }
const ENDED = new Set<TurnStatus>(['completed', 'interrupted', 'failed'])

/**
 * The replies a session can be forked from: the last one in each finished turn the agent can
 * branch at. A fork carries the turn through its end, so anything done after that reply in the
 * same turn goes with it.
 */
export function forkPoints(session: Session, items: Item[], turns: Map<string, Turn>): Set<string> {
  const at = FORK_AT[session.harness]
  const out = new Set<string>()
  if (!at) return out
  const last = new Map<string, Item>() // per turn: its last reply
  for (const i of items) {
    if (!i.parentItemId && i.turnId && i.type === 'assistant_message' && i.status === 'completed' && typeof i.body?.text === 'string' && i.body.text.trim() !== '') last.set(i.turnId, i)
  }
  let newest = -1
  for (const t of turns.values()) if (t.status !== 'queued') newest = Math.max(newest, t.ordinal)
  const quiet = session.status === 'idle' || session.status === 'failed'
  for (const [turnId, reply] of last) {
    const turn = turns.get(turnId)
    if (!turn || !ENDED.has(turn.status)) continue
    if ((at === 'turn' && turn.nativeId) || (quiet && turn.ordinal === newest)) out.add(reply.id)
  }
  return out
}

/** A name for a fork: the session's, marked as a fork, counting up when it is a fork already. */
export function forkName(title: string): string {
  const m = /^(.*?) \(fork(?: (\d+))?\)$/.exec(title.trim())
  return m ? `${m[1]} (fork ${Number(m[2] ?? 1) + 1})` : `${title.trim()} (fork)`
}

// ---- the list of sessions on one machine ----

/**
 * Follows a machine's sessions. Calls back with the whole list on every change. When the
 * machine will not start the watch on an open connection, onFail is told so its owner can
 * start again; without one it is tried again here a little later.
 */
export function watchSessions(conn: HostConnection, onChange: (sessions: Session[]) => void, onFail?: (e: unknown) => void): () => void {
  const byId = new Map<string, Session>()
  let sub = ''
  let live = true
  let seq = 0
  let retry: ReturnType<typeof setTimeout> | undefined
  const publish = () => live && onChange([...byId.values()])
  const start = async () => {
    try {
      const res = await conn.call<{ sub: string; seq: number; sessions: Session[] }>('sessions.watch')
      if (!live) return void conn.call('subscription.cancel', { sub: res.sub }).catch(() => {})
      sub = res.sub
      seq = res.seq
      byId.clear()
      for (const s of res.sessions) byId.set(s.id, s)
      publish()
    } catch (e) {
      // A closed connection is reported to whoever owns it. Anything else (a refusal, a
      // timeout) would otherwise leave the list frozen on a healthy socket.
      if (!live || conn.closedReason !== null) return
      sub = ''
      if (onFail) onFail(e)
      else retry = setTimeout(() => void start(), 5000)
    }
  }
  const offEvents = conn.on('sessions.events', (p: { sub: string; events: SessionEvent[] }) => {
    if (p.sub !== sub) return
    for (const e of p.events) {
      if (e.seq <= seq) continue
      seq = e.seq
      if (e.type === 'session.updated') byId.set(e.entity.id, e.entity)
      else if (e.type === 'session.removed') byId.delete(e.sessionId)
    }
    publish()
  })
  const offClosed = conn.on('subscription.closed', (p: { sub: string }) => {
    if (p.sub === sub) void start()
  })
  void start()
  return () => {
    live = false
    clearTimeout(retry)
    offEvents()
    offClosed()
    if (sub) conn.call('subscription.cancel', { sub }).catch(() => {})
  }
}

// ---- one open session ----

export interface SessionSnapshot {
  phase: 'loading' | 'live' | 'missing' | 'error'
  error?: string
  session: Session | null
  /** In conversation order, oldest first. */
  items: Item[]
  turns: Map<string, Turn>
  requests: Map<string, Request>
  /** There are older items on the machine that have not been read. */
  hasMore: boolean
  loadingOlder: boolean
}

const PAGE = 100

/**
 * One session, opened at its newest end. It survives the connection dropping: on a new
 * connection it asks only for what it missed.
 */
export class SessionView {
  private session: Session | null = null
  private items = new Map<string, Item>()
  // Held in order between updates. Undefined means it has to be sorted again; owned means it
  // has not been handed out yet, so it can be changed in place.
  private orderedItems?: Item[]
  // Turns removed since the last snapshot: a page of history read before a removal must not
  // bring them back.
  private removedTurns = new Set<string>()
  private owned = false
  // The oldest ordinal of the unbroken run of items read from the newest end. A live update to
  // something older (a request answered long ago) lands below it and is held, not shown, so it
  // cannot pull the cursor for older pages past everything between.
  private windowStart?: number
  // Bumped by every snapshot: a page asked for before it belongs to a history that was replaced.
  private generation = 0
  private turns = new Map<string, Turn>()
  private requests = new Map<string, Request>()
  private seq = 0
  private hasMore = false
  private loadingOlder = false
  private phase: SessionSnapshot['phase'] = 'loading'
  private error?: string
  private listeners = new Set<() => void>()
  private snapshot: SessionSnapshot
  private conn?: HostConnection
  private sub = ''
  private detach: (() => void)[] = []

  constructor(readonly sessionId: string) {
    this.snapshot = this.build()
  }

  subscribe = (fn: () => void) => (this.listeners.add(fn), () => this.listeners.delete(fn))
  getSnapshot = () => this.snapshot

  private build(): SessionSnapshot {
    let items = (this.orderedItems ??= [...this.items.values()].sort(byOrdinal))
    this.owned = false
    const from = this.windowStart
    if (from !== undefined && (items[0]?.ordinal ?? from) < from) items = items.filter((i) => (i.ordinal ?? from) >= from)
    return {
      phase: this.phase,
      error: this.error,
      session: this.session,
      items,
      turns: this.turns,
      requests: this.requests,
      hasMore: this.hasMore,
      loadingOlder: this.loadingOlder,
    }
  }

  private emit() {
    this.snapshot = this.build()
    this.listeners.forEach((l) => l())
  }

  /** Follows the session on this connection, from where the last one left off. */
  attach(conn: HostConnection) {
    this.release()
    this.conn = conn
    this.detach = [
      conn.on('session.events', (p: { sub: string; events: SessionEvent[] }) => {
        if (p.sub !== this.sub) return
        for (const e of p.events) this.apply(e)
        this.emit()
      }),
      conn.on('subscription.closed', (p: { sub: string }) => {
        // This browser fell too far behind; pick up from the last event it has.
        if (p.sub === this.sub) void this.open(conn)
      }),
    ]
    void this.open(conn)
  }

  private async open(conn: HostConnection) {
    try {
      const res = await conn.call<{ sub: string; mode: 'snapshot' | 'replay'; snapshot?: Snapshot; events?: SessionEvent[] }>('session.subscribe', {
        sessionId: this.sessionId,
        after: this.seq,
      })
      if (this.conn !== conn) return void conn.call('subscription.cancel', { sub: res.sub }).catch(() => {})
      this.sub = res.sub
      if (res.mode === 'snapshot' && res.snapshot) {
        const s = res.snapshot
        const items = s.items ?? []
        this.generation++
        this.session = s.session
        this.items = new Map(items.map((i) => [i.id, i]))
        this.orderedItems = undefined
        this.windowStart = lowest(items)
        this.turns = new Map((s.turns ?? []).map((t) => [t.id, t]))
        this.removedTurns = new Set()
        this.requests = new Map((s.requests ?? []).map((r) => [r.id, r]))
        this.seq = s.seq
        this.hasMore = s.hasMore
      } else {
        for (const e of res.events ?? []) this.apply(e)
      }
      this.phase = 'live'
      this.error = undefined
    } catch (e) {
      if (this.conn !== conn || e instanceof ChannelClosed) return
      if (e instanceof RpcError && e.code === 404) this.phase = 'missing'
      else {
        this.phase = this.session ? 'live' : 'error'
        this.error = refusal(e)
      }
    }
    this.emit()
  }

  private apply(e: SessionEvent) {
    if (e.seq <= this.seq) return
    this.seq = e.seq
    switch (e.type) {
      case 'session.updated':
        this.session = e.entity
        break
      case 'session.removed':
        this.session = null
        this.phase = 'missing'
        break
      case 'turn.updated':
        this.turns = new Map(this.turns).set(e.entity.id, e.entity)
        break
      case 'turn.removed': {
        // A queued message taken back, or moved into the running turn (its item follows).
        const id: string = e.entity.id
        this.removedTurns.add(id)
        const turns = new Map(this.turns)
        turns.delete(id)
        this.turns = turns
        let gone = false
        for (const [key, item] of this.items) if (item.turnId === id) gone = this.items.delete(key) || gone
        if (gone) this.orderedItems = undefined
        break
      }
      case 'item.updated':
        this.place(e.entity)
        break
      case 'request.updated':
        this.requests = new Map(this.requests).set(e.entity.id, e.entity)
        break
    }
  }

  // Streaming updates one item many times a second. The list keeps every other item as the
  // same object and is only sorted again when an item lands somewhere other than its old place
  // or the end, so the rows that did not change are not drawn again.
  private place(item: Item) {
    const prev = this.items.get(item.id)
    this.items.set(item.id, item)
    let list = this.orderedItems
    if (!list) return
    if (!this.owned) {
      list = this.orderedItems = list.slice()
      this.owned = true
    }
    if (prev && prev.ordinal === item.ordinal) {
      const at = list.lastIndexOf(prev)
      if (at >= 0) return void (list[at] = item)
    } else if (!prev && (list.length === 0 || byOrdinal(list[list.length - 1], item) <= 0)) {
      return void list.push(item)
    }
    this.orderedItems = undefined
  }

  /** Reads the page of items before the oldest one held. */
  async older() {
    if (!this.conn || !this.hasMore || this.loadingOlder) return
    const first = this.windowStart ?? lowest([...this.items.values()])
    if (first === undefined) return
    const generation = this.generation
    this.loadingOlder = true
    this.emit()
    try {
      const page = await this.conn.call<{ items: Item[] | null; turns: Turn[] | null; requests: Request[] | null; hasMore: boolean }>('session.page', {
        sessionId: this.sessionId,
        before: first,
        limit: PAGE,
      })
      // A snapshot arrived while this was on its way: the page belongs to the history it replaced.
      if (generation !== this.generation) return
      const items = page.items ?? []
      for (const i of items) {
        if (this.items.has(i.id) || this.removedTurns.has(i.turnId ?? '')) continue
        this.items.set(i.id, i)
        this.orderedItems = undefined
      }
      const turns = new Map(this.turns)
      for (const t of page.turns ?? []) if (!turns.has(t.id) && !this.removedTurns.has(t.id)) turns.set(t.id, t)
      const requests = new Map(this.requests)
      for (const r of page.requests ?? []) if (!requests.has(r.id)) requests.set(r.id, r)
      this.turns = turns
      this.requests = requests
      this.hasMore = page.hasMore
      const reached = lowest(items)
      if (reached !== undefined && reached < first) this.windowStart = reached
      // The whole history is here: nothing held is outside the window any more.
      if (!page.hasMore) this.windowStart = lowest([...this.items.values()])
    } catch {
      // Left as it was; scrolling up again retries.
    } finally {
      this.loadingOlder = false
      this.emit()
    }
  }

  private release() {
    this.detach.forEach((f) => f())
    this.detach = []
    if (this.conn && this.sub) this.conn.call('subscription.cancel', { sub: this.sub }).catch(() => {})
    this.sub = ''
    this.conn = undefined
  }

  dispose() {
    this.release()
  }
}

const byOrdinal = (a: Item, b: Item) => (a.ordinal ?? 0) - (b.ordinal ?? 0)

/** The smallest ordinal among some items, if any has one. */
function lowest(items: Item[]): number | undefined {
  let min: number | undefined
  for (const i of items) if (Number.isFinite(i.ordinal) && (min === undefined || i.ordinal! < min)) min = i.ordinal
  return min
}
