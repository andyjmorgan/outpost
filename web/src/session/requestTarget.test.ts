import { expect, it } from 'vitest'
import { chatPath, requestPath, type Item, type Request } from '../outpost/sessions'
import { requestTarget } from './requestTarget'

const request = { id: 'r', itemId: 'question', status: 'pending' } as Request
const item = (id: string, type: string, parentItemId: string | null = null): Item => ({ id, type, parentItemId, status: 'waiting', body: {} })

it('keeps the exact request in ordinary and named-agent attention links', () => {
  expect(chatPath('h', { id: 's' }, 'r')).toBe('/machines/h/sessions/s?request=r')
  expect(chatPath('h', { id: 's', agent: {} } as any, 'r')).toBe('/agents/h/s?request=r')
  expect(chatPath('h', { id: 's' })).toBe('/machines/h/sessions/s')
  expect(requestPath('/session?request=old&tab=1', 'r&2')).toBe('/session?request=r%262&tab=1')
})

it('opens a Claude child without a childSessionId, including a nested child', () => {
  const outer = item('outer', 'subagent')
  const child = item('child', 'subagent', 'outer')
  const question = item('question', 'request', 'child')
  expect(requestTarget(request, [outer, child, question])).toEqual({ kind: 'child', item: child })
  expect(requestTarget(request, [child, question])).toEqual({ kind: 'child', item: child })
})

it('reads missing history instead of guessing that a request belongs to the parent', () => {
  const question = item('question', 'request', 'child')
  expect(requestTarget(request, [])).toEqual({ kind: 'missing' })
  expect(requestTarget(request, [question])).toEqual({ kind: 'missing' })
  expect(requestTarget(request, [item('question', 'request')])).toEqual({ kind: 'parent' })
})

it('does not replace a stale or resolved target with another pending question', () => {
  const other = item('other', 'request')
  expect(requestTarget(undefined, [other])).toEqual({ kind: 'ended' })
  for (const status of ['resolved', 'cancelled', 'expired'] as const) {
    expect(requestTarget({ ...request, status }, [other])).toEqual({ kind: 'ended' })
  }
})

it('walks intervening items and refuses broken cycles', () => {
  const child = item('child', 'subagent')
  const question = item('question', 'request', 'tool')
  expect(requestTarget(request, [child, item('tool', 'tool', 'child'), question])).toEqual({ kind: 'child', item: child })
  expect(requestTarget(request, [item('tool', 'tool', 'question'), question])).toEqual({ kind: 'missing' })
})
