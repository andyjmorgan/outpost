// The one socket this browser shares between its machines (API v2, docs/contract.md section 14). Each
// machine is reached on a channel of it, and a channel carries the frames HostConnection speaks.
// When no socket can be had, a dial fails as host_offline and the caller's recovery tries again.

import { api } from '../auth'
import { ChannelClosed, type Wire } from './connection'

const KIND_CLOSE = 4
const KIND_DIAL = 5

const MOVED = 'relay_moved'
/** The relay's close code for "this process stopped and you had not moved". */
const GOING_AWAY = 4411

const enc = new TextEncoder()
const dec = new TextDecoder()

// Timings, in milliseconds. A test shortens them.
export const timing = {
  /** How long the relay has to say relay.hello on a new socket. */
  hello: 8000,
  /** How long a dial may go unanswered before the socket itself is checked. */
  dial: 8000,
  /** How long a machine has to answer a dial before it is taken for unreachable. */
  answer: 30000,
  /** How long the relay has to answer relay.ping. */
  ping: 4000,
  /** Waits between tries at opening the socket. */
  retry: [0, 300, 900],
}

interface Channel {
  queue: Uint8Array[]
  wake: (() => void) | null
  /** No more frames will be sent or taken on it. */
  ended: boolean
  /** The machine has answered on it, so the relay did carry the dial. */
  answered: boolean
  hostId: string
}

interface Socket {
  ws: WebSocket
  channels: Map<number, Channel>
  /** The last channel number used. Numbers only go up on a socket and are never reused. */
  last: number
  /** For each machine, dials in a row refused with relay_moved before it answered. */
  refused: Map<string, number>
  /** No new dials: the process behind it is stopping, or the socket is gone. */
  retired: boolean
  pings: Map<number, () => void>
  nextPing: number
}

let current: Promise<Socket> | undefined
/** Sockets opened so far, so a reconnect can be told from the first. */
let opened = 0

const groupWatchers = new Set<() => void>()

/**
 * Calls fn when the relay says the account's groups changed somewhere (relay.groups), and when
 * a socket opens after an earlier one: a notice may have been missed while there was none.
 */
export function onGroupsChanged(fn: () => void): () => void {
  groupWatchers.add(fn)
  return () => groupWatchers.delete(fn)
}

function groupsChanged() {
  groupWatchers.forEach((fn) => fn())
}

const closeFrame = (reason: string) => {
  const r = enc.encode(reason)
  const f = new Uint8Array(1 + r.length)
  f[0] = KIND_CLOSE
  f.set(r, 1)
  return f
}

function put(s: Socket, channel: number, frame: Uint8Array) {
  if (s.ws.readyState !== WebSocket.OPEN) return
  const b = new Uint8Array(4 + frame.length)
  new DataView(b.buffer).setUint32(0, channel)
  b.set(frame, 4)
  s.ws.send(b)
}

function deliver(c: Channel, frame: Uint8Array) {
  c.queue.push(frame)
  c.wake?.()
}

/**
 * Ends every channel on a socket with the reason given, as if the relay had closed each, and
 * lets the socket go. The next dial opens a new one.
 */
function retire(s: Socket, reason: string) {
  if (!s.retired) {
    s.retired = true
    if (current === promises.get(s)) current = undefined
  }
  for (const [id, c] of s.channels) {
    c.ended = true
    put(s, id, Uint8Array.of(KIND_CLOSE))
    deliver(c, closeFrame(reason))
  }
  s.channels.clear()
  for (const done of s.pings.values()) done()
  s.pings.clear()
  try {
    s.ws.close()
  } catch {
    // already closed
  }
}

const promises = new WeakMap<Socket, Promise<Socket>>()

function onBinary(s: Socket, data: Uint8Array) {
  if (data.length < 5) return
  const id = new DataView(data.buffer, data.byteOffset).getUint32(0)
  const c = s.channels.get(id)
  // A frame for a channel that has ended is ignored, as the contract says.
  if (!c) return
  const frame = data.subarray(4)
  if (frame[0] !== KIND_CLOSE) {
    c.answered = true
    s.refused.delete(c.hostId)
    return deliver(c, frame)
  }
  c.ended = true
  s.channels.delete(id)
  deliver(c, frame)
  // One refusal can be a machine that moved as it was dialled. A second in a row means this
  // process is stopping: dial on a new socket, not again and again on this one.
  if (c.answered || dec.decode(frame.subarray(1)) !== MOVED) return
  const refused = (s.refused.get(c.hostId) ?? 0) + 1
  s.refused.set(c.hostId, refused)
  if (refused >= 2) retire(s, MOVED)
}

function onText(s: Socket, text: string) {
  let m: { id?: number; method?: string }
  try {
    m = JSON.parse(text)
  } catch {
    return
  }
  // The process behind this socket is about to stop. Each machine is dialled again on a new
  // socket, which lands at a process that is staying; the pages keep what they show meanwhile.
  if (m.method === 'relay.relocate') return retire(s, MOVED)
  if (m.method === 'relay.groups') return groupsChanged()
  if (m.method === undefined && typeof m.id === 'number') {
    s.pings.get(m.id)?.()
    s.pings.delete(m.id)
  }
}

