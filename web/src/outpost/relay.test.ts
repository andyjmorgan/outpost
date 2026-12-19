import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import { api } from '../auth'
import { HostConnection, type Wire } from './connection'

vi.mock('../auth', () => ({ api: vi.fn() }))

const dec = new TextDecoder()
const enc = new TextEncoder()

// A stand-in for the browser's WebSocket, driven by the test as the relay.
class FakeSocket {
  static OPEN = 1
  static all: FakeSocket[] = []
  readyState = 1
  binaryType = ''
  sent: (Uint8Array | string)[] = []
  onmessage: ((ev: { data: unknown }) => void) | null = null
  onclose: ((ev: { code: number }) => void) | null = null
  constructor(public url: string) {
    FakeSocket.all.push(this)
  }
  send(data: Uint8Array | string) {
    this.sent.push(data)
  }
  close(code = 1000) {
    if (this.readyState === 3) return
    this.readyState = 3
    this.onclose?.({ code })
  }
  // From the relay.
  text(m: unknown) {
    this.onmessage?.({ data: JSON.stringify(m) })
  }
  hello() {
    this.text({ jsonrpc: '2.0', method: 'relay.hello', params: { protocol: 1, maxChannels: 64 } })
  }
  frame(channel: number, kind: number, payload = '') {
    const p = enc.encode(payload)
    const b = new Uint8Array(5 + p.length)
    new DataView(b.buffer).setUint32(0, channel)
    b[4] = kind
    b.set(p, 5)
    this.onmessage?.({ data: b.buffer })
  }
  /** Binary frames the page sent, as [channel, kind, payload]. */
  frames() {
    return this.sent.filter((d): d is Uint8Array => typeof d !== 'string').map((d) => [new DataView(d.buffer).getUint32(0), d[4], dec.decode(d.subarray(5))] as const)
  }
}

let ticketStatus: number

beforeEach(() => {
  FakeSocket.all = []
  ticketStatus = 200
  vi.stubGlobal('WebSocket', FakeSocket)
  vi.stubGlobal('location', { origin: 'https://outpost.example' })
  vi.mocked(api).mockImplementation(async () => (ticketStatus === 200 ? Response.json({ ticket: 't' + FakeSocket.all.length }) : new Response(null, { status: ticketStatus })))
})

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
  vi.clearAllMocks()
  vi.resetModules()
})

const tick = () => new Promise((r) => setTimeout(r, 0))
async function until(what: () => boolean) {
  for (let i = 0; i < 200 && !what(); i++) await tick()
  if (!what()) throw new Error('never happened')
}

/** Dials a machine, answering relay.hello on a socket that is new. */
async function dial(relayWire: (hostId: string) => Promise<Wire>, hostId: string) {
  const before = FakeSocket.all.length
  const wire = relayWire(hostId)
  if (before === 0 || FakeSocket.all[before - 1].readyState !== 1) {
    await until(() => FakeSocket.all.length > before)
    FakeSocket.all[before].hello()
  }
  return await wire
}

const reason = (f: Uint8Array | null) => (f && f[0] === 4 ? dec.decode(f.subarray(1)) : undefined)

it('reaches two machines on one socket, each on a channel of its own', async () => {
  const { relayWire } = await import('./relay')
  const a = await dial(relayWire, 'alpha')
  const b = await dial(relayWire, 'beta')
  expect(FakeSocket.all).toHaveLength(1)
  const ws = FakeSocket.all[0]
  expect(ws.url).toBe('wss://outpost.example/api/v2/clients/connect?ticket=t0')
  expect(ws.frames()).toEqual([
    [1, 5, '{"host":"alpha"}'],
    [2, 5, '{"host":"beta"}'],
  ])

  a.send(Uint8Array.of(1, 65))
  b.send(Uint8Array.of(2, 66))
  expect(ws.frames().slice(2)).toEqual([
    [1, 1, 'A'],
    [2, 2, 'B'],
  ])
  ws.frame(2, 2, 'to beta')
  ws.frame(1, 2, 'to alpha')
  expect(dec.decode((await a.next())!.subarray(1))).toBe('to alpha')
  expect(dec.decode((await b.next())!.subarray(1))).toBe('to beta')
})

