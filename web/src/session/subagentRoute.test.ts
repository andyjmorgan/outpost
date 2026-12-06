import { expect, it } from 'vitest'
import type { Item, Turn } from '../outpost/sessions'
import { childRoute, offeredRoute, relayStatus } from './subagentRoute'

const card = (status: Item['status'], body: Item['body']): Item => ({ id: 'card', type: 'subagent', status, parentItemId: null, body })
const native = { childSessionId: 'thread', canAcceptDirectInput: false, agentPath: '/root/explore' }

it('sends straight to a Codex child that takes direct input, and to older cards that never said', () => {
  expect(childRoute(card('running', { childSessionId: 'thread', canAcceptDirectInput: true }), 'codex')).toBe('direct')
  expect(childRoute(card('completed', { childSessionId: 'thread' }), 'codex')).toBe('direct')
})

it('leaves mail for a working native child and asks the parent once it is idle or done', () => {
  expect(childRoute(card('running', native), 'codex')).toBe('mail')
  expect(childRoute(card('running', { ...native, activity: 'idle' }), 'codex')).toBe('parent')
  expect(childRoute(card('completed', native), 'codex')).toBe('parent')
  expect(childRoute(card('interrupted', native), 'codex')).toBe('parent')
  expect(childRoute(card('running', { ...native, agentPath: undefined }), 'codex')).toBeUndefined()
})

it('reaches a Claude agent through its parent once it has an id', () => {
  expect(childRoute(card('running', { agentId: 'a1', childSessionId: null }), 'claude')).toBe('parent')
  expect(childRoute(card('running', { childSessionId: null }), 'claude')).toBeUndefined()
})

it('says where the request to the parent is by its turn, never that the agent has it', () => {
  const msg = (id: string, status: Item['status'], turnId: string, intent: string): Item => ({ id, type: 'user_message', status, parentItemId: null, turnId, body: { intent, childItemId: 'card' } })
  const turn = (id: string, status: Turn['status']) => [id, { id, status } as Turn] as const
  const c = card('running', native)
  const turns = new Map([turn('q', 'queued'), turn('s', 'starting'), turn('r', 'running'), turn('d', 'completed'), turn('i', 'interrupted'), turn('f', 'failed')])
  expect(relayStatus([{ ...msg('m0', 'completed', 'r', 'start'), body: { intent: 'start' } }], turns, c)).toBeUndefined()
  expect(relayStatus([msg('m1', 'completed', 'q', 'queued')], turns, c)).toBe('Queued for the parent')
  // Intent is what it was sent as: a queued message whose turn has started is no longer waiting.
  expect(relayStatus([msg('m1', 'completed', 's', 'queued')], turns, c)).toBe('Requested from the parent')
  expect(relayStatus([msg('m1', 'completed', 'r', 'steer')], turns, c)).toBe('Requested from the parent')
  expect(relayStatus([msg('m1', 'completed', 'd', 'steer')], turns, c)).toBe('Parent replied — check it passed this on')
  // A restart or a failed start ends the turn without the parent confirming anything.
  expect(relayStatus([msg('m1', 'completed', 'i', 'start')], turns, c)).toBe('Parent stopped — it may not have passed this on')
  expect(relayStatus([msg('m1', 'completed', 'f', 'start')], turns, c)).toBe('Parent stopped — it may not have passed this on')
  // A steer the harness refused marks the message itself.
  expect(relayStatus([msg('m1', 'failed', 'r', 'steer')], turns, c)).toBe('Couldn’t give this to the parent')
  // The latest request wins.
  expect(relayStatus([msg('m1', 'completed', 'd', 'start'), msg('m2', 'completed', 'q', 'queued')], turns, c)).toBe('Queued for the parent')
})

it('offers only direct sends to a machine that predates routes', () => {
  const older = { control: true, routes: false, steer: true }
  expect(offeredRoute('direct', older)).toEqual({ route: 'direct' })
  expect(offeredRoute('mail', older)).toEqual({ update: true })
  expect(offeredRoute('parent', older)).toEqual({ update: true })
  const current = { ...older, routes: true }
  expect(offeredRoute('mail', current)).toEqual({ route: 'mail' })
  expect(offeredRoute('parent', current)).toEqual({ route: 'parent' })
  expect(offeredRoute('parent', { ...current, steer: false })).toEqual({})
  expect(offeredRoute('direct', { ...current, control: false })).toEqual({})
})

it('follows one queued request through its turn: its intent stays queued, the turn says where it is', () => {
  const card: Item = { id: 'card', type: 'subagent', status: 'completed', parentItemId: null, body: native }
  // Messages are written completed; intent is what they were sent as and never changes.
  const ask: Item = { id: 'm1', type: 'user_message', status: 'completed', parentItemId: null, turnId: 't1', body: { intent: 'queued', childItemId: 'card' } }
  for (const end of ['failed', 'interrupted'] as const) {
    const turns = new Map<string, Turn>([['t1', { id: 't1', status: 'queued' } as Turn]])
    expect(relayStatus([ask], turns, card)).toBe('Queued for the parent')
    turns.set('t1', { id: 't1', status: 'starting' } as Turn)
    expect(relayStatus([ask], turns, card)).toBe('Requested from the parent')
    turns.set('t1', { id: 't1', status: 'running' } as Turn)
    expect(relayStatus([ask], turns, card)).toBe('Requested from the parent')
    turns.set('t1', { id: 't1', status: end } as Turn)
    expect(relayStatus([ask], turns, card)).toBe('Parent stopped — it may not have passed this on')
  }
  // A turn not loaded yet claims nothing either.
  expect(relayStatus([ask], new Map(), card)).toBe('Requested from the parent')
})
