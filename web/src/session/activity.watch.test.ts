// The live watch behind the sidebar and the Activity page, as machines' paths move and drop.
import { afterEach, beforeEach, expect, it, vi } from 'vitest'
import type { Session } from '../outpost/sessions'

type Conn = { closers: ((reason: string) => void)[]; snapshot?: (sessions: Session[]) => void; offs: number }
const conns: Conn[] = []
let dial: () => Promise<unknown>
const backs = new Set<() => void>()

vi.mock('../outpost/hosts', async () => {
  const { ChannelClosed } = await import('../outpost/connection')
  return {
    MOVED: 'relay_moved',
    FINAL: new Set(['not_trusted']),
    connect: vi.fn(() => dial()),
    listRelayHosts: vi.fn(async () => [{ hostId: 'h', name: 'Box', online: true }]),
    machineLabel: (r: { name?: string } | undefined, hostname?: string) => hostname || r?.name || 'Unnamed machine',
    supportsGemini: () => false,
    supportsGrok: () => false,
    reasonOf: (e: unknown) => (e instanceof ChannelClosed ? e.reason : 'error'),
    whenBack: (_: string, fn: () => void) => {
      backs.add(fn)
      return () => backs.delete(fn)
    },
  }
})
vi.mock('../outpost/sessions', async (actual) => ({
  ...(await actual<typeof import('../outpost/sessions')>()),
  watchSessions: (conn: { state: Conn }, onChange: (s: Session[]) => void) => {
    conn.state.snapshot = onChange
    return () => conn.state.offs++
  },
}))
vi.mock('../pages/SessionPage', () => ({ sessionTitle: (s: Session) => s.id }))
vi.mock('../lib', () => ({ tilde: (p: string) => p, whileVisible: (fn: () => void) => (fn(), () => {}) }))

const session = (id: string, extra: Partial<Session> = {}) => ({ id, status: 'idle', updatedAt: '1', cwd: '/', ...extra }) as Session
const good = () => {
  const state: Conn = { closers: [], offs: 0 }
  conns.push(state)
  return Promise.resolve({
    state,
    closedReason: null,
    call: async () => ({ host: { hostname: 'box', home: '/' }, scopes: [] }),
    onClose: (fn: (reason: string) => void) => (state.closers.push(fn), () => {}),
    on: () => () => {},
  })
}

let store: typeof import('./activity').activityStore
let MOVE_GRACE: number
let stop: () => void
const ids = () => store.snapshot().rows.map((r) => r.session.id + (r.stale ? ' (stale)' : ''))

beforeEach(async () => {
  vi.useFakeTimers()
  vi.resetModules()
  conns.length = 0
  backs.clear()
  dial = good
  ;({ activityStore: store, MOVE_GRACE } = await import('./activity'))
  stop = store.subscribe(() => {})
  await vi.advanceTimersByTimeAsync(0)
  conns[0].snapshot!([session('agent', { agent: { job: 'j', iconUrl: '', revision: '1' } }), session('chat')])
})

afterEach(() => {
  stop()
  vi.useRealTimers()
})

it('keeps the rows as they are through a planned move and watches the machine again at once', async () => {
  expect(ids()).toEqual(['agent', 'chat'])
  const old = conns[0]
  old.closers[0]('relay_moved')
  // Nothing on screen changes, not even for a moment.
  expect(ids()).toEqual(['agent', 'chat'])
  // The new watch starts straight away, not on the next look for machines.
  await vi.advanceTimersByTimeAsync(0)
  expect(conns).toHaveLength(2)
  expect(old.offs).toBe(1)
  expect(ids()).toEqual(['agent', 'chat'])
  // The new snapshot replaces the rows.
  conns[1].snapshot!([session('agent', { agent: { job: 'j', iconUrl: '', revision: '1' } }), session('new')])
  expect(ids()).toEqual(['agent', 'new'])
  // A late answer from the old watch does not overwrite the new one.
  old.snapshot!([])
  expect(ids()).toEqual(['agent', 'new'])
})

it('still clears a machine that dropped for any other reason', async () => {
  conns[0].snapshot!([session('chat'), session('setup', { preparation: { phase: 'cloning' } as unknown as Session['preparation'] })])
  conns[0].closers[0]('host_gone')
  expect(ids()).toEqual(['setup (stale)'])
})

it('waits quietly for a moved machine that is not back on the first try, then picks it up', async () => {
  const { ChannelClosed } = await import('../outpost/connection')
  dial = () => Promise.reject(new ChannelClosed('host_offline'))
  conns[0].closers[0]('relay_moved')
  await vi.advanceTimersByTimeAsync(1000)
  expect(ids()).toEqual(['agent', 'chat'])
  // hosts.ts got through on its next quiet try: the machine is watched again.
  dial = good
  backs.forEach((fn) => fn())
  await vi.advanceTimersByTimeAsync(0)
  expect(conns).toHaveLength(2)
  conns[1].snapshot!([session('chat')])
  expect(ids()).toEqual(['chat'])
  // The wait is over: its time limit no longer applies.
  await vi.advanceTimersByTimeAsync(MOVE_GRACE)
  expect(ids()).toEqual(['chat'])
})

it('treats a move that does not come back as an ordinary drop', async () => {
  const { ChannelClosed } = await import('../outpost/connection')
  dial = () => Promise.reject(new ChannelClosed('host_offline'))
  conns[0].closers[0]('relay_moved')
  await vi.advanceTimersByTimeAsync(MOVE_GRACE - 1)
  expect(ids()).toEqual(['agent', 'chat'])
  await vi.advanceTimersByTimeAsync(1)
  expect(ids()).toEqual([])
  expect(backs.size).toBe(0)
})
