import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import type { Item } from '../outpost/sessions'
import { Conversation, visibleConversationItem } from './Conversation'

it('shows the counted divider once when an older host recorded overlapping compaction updates', () => {
  const first: Item = {
    id: 'first', type: 'compaction', turnId: 'turn', parentItemId: null, status: 'completed', body: {},
    startedAt: '2026-12-03T07:33:00Z', endedAt: '2026-12-03T07:34:30Z',
  }
  const result = {
    ...first, id: 'result', body: { before: 175000, after: 17700 },
    startedAt: '2026-12-03T07:33:50Z', endedAt: '2026-12-03T07:34:00Z',
  }
  const render = (items: Item[]) => renderToStaticMarkup(
    <Conversation items={items} turns={new Map()} requests={new Map()} canSteer={false} onAnswer={() => {}} />,
  )

  const saved = render([first, result])
  expect(saved.match(/Earlier turns summarised/g)).toHaveLength(1)
  expect(saved).toContain('175k → 17.7k tokens')
  expect(render([{ ...first, endedAt: '2026-12-03T07:33:20Z' }, result]).match(/Earlier turns summarised/g)).toHaveLength(2)
  expect(render([first, { ...result, turnId: 'other' }]).match(/Earlier turns summarised/g)).toHaveLength(2)
})

it('hides unsupported rows in saved sessions and preserves ordinary tool calls', () => {
  const codex = { harness: 'codex' } as const
  const tool: Item = {
    id: 'tool-row', nativeId: 'native1', type: 'tool', status: 'completed', parentItemId: null,
    body: { name: 'lookup', server: null, input: { type: 'lookup', id: 'target1' }, output: '', isError: false },
  }
  const fallback = { ...tool, body: { ...tool.body, input: { type: 'lookup', id: tool.nativeId } } }
  expect(visibleConversationItem({ ...tool, type: 'unknown' }, codex)).toBe(false)
  expect(visibleConversationItem({ ...tool, type: 'future_item' }, codex)).toBe(false)
  expect(visibleConversationItem(fallback, codex)).toBe(false)
  expect(visibleConversationItem({ ...fallback, nativeId: null }, { ...codex, forkedFrom: { sessionId: 'source', turnId: 't', title: 'Source', nativeId: 'thread' } })).toBe(false)
  expect(visibleConversationItem(tool, codex)).toBe(true)
  expect(visibleConversationItem(fallback, { harness: 'claude' })).toBe(true)
})
