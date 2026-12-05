import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { x25519 } from '@noble/curves/ed25519.js'
import { ChannelClosed, HostConnection, OPEN_TIMEOUT_MS, RpcError } from './connection'

// A host's error keeps its data: a 409 on request.answer says who answered first in it.
it('keeps the data of a JSON-RPC error', async () => {
  const conn = Object.create(HostConnection.prototype) as HostConnection
  const pending = new Map<string, { resolve: (v: unknown) => void; reject: (e: Error) => void }>()
  Object.assign(conn, { pending, listeners: new Map() })
  const answer = new Promise((resolve, reject) => pending.set('7', { resolve, reject }))
  const data = { resolution: { by: 'phone', decision: 'allow' } }
  ;(conn as unknown as { dispatch(m: unknown): void }).dispatch({ jsonrpc: '2.0', id: '7', error: { code: 409, message: 'already answered', data } })
  const err = await answer.catch((e) => e)
  expect(err).toBeInstanceOf(RpcError)
  expect(err).toMatchObject({ code: 409, message: 'already answered', data })
})

// A socket that does what the test tells it and nothing else: one that never answers.
class QuietSocket {
  static last: QuietSocket | undefined
  binaryType = ''
  onopen: (() => void) | null = null
  onerror: (() => void) | null = null
  onclose: (() => void) | null = null
  onmessage: ((ev: { data: ArrayBuffer }) => void) | null = null
  sent: Uint8Array[] = []
  closes = 0
  constructor(public url: string) {
    QuietSocket.last = this
  }
  send(b: Uint8Array) {
    this.sent.push(b)
  }
  close() {
    this.closes++
  }
}

describe('opening a connection', () => {
  const key = () => {
    const priv = x25519.utils.randomSecretKey()
    return { pub: x25519.getPublicKey(priv), dh: async (peer: Uint8Array) => x25519.getSharedSecret(priv, peer) }
  }
  // A real turn of the event loop, for the key work, which is not a timer; the deadline itself
  // is a faked one.
  const tick = () =>
    new Promise<void>((resolve) => {
      const channel = new MessageChannel()
      channel.port1.onmessage = () => (channel.port1.close(), resolve())
      channel.port2.postMessage(0)
    })
  const until = async (ready: () => boolean) => {
    for (let i = 0; i < 5000 && !ready(); i++) await tick()
    expect(ready()).toBe(true)
  }
  const dial = () => {
    QuietSocket.last = undefined
    const opening = HostConnection.open({ hostId: 'h1', hostKey: key().pub, identity: key(), pattern: 'KK', ticket: 't', server: 'ws://relay.invalid' })
    const settled = { error: undefined as unknown, done: false }
    opening.then(() => (settled.done = true), (e) => ((settled.error = e), (settled.done = true)))
    return { opening, settled }
  }

  beforeEach(() => {
    vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
    vi.stubGlobal('WebSocket', QuietSocket)
  })
  afterEach(() => {
    vi.useRealTimers()
    vi.unstubAllGlobals()
  })

  it('gives up on a socket that never opens, and closes it', async () => {
    const { settled } = dial()
    await until(() => !!QuietSocket.last)
    const ws = QuietSocket.last!
    vi.advanceTimersByTime(OPEN_TIMEOUT_MS - 1)
    await tick()
    expect(settled.done).toBe(false)
    vi.advanceTimersByTime(1)
    await until(() => settled.done)
    expect(settled.error).toBeInstanceOf(ChannelClosed)
    expect((settled.error as ChannelClosed).reason).toBe('timeout')
    expect(ws.closes).toBeGreaterThan(0)
    // What the socket does afterwards changes nothing and raises nothing.
    const closes = ws.closes
    ws.onopen?.()
    ws.onerror?.()
    ws.onclose?.()
    await tick()
    expect((settled.error as ChannelClosed).reason).toBe('timeout')
    expect(ws.sent).toEqual([])
    expect(ws.closes).toBe(closes)
  })

  it('gives up on a handshake that is never answered', async () => {
    const { settled } = dial()
    await until(() => !!QuietSocket.last)
    const ws = QuietSocket.last!
    ws.onopen?.()
    // The handshake's first message went out; nothing comes back.
    await until(() => ws.sent.length === 2)
    vi.advanceTimersByTime(OPEN_TIMEOUT_MS)
    await until(() => settled.done)
    expect((settled.error as ChannelClosed).reason).toBe('timeout')
    expect(ws.closes).toBeGreaterThan(0)
    ws.onmessage?.({ data: new Uint8Array([2, 0]).buffer })
    ws.onclose?.()
    await tick()
    expect((settled.error as ChannelClosed).reason).toBe('timeout')
  })

  it('still says a refused socket is offline, at once, and stops the clock', async () => {
    const { settled } = dial()
    await until(() => !!QuietSocket.last)
    const ws = QuietSocket.last!
    ws.onclose?.()
    await until(() => settled.done)
    expect((settled.error as ChannelClosed).reason).toBe('host_offline')
    const closes = ws.closes
    vi.advanceTimersByTime(OPEN_TIMEOUT_MS * 2)
    await tick()
    expect(ws.closes).toBe(closes)
    expect(vi.getTimerCount()).toBe(0)
  })
})
