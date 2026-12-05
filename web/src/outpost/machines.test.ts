import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { HostConnection } from './connection'
import type { Confirmed } from './machines'

let subject = 'alice'
vi.mock('../auth', () => ({ accountSubject: () => subject }))
const kept = new Map<string, string>()
vi.stubGlobal('localStorage', { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) })

const { applyMachines, confirmedMachines, confirmMachines, levelOf, levelRank, others, settle } = await import('./machines')
type Held = 'view' | 'steer' | 'terminal'

const K = (c: string) => c.repeat(64)
const want = (deviceId: string, level: 'view' | 'steer', key = K('a')) => ({ deviceId, level, key })
const holds = (deviceId: string, level: Held, noisePub = K('a')) => ({ deviceId, level, noisePub })

beforeEach(() => {
  subject = 'alice'
  kept.clear()
})

describe('the levels', () => {
  it('are view and steer, and terminal from before counts as steer', () => {
    expect([undefined, null, 'view', 'steer', 'terminal', 'root'].map((l) => levelRank(l as Held))).toEqual([0, 0, 1, 2, 2, 0])
    expect([undefined, 'view', 'steer', 'terminal', 'root'].map((l) => levelOf(l as Held))).toEqual(['view', 'view', 'steer', 'steer', 'view'])
  })
})

describe('the machines one machine could be told about', () => {
  const listed = [{ hostId: 'studio', level: 'steer' as const }, { hostId: 'laptop' }, { hostId: 'attic', level: 'terminal' as const }]
  it('are the other machines this browser pinned, by its own pin', () => {
    const { want, unpinned } = others('studio', listed, [{ hostId: 'studio', hostKey: K('1') }, { hostId: 'laptop', hostKey: K('2') }])
    expect(want).toEqual([{ deviceId: 'laptop', level: 'view', key: K('2') }])
    expect([...unpinned]).toEqual([['attic', 'steer']])
  })
  it('never include the machine itself, or one the account does not list', () => {
    const { want, unpinned } = others('laptop', listed, [{ hostId: 'laptop', hostKey: K('2') }, { hostId: 'gone', hostKey: K('9') }])
    expect(want).toEqual([])
    expect([...unpinned.keys()]).toEqual(['studio', 'attic'])
  })
  it('take terminal, from a server that still says it, as steer, and anything else as view', () => {
    const pins = [{ hostId: 'y', hostKey: K('2') }]
    expect(others('x', [{ hostId: 'y', level: 'terminal' }], pins).want[0].level).toBe('steer')
    expect(others('x', [{ hostId: 'y', level: 'root' as Held }], pins).want[0].level).toBe('view')
  })
})

describe('what a machine is told without anyone asking', () => {
  it('is nothing about a machine nobody chose in this browser, even at view', () => {
    const r = settle([want('evil', 'view'), want('laptop', 'steer')], [], {})
    expect(r.send).toEqual([])
    expect(r.changed).toBe(false)
    expect(r.waiting.map((w) => w.deviceId)).toEqual(['evil', 'laptop'])
  })
  it('never raises a level on the server’s word, chosen here before or not', () => {
    for (const confirmed of [{}, { laptop: { level: 'steer', key: K('a') } }] as Confirmed[]) {
      const r = settle([want('laptop', 'steer')], [holds('laptop', 'view')], confirmed)
      expect(r.send).toEqual([holds('laptop', 'view')])
      expect(r.changed).toBe(false)
      expect(r.waiting).toHaveLength(1)
    }
  })
  it('lowers a level, and leaves one that matches alone', () => {
    expect(settle([want('laptop', 'view')], [holds('laptop', 'steer')], {})).toMatchObject({ send: [holds('laptop', 'view')], changed: true, waiting: [] })
    expect(settle([want('laptop', 'view')], [holds('laptop', 'terminal')], {})).toMatchObject({ send: [holds('laptop', 'view')], changed: true, waiting: [] })
    expect(settle([want('laptop', 'steer')], [holds('laptop', 'steer')], {})).toMatchObject({ changed: false, waiting: [] })
  })
  it('takes a machine that still holds terminal as holding steer: nothing to send, nothing waiting', () => {
    const r = settle([want('laptop', 'steer')], [holds('laptop', 'terminal')], {})
    expect(r).toMatchObject({ changed: false, waiting: [] })
    // And says steer, never terminal, when there is something else to send.
    const more = settle([want('laptop', 'steer'), want('attic', 'view')], [holds('laptop', 'terminal'), holds('attic', 'steer')], {})
    expect(more.send).toEqual([holds('laptop', 'steer'), holds('attic', 'view')])
    expect(more.changed).toBe(true)
  })
  it('drops a machine the account no longer lists', () => {
    expect(settle([], [holds('gone', 'steer')], { gone: { level: 'steer', key: K('a') } })).toMatchObject({ send: [], changed: true })
  })
  it('drops a machine whose key is not the one pinned here', () => {
    const r = settle([want('laptop', 'steer', K('b'))], [holds('laptop', 'steer', K('a'))], { laptop: { level: 'steer', key: K('a') } })
    expect(r.send).toEqual([])
    expect(r.changed).toBe(true)
    expect(r.waiting).toHaveLength(1)
  })
  it('puts back the key chosen here in place of another, as far as was chosen', () => {
    const r = settle([want('laptop', 'steer', K('b'))], [holds('laptop', 'steer', K('a'))], { laptop: { level: 'view', key: K('b') } })
    expect(r.send).toEqual([holds('laptop', 'view', K('b'))])
    expect(r.waiting).toHaveLength(1)
  })
  it('gives a machine that holds nothing what was chosen here, for the key it was chosen for', () => {
    const confirmed: Confirmed = { laptop: { level: 'steer', key: K('a') } }
    expect(settle([want('laptop', 'steer')], [], confirmed)).toMatchObject({ send: [holds('laptop', 'steer')], changed: true, waiting: [] })
    // No higher than was chosen, and no higher than the account's level.
    expect(settle([want('laptop', 'steer')], [], { laptop: { level: 'view', key: K('a') } })).toMatchObject({ send: [holds('laptop', 'view')], waiting: [want('laptop', 'steer')] })
    expect(settle([want('laptop', 'view')], [], confirmed)).toMatchObject({ send: [holds('laptop', 'view')], waiting: [] })
    // Not for another key.
    expect(settle([want('laptop', 'steer', K('b'))], [], confirmed)).toMatchObject({ send: [], changed: false })
  })
  it('leaves a machine this browser has not pinned as the machine holds it, lowered at most', () => {
    const r = settle([], [holds('attic', 'terminal', K('c')), holds('barn', 'steer', K('d'))], {}, new Set(), new Map([['attic', 'steer' as const], ['barn', 'view' as const], ['other', 'steer' as const]]))
    expect(r.send).toEqual([holds('attic', 'steer', K('c')), holds('barn', 'view', K('d'))])
    expect(r.waiting).toEqual([])
  })
  it('compares keys without regard to case', () => {
    expect(settle([want('laptop', 'view', K('A'))], [holds('laptop', 'view', K('a'))], {}).changed).toBe(false)
  })
})

