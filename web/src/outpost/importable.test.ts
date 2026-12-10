import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

const sent = vi.hoisted(() => [] as unknown[][])
vi.mock('./sessions', () => ({
  command: async (...args: unknown[]) => {
    sent.push(args)
  },
}))

import { importableList, importArgs, importSession, offersImport, SEARCH_DELAY, type ImportableList } from './importable'

const answer = { sessions: [{ nativeId: 'n1', title: 'Fix the build', cwd: '/home/me/src', updatedAt: '2026-12-10T10:00:00Z', cwdMissing: false }], live: 2 }

function harness() {
  const calls: { method: string; params: unknown }[] = []
  const conn = { call: vi.fn(async (method: string, params?: unknown) => (calls.push({ method, params }), answer)) }
  const states: ImportableList[] = []
  const list = importableList(conn as never, (s) => states.push(s))
  return { calls, states, list }
}

describe('the importable list', () => {
  beforeEach(() => vi.useFakeTimers())
  afterEach(() => vi.useRealTimers())

  it('asks nothing before a harness is chosen, even when searched', async () => {
    const { calls, list } = harness()
    list.setSearch('build')
    await vi.advanceTimersByTimeAsync(SEARCH_DELAY * 2)
    expect(calls).toEqual([])
  })

  it('asks once per harness change, at once, and replaces the list', async () => {
    const { calls, states, list } = harness()
    list.setHarness('claude')
    expect(calls).toEqual([{ method: 'sessions.importable', params: { harness: 'claude' } }])
    await vi.runAllTimersAsync()
    expect(states.at(-1)?.result).toEqual(answer)
    list.setHarness('claude')
    expect(calls).toHaveLength(1)
    list.setHarness('codex')
    expect(states.at(-1)).toMatchObject({ harness: 'codex', loading: true, result: undefined })
    expect(calls.at(-1)).toEqual({ method: 'sessions.importable', params: { harness: 'codex' } })
    expect(calls).toHaveLength(2)
  })

  it('waits for typing to pause before searching', async () => {
    const { calls, list } = harness()
    list.setHarness('codex')
    list.setSearch('b')
    list.setSearch('bu')
    list.setSearch('build ')
    await vi.advanceTimersByTimeAsync(SEARCH_DELAY - 1)
    expect(calls).toHaveLength(1)
    await vi.advanceTimersByTimeAsync(1)
    expect(calls.at(-1)).toEqual({ method: 'sessions.importable', params: { harness: 'codex', search: 'build' } })
    expect(calls).toHaveLength(2)
  })
})

describe('the import command', () => {
  it('names the new session and the conversation; fork only when forking', async () => {
    sent.length = 0
    const id = await importSession('host-1', 'claude', { nativeId: 'n1', profile: 'work' }, false)
    expect(id).toMatch(/^ses_/)
    expect(sent).toEqual([['host-1', 'session.import', undefined, { sessionId: id, harness: 'claude', nativeId: 'n1', profile: 'work' }]])
    const forked = await importSession('host-1', 'codex', { nativeId: 'n2' }, true)
    expect(sent[1]).toEqual(['host-1', 'session.import', undefined, { sessionId: forked, harness: 'codex', nativeId: 'n2', fork: true }])
    expect(importArgs('ses_x', 'grok', { nativeId: 'n3' }, false)).toEqual({ sessionId: 'ses_x', harness: 'grok', nativeId: 'n3' })
  })

  it('is offered only with the switch, steering and the capability', () => {
    expect(offersImport(true, ['view', 'steer'], ['sessions.importable'])).toBe(true)
    expect(offersImport(false, ['view', 'steer'], ['sessions.importable'])).toBe(false)
    expect(offersImport(true, ['view'], ['sessions.importable'])).toBe(false)
    expect(offersImport(true, ['view', 'steer'], ['sessions.folders'])).toBe(false)
    expect(offersImport(true, undefined, undefined)).toBe(false)
  })
})