/** A short-lived, single-use ticket for one socket, so the sign-in token never goes in a URL. */
async function ticket(): Promise<string> {
  const res = await api('/api/v2/ws-ticket', { method: 'POST', headers: { 'X-Outpost-Client': 'browser' } })
  // No relay behind the server to take the socket, or one that is not up yet.
  if (res.status === 404) throw new ChannelClosed('host_offline')
  if (!res.ok) throw new ChannelClosed(res.status === 401 ? 'signed_out' : 'server_error')
  return (await res.json()).ticket
}

/** One try at a socket: resolves once the relay has said relay.hello, or null if it did not. */
function attempt(url: string): Promise<Socket | null> {
  return new Promise((resolve) => {
    const ws = new WebSocket(url)
    ws.binaryType = 'arraybuffer'
    const s: Socket = { ws, channels: new Map(), last: 0, refused: new Map(), retired: false, pings: new Map(), nextPing: 1 }
    let greeted = false
    // The attempt fails when the time is up, not when the browser gets round to closing: a
    // socket whose network has gone can take a minute to say it is closed.
    const timer = setTimeout(() => {
      resolve(null)
      ws.close()
    }, timing.hello)
    ws.onmessage = (ev) => {
      if (typeof ev.data !== 'string') return onBinary(s, new Uint8Array(ev.data as ArrayBuffer))
      if (!greeted) {
        if (ws.readyState !== WebSocket.OPEN) return
        greeted = true
        clearTimeout(timer)
        resolve(s)
        // Nothing but relay.hello comes first; anything else in it is for a later version.
        return
      }
      onText(s, ev.data)
    }
    ws.onclose = (ev) => {
      clearTimeout(timer)
      if (!greeted) return resolve(null)
      retire(s, ev.code === GOING_AWAY ? MOVED : 'socket_closed')
    }
  })
}

async function openSocket(): Promise<Socket> {
  const base = location.origin.replace(/^http/, 'ws')
  for (const wait of timing.retry) {
    if (wait) await new Promise((r) => setTimeout(r, wait))
    // A browser cannot tell a spent ticket (401) from a process that is restarting (503), so
    // each try has a ticket of its own.
    const t = await ticket()
    const s = await attempt(`${base}/api/v2/clients/connect?ticket=${encodeURIComponent(t)}`)
    if (s) return s
  }
  // Every try failed. The machines are out of reach for now; recovery dials again later.
  throw new ChannelClosed('host_offline')
}

function socket(): Promise<Socket> {
  if (current) return current
  const opening: Promise<Socket> = openSocket().then(
    (s) => {
      promises.set(s, opening)
      if (opened++ > 0) groupsChanged()
      // It can have been retired already: relay.relocate straight after relay.hello.
      if (s.retired && current === opening) current = undefined
      return s
    },
    (e) => {
      if (current === opening) current = undefined
      throw e
    },
  )
  current = opening
  return opening
}

/** Asks the relay whether a socket is alive, and gives the socket up if it does not say. */
function check(s: Socket) {
  // One at a time: the relay answers only so many at once, and one answer says enough.
  if (s.retired || s.pings.size > 0) return
  const id = s.nextPing++
  const timer = setTimeout(() => {
    if (s.pings.delete(id)) retire(s, 'socket_closed')
  }, timing.ping)
  s.pings.set(id, () => clearTimeout(timer))
  try {
    s.ws.send(JSON.stringify({ jsonrpc: '2.0', id, method: 'relay.ping' }))
  } catch {
    // The close that follows retires it.
  }
}

/**
 * Checks the shared socket after the page was in the background or off the network: a socket
 * can look open long after it stopped carrying anything.
 */
export function checkRelay() {
  void current?.then((s) => check(s), () => {})
}

/**
 * Dials a machine on the shared socket, opening the socket first if there is none. Fails as
 * host_offline when no socket can be opened.
 */
export async function relayWire(hostId: string): Promise<Wire> {
  let s = await socket()
  // Retired between being opened and being used: one more, and that one is new.
  if (s.retired) s = await socket()
  if (s.retired) throw new ChannelClosed(MOVED)

  const sock = s
  const id = ++sock.last
  const c: Channel = { queue: [], wake: null, ended: false, answered: false, hostId }
  sock.channels.set(id, c)
  const dial = enc.encode(JSON.stringify({ host: hostId }))
  const f = new Uint8Array(1 + dial.length)
  f[0] = KIND_DIAL
  f.set(dial, 1)
  put(sock, id, f)
  // A dial has no answer of its own. If the machine's reply does not come, find out whether
  // the socket is still there before waiting any longer.
  setTimeout(() => !c.answered && !c.ended && check(sock), timing.dial)
  // The socket is alive and the machine still has not answered: do not wait for ever.
  setTimeout(() => {
    if (c.answered || c.ended) return
    put(sock, id, Uint8Array.of(KIND_CLOSE))
    c.ended = true
    sock.channels.delete(id)
    deliver(c, closeFrame('host_offline'))
  }, timing.answer)

  const end = () => {
    c.ended = true
    sock.channels.delete(id)
    c.wake?.()
  }
  return {
    send(frame) {
      if (c.ended) return
      put(sock, id, frame)
      if (frame[0] === KIND_CLOSE) end()
    },
    async next() {
      while (c.queue.length === 0) {
        if (c.ended) return null
        await new Promise<void>((r) => (c.wake = r))
        c.wake = null
      }
      return c.queue.shift()!
    },
    close() {
      if (c.ended) return
      put(sock, id, Uint8Array.of(KIND_CLOSE))
      end()
    },
  }
}
