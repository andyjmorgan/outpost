// One encrypted channel from this browser to one host, through the relay: the Noise handshake,
// the record layer, JSON-RPC, and the host's byte streams. It mirrors internal/securechannel
// and internal/client on the Go side, and the tests there are its contract.

import type { HostMethods } from '@wire/hostWire'
import { initiate, type CipherState, type StaticKey } from './noise'

/** A method of the host wire (wire/host.openrpc.json), with its params and result. */
export type Method = keyof HostMethods
export type Params<M extends Method> = HostMethods[M]['params']
export type Result<M extends Method> = HostMethods[M]['result']
// params may be left out only when the method takes none or does not require them.
type CallArgs<M extends Method> = undefined extends Params<M> ? [params?: Params<M>, timeoutMs?: number] : [params: Params<M>, timeoutMs?: number]

const KIND_OPEN = 1
const KIND_HANDSHAKE = 2
const KIND_TRANSPORT = 3
const KIND_CLOSE = 4

const MAX_PLAINTEXT_RECORD = 48 * 1024
const RECORD_HEADER = 5
const MAX_MESSAGE = 32 << 20
const MAX_PARTIAL = 16
const STREAM_CHUNK = 64 * 1024
// How long a socket may take to open and finish the handshake. One that never answers and never
// closes (routine after a phone suspends the page) would otherwise be waited on for ever.
export const OPEN_TIMEOUT_MS = 15000
// The most bytes in flight on a stream past the machine's last stream.ack (wire.StreamWindow).
const STREAM_WINDOW = 1024 * 1024

/** What is still to go out on one of the host's inbound streams. */
interface Outbound {
  acked: number
  sent: number
  end: number
  waiting: Uint8Array[]
  /** Send stream.eof once waiting is empty. */
  eof: boolean
}

const enc = new TextEncoder()
const dec = new TextDecoder()

export const hex = (b: Uint8Array) => Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
export const unhex = (s: string) => Uint8Array.from(s.match(/../g) ?? [], (x) => parseInt(x, 16))

function toBase64(b: Uint8Array): string {
  let s = ''
  for (let i = 0; i < b.length; i += 0x8000) s += String.fromCharCode(...b.subarray(i, i + 0x8000))
  return btoa(s)
}

function fromBase64(s: string): Uint8Array {
  const bin = atob(s)
  const out = new Uint8Array(bin.length)
  for (let i = 0; i < bin.length; i++) out[i] = bin.charCodeAt(i)
  return out
}

async function clientIdOf(pub: Uint8Array): Promise<string> {
  return hex(new Uint8Array(await crypto.subtle.digest('SHA-256', pub as BufferSource)).subarray(0, 16))
}

function prologue(pattern: string, hostId: string, clientId: string): Uint8Array {
  const out: number[] = []
  for (const f of ['outpost/1', pattern, hostId, clientId]) {
    const b = enc.encode(f)
    out.push(b.length >> 8, b.length & 0xff, ...b)
  }
  return Uint8Array.from(out)
}

/** The channel ended. `reason` is the code the host, relay or this client gave. */
export class ChannelClosed extends Error {
  constructor(public reason: string) {
    super('channel closed: ' + reason)
  }
}

/** A JSON-RPC error from the host. */
export class RpcError extends Error {
  constructor(
    public code: number,
    message: string,
    /** The error's `data`, when the host sent one (a 409's resolution, for one). */
    public data?: unknown,
  ) {
    super(message)
  }
}

/**
 * What a channel's frames travel on: one channel of the socket this browser shares between its
 * machines (API v2, relay.ts), or in the desktop app a socket of its own to the agent on this
 * computer. A frame is [kind][payload] either way.
 */
export interface Wire {
  send(frame: Uint8Array): void
  /** The next frame, in order; null once the wire has ended without a close frame. */
  next(): Promise<Uint8Array | null>
  close(): void
}

/**
 * A socket that carries one channel. Resolves once it is open. If `late` rejects first, the
 * socket is closed and that is the answer: nothing it says afterwards changes it.
 */
