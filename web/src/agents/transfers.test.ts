import { describe, expect, it, vi } from 'vitest'
import type { HostConnection } from '../outpost/connection'
import { sha256Hex } from '../outpost/fileTransfer'
import { moveAgent } from './transfers'

async function transfer(failure?: 'upload' | 'checksum' | 'read' | 'finish' | 'timers') {
  const calls: string[] = []
  const bytes = new TextEncoder().encode('test ZIP')
  const sha256 = await sha256Hex(bytes)
  const release = vi.fn()
  type Sink = { onData: (b: Uint8Array) => void; onEnd: () => void; onError: (message: string) => void }
  const from = {
    onClose: () => release,
    call: async (method: string, params: unknown) => {
      calls.push(method)
      if (method === 'agents.backup') {
        expect(params).toEqual({ id: 'a', revision: 'original' })
        return { channel: 1, size: bytes.length, sha256: failure === 'checksum' ? 'wrong' : sha256, snapshot: 'guard' }
      }
      expect(params).toEqual({ id: 'a', snapshot: 'guard' })
      if (failure === 'finish') throw new Error('source changed')
    },
    readStream: (_ch: number, sink: Sink) => {
      // The stream may have arrived before the RPC reply.
      sink.onData(bytes)
      sink.onEnd()
      return release
    },
  } as unknown as HostConnection
  let reader: Sink
  const to = {
    onClose: () => release,
    call: async (method: string, params: unknown) => {
      calls.push(method)
      if (method === 'agents.restore') {
        expect(params).toEqual({ id: 'a', cwd: '/target', size: bytes.length, sha256 })
        return { channel: 2, revision: 'new' }
      }
      if (method === 'agents.readDefinition') return { id: 'a', revision: failure === 'read' ? 'changed' : 'new' }
      expect(params).toEqual({ id: 'a', revision: 'new' })
      if (failure === 'timers') throw new Error('scheduler offline')
    },
    readStream: (_ch: number, sink: Sink) => { reader = sink; return release },
    writeStream: (_ch: number, _at: number, data: Uint8Array) => expect(data).toEqual(bytes),
    endStream: () => failure === 'upload' ? reader.onError('already exists') : reader.onEnd(),
  } as unknown as HostConnection
  return { calls, release, run: () => moveAgent(from, to, 'a', '/target', 'original') }
}

describe('moving a named agent', () => {
  it('only removes a verified copy and activates timers last', async () => {
    const move = await transfer()
    await move.run()
    expect(move.calls).toEqual(['agents.backup', 'agents.restore', 'agents.readDefinition', 'agents.finishMove', 'agents.applyTimers'])
    expect(move.release).toHaveBeenCalledTimes(4)
  })

  it.each(['checksum', 'upload', 'read'] as const)('leaves the source alone on %s failure', async failure => {
    const move = await transfer(failure)
    await expect(move.run()).rejects.toThrow()
    expect(move.calls).not.toContain('agents.finishMove')
    expect(move.calls).not.toContain('agents.applyTimers')
  })

  it('leaves destination timers on hold if the source changed', async () => {
    const move = await transfer('finish')
    await expect(move.run()).rejects.toThrow('Check both machines')
    expect(move.calls).not.toContain('agents.applyTimers')
  })

  it('reports the move as complete if only timer activation failed', async () => {
    const move = await transfer('timers')
    await expect(move.run()).rejects.toThrow('The agent moved.')
    expect(move.calls.at(-1)).toBe('agents.applyTimers')
  })
})
