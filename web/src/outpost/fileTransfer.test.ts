import { describe, expect, it } from 'vitest'
import { MAX_TRANSFER, pullFile, pushFile, sha256Hex } from './fileTransfer'
import type { HostConnection } from './connection'

type Listener = (p: any) => void

/** A stand-in connection: calls answer from handlers, notifications go to on() listeners. */
function fakeConn(handlers: Record<string, (p: any) => any>) {
  const listeners = new Map<string, Set<Listener>>()
  const sinks = new Map<number, { onData: (b: Uint8Array) => void; onEnd: () => void; onError?: (m: string) => void }>()
  const written: { channel: number; bytes: Uint8Array }[] = []
  const ended: number[] = []
  const conn = {
    call: async (method: string, params: any) => {
      const h = handlers[method]
      if (!h) throw new Error(`method not found: ${method}`)
      return h(params)
    },
    on: (method: string, fn: Listener) => {
      let set = listeners.get(method)
      if (!set) listeners.set(method, (set = new Set()))
      set.add(fn)
      return () => set!.delete(fn)
    },
    onClose: () => () => true,
    onStreamAck: () => () => {},
    writeStream: (channel: number, offset: number, bytes: Uint8Array) => (written.push({ channel, bytes }), offset + bytes.length),
    endStream: (channel: number) => ended.push(channel),
    readStream: (channel: number, sink: any) => (sinks.set(channel, sink), () => sinks.delete(channel)),
  }
  const emit = (method: string, params: any) => listeners.get(method)?.forEach((fn) => fn(params))
  return { conn: conn as unknown as HostConnection, emit, sinks, written, ended }
}

const bytes = new TextEncoder().encode('hello, machine')

/** Waits until check holds: hashing takes its own time before anything is sent. */
async function until(check: () => unknown) {
  for (let i = 0; i < 200 && !check(); i++) await new Promise((r) => setTimeout(r, 5))
  expect(check()).toBeTruthy()
}

describe('pushFile', () => {
  it('declares size and hash, streams the bytes, ends, and waits for the machine', async () => {
    let declared: any
    const f = fakeConn({ 'files.push': (p) => ((declared = p), { path: p.path, channel: 8 }) })
    const done = pushFile(f.conn, '/home/a/x.txt', bytes)
    await until(() => f.ended.length)
    expect(declared).toMatchObject({ path: '/home/a/x.txt', size: bytes.length, sha256: await sha256Hex(bytes), allowOutsideHome: true })
    expect(f.written).toEqual([{ channel: 8, bytes }])
    expect(f.ended).toEqual([8])
    // Another upload's notice is not this one's.
    f.emit('files.push.done', { channel: 10, ok: false, error: { message: 'other' } })
    f.emit('files.push.done', { channel: 8, ok: true })
    await expect(done).resolves.toBeUndefined()
  })
  it("fails with the machine's reason", async () => {
    const f = fakeConn({ 'files.push': (p) => ({ path: p.path, channel: 8 }) })
    const done = pushFile(f.conn, '/x', bytes)
    await until(() => f.ended.length)
    f.emit('files.push.done', { channel: 8, ok: false, error: { message: 'sha256 mismatch' } })
    await expect(done).rejects.toThrow('sha256 mismatch')
  })
  it('refuses a file over the cap before asking the machine', async () => {
    const f = fakeConn({})
    await expect(pushFile(f.conn, '/x', new Uint8Array(MAX_TRANSFER + 1))).rejects.toThrow('64 MiB')
  })
})

describe('pullFile', () => {
  const machine = async (size = bytes.length) => ({
    'files.stat': () => ({ path: '/x', exists: true, isDir: false, size }),
    'files.pull': async () => ({ path: '/x', channel: 9, size: bytes.length, sha256: await sha256Hex(bytes) }),
  })
  it('collects the stream and checks it', async () => {
    const f = fakeConn(await machine())
    const got = pullFile(f.conn, '/x')
    await until(() => f.sinks.get(9))
    f.sinks.get(9)!.onData(bytes.slice(0, 5))
    f.sinks.get(9)!.onData(bytes.slice(5))
    f.sinks.get(9)!.onEnd()
    expect(new TextDecoder().decode(await got)).toBe('hello, machine')
  })
  it('notices a file cut short', async () => {
    const f = fakeConn(await machine())
    const got = pullFile(f.conn, '/x')
    await until(() => f.sinks.get(9))
    f.sinks.get(9)!.onData(bytes.slice(0, 5))
    f.sinks.get(9)!.onEnd()
    await expect(got).rejects.toThrow('changed')
  })
  it('refuses a file over the cap without pulling it', async () => {
    let pulled = false
    const f = fakeConn({ ...(await machine(MAX_TRANSFER + 1)), 'files.pull': () => ((pulled = true), {}) })
    await expect(pullFile(f.conn, '/x')).rejects.toThrow('64 MiB')
    expect(pulled).toBe(false)
  })
})