function socketWire(url: string, late: Promise<never>): Promise<Wire> {
  const ws = new WebSocket(url)
  ws.binaryType = 'arraybuffer'
  // Frames are queued so none is lost between the handshake and the transport loop.
  const queue: Uint8Array[] = []
  let wake: (() => void) | null = null
  let socketClosed = false
  ws.onmessage = (ev) => {
    queue.push(new Uint8Array(ev.data as ArrayBuffer))
    wake?.()
  }
  const wire: Wire = {
    send: (frame) => ws.send(frame as BufferSource),
    async next() {
      while (queue.length === 0) {
        if (socketClosed) return null
        await new Promise<void>((r) => (wake = r))
        wake = null
      }
      return queue.shift()!
    },
    close: () => ws.close(),
  }
  return new Promise<Wire>((resolve, reject) => {
    let settled = false
    ws.onopen = () => {
      if (settled) return
      settled = true
      ws.onclose = () => {
        socketClosed = true
        wake?.()
      }
      resolve(wire)
    }
    ws.onerror = () => {
      settled = true
      reject(new ChannelClosed('host_offline'))
    }
    // Some browsers close a refused socket without an error event; without this the dial
    // would wait for ever.
    ws.onclose = () => {
      settled = true
      socketClosed = true
      reject(new ChannelClosed('host_offline'))
    }
    late.catch((e) => {
      if (settled) return
      settled = true
      socketClosed = true
      reject(e)
      ws.close()
    })
  })
}

export interface OpenOptions {
  hostId: string
  hostKey: Uint8Array
  identity: StaticKey
  pattern: 'IK' | 'KK'
  /**
   * In the desktop app: reach the host agent on this computer through the app (/desktop/host),
   * not the relay. The channel is the same one, handshake and all; only the path differs.
   */
  local?: boolean
  /** A channel already dialled on the shared socket (API v2). Wins over local. */
  wire?: Wire
  /** Base ws(s) URL of the server; defaults to this page's origin. */
  server?: string
}

// onError is told why a stream failed (the host's stream.error) just before onEnd; a stream that
// simply finished only gets onEnd.
type StreamSink = { onData: (bytes: Uint8Array) => void; onEnd: () => void; onError?: (message: string) => void }

export class HostConnection {
  closedReason: string | null = null
  handshakeMs = 0

  private nextMsgId = 0
  private pending = new Map<string, { resolve: (v: any) => void; reject: (e: Error) => void }>()
  private partial = new Map<number, Uint8Array[]>()
  private streams = new Map<number, StreamSink>()
  private early = new Map<number, { chunks: Uint8Array[]; ended: boolean; error?: string }>()
  private listeners = new Map<string, Set<(params: any) => void>>()
  private closeListeners = new Set<(reason: string) => void>()
  // Streams this side writes: what the machine has acknowledged, what has been sent, and what
  // waits for the window to open.
  private outbound = new Map<number, Outbound>()
  private ackWatchers = new Map<number, (acked: number) => void>()

  private constructor(
    private wire: Wire,
    private tx: CipherState,
    private rx: CipherState,
  ) {}

  static async open(o: OpenOptions): Promise<HostConnection> {
    const started = performance.now()
    const clientId = await clientIdOf(o.identity.pub)
    const base = () => o.server ?? location.origin.replace(/^http/, 'ws')
    // A socket of its own has until the deadline to open and finish the handshake. Past it the
    // socket is closed and whatever is being waited on is let go; every wait settles once, so a
    // socket event that arrives late changes nothing. A channel of the shared socket is bounded
    // where it was dialled (relay.ts: a machine that does not answer is closed as host_offline).
    let timedOut = false
    let giveUp = () => {}
    const late = new Promise<never>((_, reject) => (giveUp = () => reject(new ChannelClosed('timeout'))))
    late.catch(() => {})
    const deadline = o.wire
      ? undefined
      : setTimeout(() => {
          timedOut = true
          giveUp()
        }, OPEN_TIMEOUT_MS)
    let wire: Wire
    try {
      if (!o.wire && !o.local) throw new Error('HostConnection.open needs a wire or local')
      wire = o.wire ?? (await socketWire(`${base()}/desktop/host`, late))
    } catch (e) {
      clearTimeout(deadline)
      throw e
    }
    const next = () => wire.next()
    const frame = (kind: number, payload: Uint8Array) => {
      const b = new Uint8Array(1 + payload.length)
      b[0] = kind
      b.set(payload, 1)
      wire.send(b)
    }
    try {
      const hs = await initiate({ pattern: o.pattern, s: o.identity, rs: o.hostKey, prologue: prologue(o.pattern, o.hostId, clientId) })
      if (timedOut) throw new ChannelClosed('timeout')
      frame(KIND_OPEN, enc.encode(JSON.stringify({ v: 1, clientId, pattern: o.pattern })))
      frame(KIND_HANDSHAKE, hs.message)
      const reply = await Promise.race([next(), late])
      if (!reply) throw new ChannelClosed('socket_closed')
      if (reply[0] === KIND_CLOSE) throw new ChannelClosed(dec.decode(reply.subarray(1)))
      if (reply[0] !== KIND_HANDSHAKE) throw new ChannelClosed('protocol_error')
      let keys
      try {
        keys = await hs.finish(reply.subarray(1))
      } catch {
        // The far end is not the host this browser pinned.
        throw new ChannelClosed('host_key_mismatch')
      }
      if (timedOut) throw new ChannelClosed('timeout')
      const c = new HostConnection(wire, keys.tx, keys.rx)
      c.handshakeMs = performance.now() - started
      void c.pump(next)
      return c
    } catch (e) {
      wire.close()
      throw e
    } finally {
      clearTimeout(deadline)
    }
  }

