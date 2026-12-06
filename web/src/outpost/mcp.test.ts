import { afterEach, describe, expect, it, vi } from 'vitest'
import type { HostConnection } from './connection'
import { applyMcp, confirmedMcp, confirmMcp, decide, describeState, rank, settingOf, type McpLevel, type McpState } from './mcp'

let subject = 'alice'
vi.mock('../auth', () => ({ accountSubject: () => subject }))

const off: McpLevel = { enabled: false, steer: false }
const view: McpLevel = { enabled: true, steer: false }
const steer: McpLevel = { enabled: true, steer: true }
const holds = (l: McpLevel, more: Partial<McpState> = {}): McpState => ({ configured: true, revision: 1, ...l, ...more })

afterEach(() => {
  subject = 'alice'
  vi.unstubAllGlobals()
})

describe('settingOf', () => {
  it('only counts steering with MCP on', () => {
    expect(settingOf({ defaultMode: 'ask', mcp: true, mcpSteer: true })).toMatchObject({ enabled: true, steer: true })
    expect(settingOf({ defaultMode: 'ask', mcp: false, mcpSteer: true })).toMatchObject({ enabled: false, steer: false })
    expect(settingOf({ defaultMode: 'ask' })).toMatchObject({ enabled: false, steer: false })
  })
  it('sends full access exactly when steering is on, whatever the server says of it', () => {
    expect(settingOf({ defaultMode: 'ask', mcp: true, mcpSteer: true, mcpFullAccess: false }).fullAccess).toBe(true)
    expect(settingOf({ defaultMode: 'ask', mcp: true, mcpSteer: false, mcpFullAccess: true }).fullAccess).toBe(false)
    expect(settingOf({ defaultMode: 'ask', mcp: false, mcpSteer: true, mcpFullAccess: true }).fullAccess).toBe(false)
  })
})

describe('rank', () => {
  it('orders off, reading, steering', () => {
    expect([rank(off), rank(view), rank(steer), rank(null)]).toEqual([0, 1, 2, 0])
    // Steering without MCP is off.
    expect(rank({ enabled: false, steer: true })).toBe(0)
  })
})

describe('decide', () => {
  it('does not give a machine what the server says when nobody chose it here', () => {
    expect(decide(steer, holds(off), null)).toBe('confirm')
    expect(decide(steer, holds(view), null)).toBe('confirm')
    expect(decide(view, holds(off), null)).toBe('confirm')
    expect(decide(steer, holds(view), view)).toBe('confirm')
    expect(decide(steer, holds(off), off)).toBe('confirm')
  })
  it('always takes access away', () => {
    expect(decide(off, holds(steer), null)).toBe('apply')
    expect(decide(off, holds(view), null)).toBe('apply')
    expect(decide(view, holds(steer), null)).toBe('apply')
    expect(decide(off, holds(steer), steer)).toBe('apply')
  })
  it('leaves a machine that already matches alone', () => {
    for (const l of [off, view, steer]) for (const c of [null, off, view, steer]) expect(decide(l, holds(l), c)).toBe('skip')
  })
  it('gives up to what was chosen in this browser', () => {
    expect(decide(steer, holds(off), steer)).toBe('apply')
    expect(decide(steer, holds(view), steer)).toBe('apply')
    expect(decide(view, holds(off), steer)).toBe('apply')
    expect(decide(view, holds(off), view)).toBe('apply')
  })
  it('compares only on and steering, not what a machine says of full access', () => {
    expect(decide(steer, holds(steer, { fullAccess: false }), null)).toBe('skip')
    expect(decide(steer, holds(steer, { fullAccess: true }), null)).toBe('skip')
    expect(decide(view, holds(view, { fullAccess: true }), null)).toBe('skip')
  })
  it('counts a machine with no MCP service as off', () => {
    expect(decide(off, holds(off, { configured: false }), null)).toBe('skip')
  })
})

describe('confirmedMcp', () => {
  const storage = () => {
    const kept = new Map<string, string>()
    vi.stubGlobal('localStorage', { getItem: (k: string) => kept.get(k) ?? null, setItem: (k: string, v: string) => void kept.set(k, v) })
    return kept
  }
  it('is nothing until a level is chosen here', () => {
    storage()
    expect(confirmedMcp()).toBeNull()
    confirmMcp(steer)
    expect(confirmedMcp()).toEqual(steer)
    confirmMcp(off)
    expect(confirmedMcp()).toEqual(off)
  })
  it('belongs to the account that chose it', () => {
    storage()
    confirmMcp(steer)
    subject = 'bob'
    expect(confirmedMcp()).toBeNull()
    subject = ''
    confirmMcp(steer)
    expect(confirmedMcp()).toBeNull()
  })
  it('reads nothing it cannot trust', () => {
    const kept = storage()
    kept.set('outpost-mcp-confirmed:alice', '{"steer":true}')
    expect(confirmedMcp()).toEqual(off)
    kept.set('outpost-mcp-confirmed:alice', 'not json')
    expect(confirmedMcp()).toBeNull()
  })
  it('is nothing where there is no storage', () => {
    expect(confirmedMcp()).toBeNull()
    expect(() => confirmMcp(steer)).not.toThrow()
  })
})

