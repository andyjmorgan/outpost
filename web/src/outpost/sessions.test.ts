import { expect, it, vi } from 'vitest'
import type { HostConnection } from './connection'

vi.mock('./hosts', () => ({ connect: vi.fn() }))

// A connection that answers each call from a script and lets the test send notifications.
function fakeConnection(answer: (method: string, params: any) => unknown) {
  const handlers = new Map<string, (p: any) => void>()
  const calls: { method: string; params: any }[] = []
  const conn = {
    call: vi.fn(async (method: string, params: any) => {
      calls.push({ method, params })
      return answer(method, params)
    }),
    on: (method: string, fn: (p: any) => void) => (handlers.set(method, fn), () => handlers.delete(method)),
  }
  return { conn: conn as unknown as HostConnection, calls, notify: (method: string, p: any) => handlers.get(method)?.(p) }
}

const session = { id: 'ses_a', status: 'idle' }

async function settle() {
  for (let i = 0; i < 5; i++) await Promise.resolve()
}

it('opens a session whose snapshot has null lists (no prompt yet) and keeps its place', async () => {
  const { SessionView } = await import('./sessions')
  const { conn, calls, notify } = fakeConnection((method) => {
    if (method === 'session.subscribe')
      return { sub: `sub${calls.length}`, mode: 'snapshot', snapshot: { seq: 7, session, turns: null, items: null, requests: null, hasMore: false } }
  })
  const view = new SessionView('ses_a')
  view.attach(conn)
  await settle()

  const snap = view.getSnapshot()
  expect(snap.phase).toBe('live')
  expect(snap.error).toBeUndefined()
  expect(snap.session).toEqual(session)
  expect(snap.items).toEqual([])
  expect(snap.turns.size).toBe(0)
  expect(snap.requests.size).toBe(0)
  expect(snap.hasMore).toBe(false)

  // Picking up again asks only for what came after the snapshot.
  notify('subscription.closed', { sub: 'sub1' })
  await settle()
  expect(calls.filter((c) => c.method === 'session.subscribe').map((c) => c.params.after)).toEqual([0, 7])
})

it('stops asking for older history once a page with null lists says there is no more', async () => {
  const { SessionView } = await import('./sessions')
  const item = { id: 'itm_1', turnId: 'trn_1', parentItemId: null, ordinal: 5, type: 'user_message', status: 'completed', body: { text: 'hi' } }
  const { conn, calls } = fakeConnection((method) => {
    if (method === 'session.subscribe')
      return { sub: 'sub1', mode: 'snapshot', snapshot: { seq: 3, session, turns: null, items: [item], requests: null, hasMore: true } }
    if (method === 'session.page') return { items: null, turns: null, requests: null, hasMore: false }
  })
  const view = new SessionView('ses_a')
  view.attach(conn)
  await settle()
  expect(view.getSnapshot().hasMore).toBe(true)

  await view.older()
  const snap = view.getSnapshot()
  expect(snap.hasMore).toBe(false)
  expect(snap.loadingOlder).toBe(false)
  expect(snap.items).toEqual([item])

  await view.older()
  expect(calls.filter((c) => c.method === 'session.page')).toHaveLength(1)
})

it('offers a fork where each agent can branch: Codex at any turn it names, Claude Code and Grok at the latest reply', async () => {
  const { forkPoints } = await import('./sessions')
  const turn = (id: string, ordinal: number, nativeId: string) => ({ id, ordinal, status: 'completed', nativeId })
  const turns = new Map([turn('t1', 1, 'n1'), turn('t2', 2, 'n2')].map((t) => [t.id, t])) as any
  const reply = (id: string, turnId: string) => ({ id, turnId, type: 'assistant_message', status: 'completed', body: { text: 'done' } })
  const items = [reply('a', 't1'), reply('b', 't2')] as any
  const points = (harness: string) => [...forkPoints({ id: 's', status: 'idle', harness } as any, items, turns)]

  expect(points('codex')).toEqual(['a', 'b'])
  expect(points('claude')).toEqual(['b'])
  expect(points('grok')).toEqual(['b'])
  expect(points('opencode')).toEqual(['b'])
  expect(points('pi')).toEqual(['b'])
  expect(points('antigravity')).toEqual([])
})