it('ends only the channel the relay closes, and never reuses its number', async () => {
  const { relayWire } = await import('./relay')
  const a = await dial(relayWire, 'alpha')
  const b = await dial(relayWire, 'beta')
  const ws = FakeSocket.all[0]
  ws.frame(1, 4, 'host_gone')
  expect(reason(await a.next())).toBe('host_gone')
  expect(await a.next()).toBeNull()
  // Nothing more is sent on a channel that has ended, not even its close.
  a.send(Uint8Array.of(3, 1))
  a.close()
  expect(ws.frames().filter(([ch]) => ch === 1)).toHaveLength(1)

  ws.frame(2, 2, 'still here')
  expect((await b.next())![0]).toBe(2)
  await dial(relayWire, 'alpha')
  expect(ws.frames().at(-1)).toEqual([3, 5, '{"host":"alpha"}'])
  expect(FakeSocket.all).toHaveLength(1)
})

it('tells the relay when the page closes a channel, once', async () => {
  const { relayWire } = await import('./relay')
  const a = await dial(relayWire, 'alpha')
  const ws = FakeSocket.all[0]
  // HostConnection.close sends the close frame itself and then closes the wire.
  a.send(Uint8Array.of(4))
  a.close()
  expect(ws.frames().filter(([, kind]) => kind === 4)).toEqual([[1, 4, '']])
  expect(await a.next()).toBeNull()
  // A late frame from the machine for it is ignored.
  ws.frame(1, 3, 'late')
})

it('moves every machine to a new socket when the relay says it is stopping', async () => {
  const { relayWire } = await import('./relay')
  const a = await dial(relayWire, 'alpha')
  const b = await dial(relayWire, 'beta')
  const old = FakeSocket.all[0]
  old.frame(1, 2, 'answered')
  await a.next()
  old.text({ jsonrpc: '2.0', method: 'relay.relocate', params: { withinSeconds: 30 } })
  expect(reason(await a.next())).toBe('relay_moved')
  expect(reason(await b.next())).toBe('relay_moved')
  expect(old.readyState).toBe(3)

  await dial(relayWire, 'alpha')
  await dial(relayWire, 'beta')
  expect(FakeSocket.all).toHaveLength(2)
  expect(FakeSocket.all[1].frames()).toEqual([
    [1, 5, '{"host":"alpha"}'],
    [2, 5, '{"host":"beta"}'],
  ])
})

it('takes a socket closed with 4411 for a move, and any other close for a drop', async () => {
  const { relayWire } = await import('./relay')
  const a = await dial(relayWire, 'alpha')
  FakeSocket.all[0].close(4411)
  expect(reason(await a.next())).toBe('relay_moved')
  const b = await dial(relayWire, 'alpha')
  FakeSocket.all[1].close(1006)
  expect(reason(await b.next())).toBe('socket_closed')
})

it('stops dialling on a socket that refuses twice with relay_moved', async () => {
  const { relayWire } = await import('./relay')
  const other = await dial(relayWire, 'beta')
  const ws = FakeSocket.all[0]
  ws.frame(1, 2, 'answered')
  await other.next()

  const first = await dial(relayWire, 'alpha')
  ws.frame(2, 4, 'relay_moved')
  expect(reason(await first.next())).toBe('relay_moved')
  // One refusal can be the machine moving, and another machine's refusal is its own affair:
  // the next dial is on the same socket.
  const third = await dial(relayWire, 'gamma')
  ws.frame(3, 4, 'relay_moved')
  expect(reason(await third.next())).toBe('relay_moved')
  const second = await dial(relayWire, 'alpha')
  expect(FakeSocket.all).toHaveLength(1)
  ws.frame(4, 4, 'relay_moved')
  expect(reason(await second.next())).toBe('relay_moved')
  // Two in a row: the process is stopping, and the machine that was fine moves with the rest.
  expect(reason(await other.next())).toBe('relay_moved')
  await dial(relayWire, 'alpha')
  expect(FakeSocket.all).toHaveLength(2)
})

