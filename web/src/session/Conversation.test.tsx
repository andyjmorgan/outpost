import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import type { Item } from '../outpost/sessions'
import { Conversation } from './Conversation'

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

it('shows unknown and unsupported rows, including diagnostic rows saved by older hosts', () => {
  const unknown: Item = {
    id: 'unknown-row', type: 'unknown', turnId: 'turn', parentItemId: null, status: 'completed',
    body: { where: 'notification something/new', sample: '{"depth":3}', count: 2 },
  }
  const future: Item = { ...unknown, id: 'future-row', type: 'future_item', body: { depth: 4 } }
  const html = renderToStaticMarkup(
    <Conversation items={[unknown, future]} turns={new Map()} requests={new Map()} canSteer={false} onAnswer={() => {}} />,
  )
  expect(html.match(/data-shape="unknown"/g)).toHaveLength(2)
  expect(html).toContain('notification something/new, 2 times')
  expect(html).toContain('item type &quot;future_item&quot;')
})