  private async pump(next: () => Promise<Uint8Array | null>) {
    for (;;) {
      const f = await next()
      if (!f) return this.fail('socket_closed')
      if (f[0] === KIND_CLOSE) return this.fail(dec.decode(f.subarray(1)) || 'closed')
      if (f[0] !== KIND_TRANSPORT) return this.fail('protocol_error')
      let pt: Uint8Array
      try {
        pt = this.rx.decrypt(f.subarray(1))
      } catch {
        // Never skip a bad record and carry on: the channel is finished.
        return this.fail('decrypt_failed')
      }
      if (pt.length <= RECORD_HEADER) return this.fail('protocol_error')
      const id = new DataView(pt.buffer, pt.byteOffset).getUint32(0)
      let parts = this.partial.get(id)
      if (!parts) {
        if (this.partial.size >= MAX_PARTIAL) return this.fail('protocol_error')
        this.partial.set(id, (parts = []))
      }
      parts.push(pt.subarray(RECORD_HEADER))
      const size = parts.reduce((n, p) => n + p.length, 0)
      if (size > MAX_MESSAGE) return this.fail('protocol_error')
      if ((pt[4] & 1) === 0) continue
      this.partial.delete(id)
      const msg = new Uint8Array(size)
      let off = 0
      for (const p of parts) {
        msg.set(p, off)
        off += p.length
      }
      try {
        this.dispatch(JSON.parse(dec.decode(msg)))
      } catch (e) {
        console.error('outpost: bad message from host', e)
      }
    }
  }

  private dispatch(m: any) {
    if (m.method === undefined) {
      const p = this.pending.get(m.id)
      if (!p) return
      this.pending.delete(m.id)
      if (m.error) p.reject(new RpcError(m.error.code, m.error.message, m.error.data))
      else p.resolve(m.result)
      return
    }
    switch (m.method) {
      case 'stream.data': {
        const bytes = fromBase64(m.params.data)
        const sink = this.streams.get(m.params.channel)
        if (sink) sink.onData(bytes)
        else this.earlyFor(m.params.channel).chunks.push(bytes)
        this.notify('stream.ack', { channel: m.params.channel, offset: m.params.offset + bytes.length })
        return
      }
      case 'stream.eof':
      case 'stream.error': {
        const sink = this.streams.get(m.params.channel)
        const error = m.method === 'stream.error' ? String(m.params.message ?? 'stream failed') : undefined
        this.outbound.delete(m.params.channel)
        if (sink) {
          if (error !== undefined) sink.onError?.(error)
          sink.onEnd()
        } else {
          const early = this.earlyFor(m.params.channel)
          early.ended = true
          early.error = error
        }
        return
      }
      case 'stream.ack': {
        const o = this.outbound.get(m.params.channel)
        if (o && m.params.offset > o.acked) {
          o.acked = m.params.offset
          this.ackWatchers.get(m.params.channel)?.(o.acked)
          this.flushStream(m.params.channel, o)
        }
        return
      }
    }
    this.listeners.get(m.method)?.forEach((fn) => fn(m.params))
  }

  // Data can arrive before the caller has seen the result that names the channel.
  private earlyFor(channel: number) {
    let e = this.early.get(channel)
    if (!e) this.early.set(channel, (e = { chunks: [], ended: false }))
    return e
  }

  private fail(reason: string) {
    if (this.closedReason !== null) return
    this.closedReason = reason
    this.wire.close()
    this.outbound.clear()
    for (const p of this.pending.values()) p.reject(new ChannelClosed(reason))
    this.pending.clear()
    for (const s of this.streams.values()) s.onEnd()
    this.closeListeners.forEach((fn) => fn(reason))
  }

  private send(message: unknown) {
    if (this.closedReason !== null) throw new ChannelClosed(this.closedReason)
    const msg = enc.encode(JSON.stringify(message))
    if (msg.length > MAX_MESSAGE) throw new Error('message too large')
    const id = this.nextMsgId++
    const chunk = MAX_PLAINTEXT_RECORD - RECORD_HEADER
    for (let off = 0; off < msg.length; off += chunk) {
      const data = msg.subarray(off, off + chunk)
      const pt = new Uint8Array(RECORD_HEADER + data.length)
      new DataView(pt.buffer).setUint32(0, id)
      pt[4] = off + chunk >= msg.length ? 1 : 0
      pt.set(data, RECORD_HEADER)
      const ct = this.tx.encrypt(pt)
      const f = new Uint8Array(1 + ct.length)
      f[0] = KIND_TRANSPORT
      f.set(ct, 1)
      this.wire.send(f)
    }
  }