it('gives up a socket the relay no longer answers on', async () => {
  const { relayWire, checkRelay, timing } = await import('./relay')
  timing.ping = 20
  const a = await dial(relayWire, 'alpha')
  const ws = FakeSocket.all[0]
  checkRelay()
  await until(() => ws.sent.some((d) => typeof d === 'string'))
  const ping = JSON.parse(ws.sent.find((d): d is string => typeof d === 'string')!)
  expect(ping.method).toBe('relay.ping')
  ws.text({ jsonrpc: '2.0', id: ping.id, result: {} })
  await new Promise((r) => setTimeout(r, 40))
  expect(ws.readyState).toBe(1)

  checkRelay()
  await new Promise((r) => setTimeout(r, 40))
  expect(reason(await a.next())).toBe('socket_closed')
  expect(ws.readyState).toBe(3)
})

it('checks the socket when a dial goes unanswered', async () => {
  const { relayWire, timing } = await import('./relay')
  timing.dial = 10
  timing.ping = 10
  const a = await dial(relayWire, 'alpha')
  expect(reason(await a.next())).toBe('socket_closed')
})

it('tries again with a new ticket when the socket does not open', async () => {
  const { relayWire, timing } = await import('./relay')
  timing.retry = [0, 1, 1]
  const wire = relayWire('alpha')
  await until(() => FakeSocket.all.length === 1)
  FakeSocket.all[0].close(1006)
  await until(() => FakeSocket.all.length === 2)
  expect(FakeSocket.all[1].url).toContain('ticket=t1')
  FakeSocket.all[1].hello()
  expect(await wire).toBeDefined()
})

// The browser cannot see why an upgrade failed. Recovery in hosts.ts dials again later, as for
// any machine that is out of reach.
it('fails the dial as host_offline when no shared socket opens, and tries afresh next time', async () => {
  const { relayWire, timing } = await import('./relay')
  timing.retry = [0, 1]
  const wire = relayWire('alpha')
  await until(() => FakeSocket.all.length === 1)
  FakeSocket.all[0].close(1006)
  await until(() => FakeSocket.all.length === 2)
  FakeSocket.all[1].close(1006)
  await expect(wire).rejects.toMatchObject({ reason: 'host_offline' })
  // It was not written off: the next dial tries the shared socket again.
  await dial(relayWire, 'alpha')
  expect(FakeSocket.all).toHaveLength(3)
})

it('does not wait on a socket that never says hello or closes', async () => {
  const { relayWire, timing } = await import('./relay')
  timing.retry = [0]
  timing.hello = 10
  const close = FakeSocket.prototype.close
  FakeSocket.prototype.close = function () {}
  try {
    await expect(relayWire('alpha')).rejects.toMatchObject({ reason: 'host_offline' })
  } finally {
    FakeSocket.prototype.close = close
  }
})

it('takes a machine that never answers a dial for unreachable', async () => {
  const { relayWire, timing } = await import('./relay')
  timing.answer = 10
  const a = await dial(relayWire, 'alpha')
  expect(reason(await a.next())).toBe('host_offline')
  expect(FakeSocket.all[0].frames().at(-1)).toEqual([1, 4, ''])
  expect(FakeSocket.all[0].readyState).toBe(1)
})

it('asks the relay once however many dials are waiting', async () => {
  const { relayWire, timing } = await import('./relay')
  timing.dial = 5
  timing.ping = 1000
  await dial(relayWire, 'alpha')
  await dial(relayWire, 'beta')
  await new Promise((r) => setTimeout(r, 30))
  expect(FakeSocket.all[0].sent.filter((d) => typeof d === 'string')).toHaveLength(1)
})

it('fails the dial as host_offline when the server has no ticket for a socket, and asks again next time', async () => {
  ticketStatus = 404
  const { relayWire } = await import('./relay')
  await expect(relayWire('alpha')).rejects.toMatchObject({ reason: 'host_offline' })
  await expect(relayWire('alpha')).rejects.toMatchObject({ reason: 'host_offline' })
  expect(api).toHaveBeenCalledTimes(2)
  expect(api).toHaveBeenCalledWith('/api/v2/ws-ticket', expect.anything())
  expect(FakeSocket.all).toHaveLength(0)
})

it('says so when the server fails to issue a ticket', async () => {
  ticketStatus = 500
  const { relayWire } = await import('./relay')
  await expect(relayWire('alpha')).rejects.toMatchObject({ reason: 'server_error' })
})

