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

const enc = new TextEncoder()
const dec = new TextDecoder()

const hex = (b: Uint8Array) => Array.from(b, (x) => x.toString(16).padStart(2, '0')).join('')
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

export interface OpenOptions {
  hostId: string
  hostKey: Uint8Array
  identity: StaticKey
  pattern: 'IK' | 'KK'
  /** Single-use ticket from POST /api/v1/ws-ticket, for a channel through the relay. */
  ticket?: string
  /**
   * In the desktop app: reach the host agent on this computer through the app (/desktop/host),
   * not the relay. The channel is the same one, handshake and all; only the path differs.
   */
  local?: boolean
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

  private constructor(
    private ws: WebSocket,
    private tx: CipherState,
    private rx: CipherState,
  ) {}

  static async open(o: OpenOptions): Promise<HostConnection> {
    const started = performance.now()
    const clientId = await clientIdOf(o.identity.pub)
    const base = o.server ?? location.origin.replace(/^http/, 'ws')
    const ws = new WebSocket(
      o.local
        ? `${base}/desktop/host`
        : `${base}/api/v1/clients/connect?host=${encodeURIComponent(o.hostId)}&ticket=${encodeURIComponent(o.ticket ?? '')}`,
    )
    ws.binaryType = 'arraybuffer'

    // Frames are queued so none is lost between the handshake and the transport loop.
    const queue: Uint8Array[] = []
    let wake: (() => void) | null = null
    let socketClosed = false
    ws.onmessage = (ev) => {
      queue.push(new Uint8Array(ev.data as ArrayBuffer))
      wake?.()
    }
    const next = async (): Promise<Uint8Array | null> => {
      while (queue.length === 0) {
        if (socketClosed) return null
        await new Promise<void>((r) => (wake = r))
        wake = null
      }
      return queue.shift()!
    }
    const frame = (kind: number, payload: Uint8Array) => {
      const b = new Uint8Array(1 + payload.length)
      b[0] = kind
      b.set(payload, 1)
      ws.send(b)
    }
    // Past the deadline the socket is closed and whatever is being waited on is let go. Every
    // wait below settles once, so a socket event that arrives late changes nothing.
    let timedOut = false
    let giveUp = () => {}
    const deadline = setTimeout(() => {
      timedOut = true
      socketClosed = true
      giveUp()
      wake?.()
      ws.close()
    }, OPEN_TIMEOUT_MS)
    try {
      await new Promise<void>((resolve, reject) => {
        giveUp = () => reject(new ChannelClosed('timeout'))
        ws.onopen = () => resolve()
        ws.onerror = () => reject(new ChannelClosed('host_offline'))
        // Some browsers close a refused socket without an error event; without this the dial
        // would wait for ever.
        ws.onclose = () => {
          socketClosed = true
          reject(new ChannelClosed('host_offline'))
        }
      })
      ws.onclose = () => {
        socketClosed = true
        wake?.()
      }
      const hs = await initiate({ pattern: o.pattern, s: o.identity, rs: o.hostKey, prologue: prologue(o.pattern, o.hostId, clientId) })
      if (timedOut) throw new ChannelClosed('timeout')
      frame(KIND_OPEN, enc.encode(JSON.stringify({ v: 1, clientId, pattern: o.pattern })))
      frame(KIND_HANDSHAKE, hs.message)
      const reply = await next()
      if (timedOut) throw new ChannelClosed('timeout')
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
      const c = new HostConnection(ws, keys.tx, keys.rx)
      c.handshakeMs = performance.now() - started
      void c.pump(next)
      return c
    } catch (e) {
      ws.close()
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
      case 'stream.ack':
        return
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
    this.ws.close()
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
      this.ws.send(f)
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

  /** Send bytes on one of the host's inbound streams (stdin) starting at `offset`. */
  writeStream(channel: number, offset: number, bytes: Uint8Array): number {
    for (let off = 0; off < bytes.length; off += STREAM_CHUNK) {
      const part = bytes.subarray(off, off + STREAM_CHUNK)
      this.notify('stream.data', { channel, offset: offset + off, data: toBase64(part) })
    }
    return offset + bytes.length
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
      this.ws.send(Uint8Array.of(KIND_CLOSE))
    } catch {
      // already closed
    }
    this.fail('local_close')
  }
}