describe('what a machine is told when a person has just said so', () => {
  it('is the level they chose, for the key pinned here', () => {
    const said = new Set(['laptop'])
    expect(settle([want('laptop', 'steer'), want('evil', 'steer')], [holds('laptop', 'view', K('b'))], {}, said)).toMatchObject({
      send: [holds('laptop', 'steer')],
      changed: true,
      waiting: [want('evil', 'steer')],
    })
  })
})

describe('what was chosen in this browser', () => {
  it('is kept by account, and added to', () => {
    confirmMachines([want('laptop', 'steer')])
    confirmMachines([want('attic', 'view', K('b'))])
    expect(confirmedMachines()).toEqual({ laptop: { level: 'steer', key: K('a') }, attic: { level: 'view', key: K('b') } })
    subject = 'bob'
    expect(confirmedMachines()).toEqual({})
    subject = ''
    confirmMachines([want('laptop', 'steer')])
    expect(kept.size).toBe(1)
  })
  it('reads terminal, chosen when it was a level, as steer: nothing to confirm again', () => {
    kept.set('outpost-machines-confirmed:alice', JSON.stringify({ attic: { level: 'terminal', key: K('a') } }))
    expect(confirmedMachines()).toEqual({ attic: { level: 'steer', key: K('a') } })
    expect(settle([want('attic', 'steer')], [], confirmedMachines())).toMatchObject({ send: [holds('attic', 'steer')], waiting: [] })
  })
  it('ignores what is not a level and a key', () => {
    kept.set('outpost-machines-confirmed:alice', JSON.stringify({ a: { level: 'root', key: K('a') }, b: { level: 'view', key: 'zz' }, c: null, d: { level: 'view', key: K('d') } }))
    expect(confirmedMachines()).toEqual({ d: { level: 'view', key: K('d') } })
    kept.set('outpost-machines-confirmed:alice', 'not json')
    expect(confirmedMachines()).toEqual({})
  })
})

describe('telling a machine', () => {
  const machine = (machines: unknown) => {
    const sent: unknown[] = []
    const conn = {
      call: async (method: string, params?: { machines: unknown }) => {
        if (method === 'grants.list') return { grants: [], mcp: {}, machines }
        sent.push(params)
        machines = params!.machines
        return { machines }
      },
    } as unknown as HostConnection
    return { conn, sent }
  }
  it('sends nothing when nothing would change', async () => {
    const m = machine([holds('laptop', 'view')])
    expect(await applyMachines('studio', m.conn, (has) => settle([want('laptop', 'view')], has, {}))).toEqual([holds('laptop', 'view')])
    expect(m.sent).toEqual([])
  })
  it('sends the whole list when it would', async () => {
    const m = machine([holds('laptop', 'terminal'), holds('gone', 'view')])
    expect(await applyMachines('studio', m.conn, (has) => settle([want('laptop', 'view')], has, {}))).toEqual([holds('laptop', 'view')])
    expect(m.sent).toEqual([{ machines: [holds('laptop', 'view')] }])
  })
  it('leaves a machine from before this alone', async () => {
    const m = machine(undefined)
    expect(await applyMachines('studio', m.conn, () => ({ send: [], changed: true }))).toBeNull()
    expect(m.sent).toEqual([])
  })
})