it('says so when the sign-in has expired', async () => {
  ticketStatus = 401
  const { relayWire } = await import('./relay')
  await expect(relayWire('alpha')).rejects.toMatchObject({ reason: 'signed_out' })
})

// writeStream is the only thing a browser sends in bulk. It keeps within the window the machine
// acknowledges, so a large paste cannot run ahead of the machine or of the relay's limits.
it('sends a stream no further than 1 MiB past what the machine acknowledged', () => {
  const conn = Object.create(HostConnection.prototype) as HostConnection
  const sent: { offset: number; size: number }[] = []
  Object.assign(conn, {
    outbound: new Map(),
    ackWatchers: new Map(),
    listeners: new Map(),
    pending: new Map(),
    notify: (_: string, p: { offset: number; data: string }) => sent.push({ offset: p.offset, size: atob(p.data).length }),
  })
  const dispatch = (m: unknown) => (conn as unknown as { dispatch(m: unknown): void }).dispatch(m)
  const total = 3 * 1024 * 1024
  expect(conn.writeStream(7, 100, new Uint8Array(total))).toBe(100 + total)
  const inFlight = () => sent.reduce((n, s) => n + s.size, 0)
  expect(inFlight()).toBe(1024 * 1024)
  // The next write queues behind it, in order.
  expect(conn.writeStream(7, 100 + total, Uint8Array.of(1, 2, 3))).toBe(103 + total)
  expect(inFlight()).toBe(1024 * 1024)

  dispatch({ method: 'stream.ack', params: { channel: 7, offset: 100 + 512 * 1024 } })
  expect(inFlight()).toBe(1536 * 1024)
  dispatch({ method: 'stream.ack', params: { channel: 7, offset: 100 + total } })
  expect(inFlight()).toBe(total + 3)
  expect(sent.map((s) => s.offset)).toEqual(sent.map((_, i) => 100 + i * 64 * 1024))
})

// A file sent to the machine ends with stream.eof, which must not overtake data the window is
// still holding back, or the machine would see a short file.
it('ends a stream only after the data held back by the window has gone', () => {
  const conn = Object.create(HostConnection.prototype) as HostConnection
  const sent: { method: string; offset: number }[] = []
  const acked: number[] = []
  Object.assign(conn, {
    outbound: new Map(),
    ackWatchers: new Map(),
    listeners: new Map(),
    pending: new Map(),
    notify: (method: string, p: { offset: number }) => sent.push({ method, offset: p.offset }),
  })
  const dispatch = (m: unknown) => (conn as unknown as { dispatch(m: unknown): void }).dispatch(m)
  const total = 2 * 1024 * 1024
  conn.onStreamAck(4, (a) => acked.push(a))
  conn.writeStream(4, 0, new Uint8Array(total))
  conn.endStream(4, total)
  expect(sent.some((s) => s.method === 'stream.eof')).toBe(false)
  dispatch({ method: 'stream.ack', params: { channel: 4, offset: 1024 * 1024 } })
  expect(sent.at(-1)).toEqual({ method: 'stream.eof', offset: total })
  expect(sent.filter((s) => s.method === 'stream.eof')).toHaveLength(1)
  expect(acked).toEqual([1024 * 1024])
  // An empty file is just the eof.
  conn.endStream(6, 0)
  expect(sent.at(-1)).toEqual({ method: 'stream.eof', offset: 0 })
})

it('passes relay.groups on, and says a reconnect may have missed one', async () => {
  const { relayWire, onGroupsChanged } = await import('./relay')
  const heard = vi.fn()
  const stop = onGroupsChanged(heard)
  await dial(relayWire, 'alpha')
  // The first socket is no news: the page reads its groups as it opens.
  expect(heard).not.toHaveBeenCalled()
  const ws = FakeSocket.all[0]
  ws.text({ jsonrpc: '2.0', method: 'relay.groups', params: {} })
  expect(heard).toHaveBeenCalledTimes(1)
  ws.close()
  await dial(relayWire, 'alpha')
  expect(FakeSocket.all).toHaveLength(2)
  expect(heard).toHaveBeenCalledTimes(2)
  stop()
  FakeSocket.all[1].text({ jsonrpc: '2.0', method: 'relay.groups', params: {} })
  expect(heard).toHaveBeenCalledTimes(2)
})