  notify<M extends Method>(method: M, params: Params<M>) {
    try {
      this.send({ jsonrpc: '2.0', method, params })
    } catch {
      // The channel is gone; whoever is waiting on it has already been told.
    }
  }

  /** Calls a method; its params and result are the wire's. */
  call<M extends Method>(method: M, ...args: CallArgs<M>): Promise<Result<M>>
  call(method: string, params?: unknown, timeoutMs = 30000): Promise<unknown> {
    const id = `${method}:${crypto.randomUUID()}`
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        this.pending.delete(id)
        reject(new Error(`${method} timed out`))
      }, timeoutMs)
      this.pending.set(id, {
        resolve: (v) => (clearTimeout(timer), resolve(v)),
        reject: (e) => (clearTimeout(timer), reject(e)),
      })
      try {
        this.send({ jsonrpc: '2.0', id, method, params })
      } catch (e) {
        this.pending.delete(id)
        clearTimeout(timer)
        reject(e as Error)
      }
    })
  }

  /** Receive one of the host's streams (a process's stdout, say). Returns an unsubscribe. */
  readStream(channel: number, sink: StreamSink): () => void {
    this.streams.set(channel, sink)
    const early = this.early.get(channel)
    if (early) {
      this.early.delete(channel)
      early.chunks.forEach((c) => sink.onData(c))
      if (early.error !== undefined) sink.onError?.(early.error)
      if (early.ended) sink.onEnd()
    }
    return () => this.streams.delete(channel)
  }

  /**
   * Send bytes on one of the host's inbound streams (stdin) starting at `offset`. Returns the
   * offset for the next write at once; the bytes go out as the machine acknowledges earlier
   * ones, never more than 1 MiB ahead, so a large paste cannot overrun the machine or the relay.
   */
  writeStream(channel: number, offset: number, bytes: Uint8Array): number {
    let o = this.outbound.get(channel)
    if (!o || o.end !== offset) this.outbound.set(channel, (o = { acked: offset, sent: offset, end: offset, waiting: [], eof: false }))
    for (let off = 0; off < bytes.length; off += STREAM_CHUNK) o.waiting.push(bytes.slice(off, off + STREAM_CHUNK))
    o.end += bytes.length
    this.flushStream(channel, o)
    return o.end
  }

  /**
   * Ends one of the host's inbound streams once everything written to it has gone out: the
   * stream.eof waits behind the data still held back by the window.
   */
  endStream(channel: number, offset: number) {
    let o = this.outbound.get(channel)
    if (!o || o.end !== offset) this.outbound.set(channel, (o = { acked: offset, sent: offset, end: offset, waiting: [], eof: false }))
    o.eof = true
    this.flushStream(channel, o)
  }

  /** Calls fn with the offset the machine has acknowledged on an outbound stream, as it grows. */
  onStreamAck(channel: number, fn: (acked: number) => void): () => void {
    this.ackWatchers.set(channel, fn)
    return () => {
      if (this.ackWatchers.get(channel) === fn) this.ackWatchers.delete(channel)
    }
  }

  private flushStream(channel: number, o: Outbound) {
    while (o.waiting.length > 0 && o.sent + o.waiting[0].length - o.acked <= STREAM_WINDOW) {
      const part = o.waiting.shift()!
      this.notify('stream.data', { channel, offset: o.sent, data: toBase64(part) })
      o.sent += part.length
    }
    if (o.eof && o.waiting.length === 0) {
      o.eof = false
      this.notify('stream.eof', { channel, offset: o.sent })
    }
  }

  /** Listens for a notification from the host; fn gets its params. */
  on<M extends Method>(method: M, fn: (params: Params<M>) => void): () => void
  on(method: string, fn: (params: any) => void): () => void {
    let set = this.listeners.get(method)
    if (!set) this.listeners.set(method, (set = new Set()))
    set.add(fn)
    return () => set.delete(fn)
  }

  onClose(fn: (reason: string) => void): () => void {
    this.closeListeners.add(fn)
    return () => this.closeListeners.delete(fn)
  }

  close() {
    try {
      this.wire.send(Uint8Array.of(KIND_CLOSE))
    } catch {
      // already closed
    }
    this.fail('local_close')
  }
}