describe('applyMcp', () => {
  const machine = (has: McpState) => {
    const call = vi.fn(async (method: string, params?: unknown) => (method === 'grants.list' ? { grants: [], mcp: has } : { ...has, ...(params as object) }))
    return { conn: { call } as unknown as HostConnection, sent: () => call.mock.calls.filter(([m]) => m === 'mcp.set').map(([, p]) => p) }
  }
  const want = settingOf({ defaultMode: 'ask', mcp: true, mcpSteer: true, mcpRevision: 9 })
  it('sends nothing when it is not time to', async () => {
    const m = machine(holds(off))
    expect(await applyMcp('h1', m.conn, want, (has) => decide(want, has, null) === 'apply')).toEqual(holds(off))
    expect(m.sent()).toEqual([])
  })
  it('sends the setting when a person asked', async () => {
    const m = machine(holds(off))
    await applyMcp('h2', m.conn, want)
    expect(m.sent()).toEqual([{ enabled: true, steer: true, fullAccess: true, revision: 9 }])
  })
  it('sends a newer off to a machine that says off, and not one it already took', async () => {
    const none = settingOf({ defaultMode: 'ask', mcp: false, mcpRevision: 10 })
    const behind = machine(holds(off, { revision: 9 }))
    await applyMcp('h5', behind.conn, none, (has) => rank(none) < rank(has))
    expect(behind.sent()).toEqual([{ enabled: false, steer: false, fullAccess: false, revision: 10 }])
    const level = machine(holds(off, { revision: 10 }))
    await applyMcp('h6', level.conn, none, (has) => rank(none) < rank(has))
    expect(level.sent()).toEqual([])
  })
  it('takes access away from a machine that holds more', async () => {
    const m = machine(holds(steer))
    const none = settingOf({ defaultMode: 'ask', mcp: false, mcpRevision: 10 })
    await applyMcp('h3', m.conn, none, (has) => rank(none) < rank(has))
    expect(m.sent()).toEqual([{ enabled: false, steer: false, fullAccess: false, revision: 10 }])
  })
  it('takes it away under a count the machine will not drop, when the server’s is behind', async () => {
    // The machine drops a setting older than the last it took (here 50).
    const m = machine(holds(steer, { revision: 50 }))
    const none = settingOf({ defaultMode: 'ask', mcp: false, mcpRevision: 3 })
    await applyMcp('h4', m.conn, none, (has) => rank(none) < rank(has))
    const down = settingOf({ defaultMode: 'ask', mcp: true, mcpSteer: false })
    await applyMcp('h4', m.conn, down)
    expect(m.sent()).toEqual([{ enabled: false, steer: false, fullAccess: false, revision: 50 }, { enabled: true, steer: false, fullAccess: false, revision: 50 }])
  })
  it('gives more only under the server’s own count', async () => {
    const m = machine(holds(view, { revision: 50 }))
    await applyMcp('h5', m.conn, want)
    expect(m.sent()).toEqual([{ enabled: true, steer: true, fullAccess: true, revision: 9 }])
  })
})

describe('describeState', () => {
  it('says what a machine holds', () => {
    expect(describeState(holds(steer))).toEqual({ text: 'Read and steer', tone: 'ok' })
    expect(describeState(holds(view))).toEqual({ text: 'Read only', tone: 'ok' })
    expect(describeState(holds(off))).toEqual({ text: 'Off' })
    expect(describeState(holds(off, { configured: false }))).toEqual({ text: 'No MCP service set up', tone: 'bad' })
  })
  it('flags a machine that holds more than the setting', () => {
    expect(describeState(holds(steer), view)).toEqual({ text: 'Still read and steer', tone: 'bad' })
    expect(describeState(holds(steer), off)).toEqual({ text: 'Still read and steer', tone: 'bad' })
    expect(describeState(holds(view), off)).toEqual({ text: 'Still read only', tone: 'bad' })
    expect(describeState(holds(view), view)).toEqual({ text: 'Read only', tone: 'ok' })
    expect(describeState(holds(view), steer)).toEqual({ text: 'Read only', tone: 'ok' })
    expect(describeState(holds(off), off)).toEqual({ text: 'Off' })
  })
})
