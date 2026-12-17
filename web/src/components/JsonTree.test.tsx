import { renderToStaticMarkup } from 'react-dom/server'
import { expect, it } from 'vitest'
import { JsonBlock, JsonTree, parseJson } from './JsonTree'

it('detects JSON objects and arrays from structured values or strings, ignoring scalars and invalid text', () => {
  const obj = { action: 'list', count: 2 }
  expect(parseJson(obj)).toBe(obj)
  expect(parseJson([1, 2])).toEqual([1, 2])
  expect(parseJson('  {"schedules":[{"id":"sch_1"}]} \n')).toEqual({ schedules: [{ id: 'sch_1' }] })
  expect(parseJson('[{"number":12,"title":"Codex adapter"}]')).toEqual([{ number: 12, title: 'Codex adapter' }])
  expect(parseJson('{}')).toEqual({})
  expect(parseJson('[]')).toEqual([])

  expect(parseJson('42')).toBeNull()
  expect(parseJson('true')).toBeNull()
  expect(parseJson('null')).toBeNull()
  expect(parseJson('"plain string"')).toBeNull()
  expect(parseJson('module github.com/example/outpost')).toBeNull()
  expect(parseJson('{"truncated": ')).toBeNull()
  expect(parseJson('{"a":1} trailing')).toBeNull()
  expect(parseJson('')).toBeNull()
  expect(parseJson(null)).toBeNull()
  expect(parseJson(undefined)).toBeNull()
  expect(parseJson(123)).toBeNull()
})

it('highlights JSON value types with design-system tokens and opens compact payloads', () => {
  const html = renderToStaticMarkup(
    <JsonBlock
      value={{
        schedules: [
          {
            id: 'sch_1',
            revision: 3,
            active: true,
            lastError: null,
          },
        ],
      }}
    />,
  )
  expect(html).toContain('data-json-viewer=""')
  expect(html).toContain('data-view="tree"')
  expect(html).toContain('text-success">&quot;sch_1&quot;')
  expect(html).toContain('text-info">3<')
  expect(html).toContain('text-plum">true<')
  expect(html).toContain('text-faint-foreground">null<')
  expect(html).toContain('aria-label="Show raw JSON"')
  expect(html).toContain('aria-label="Copy JSON"')
})

it('collapses large payloads at depth while keeping single-key and single-item labels singular', () => {
  const sessions = Array.from({ length: 12 }, (_, i) => ({
    id: `ses_${i}`,
    title: `Session ${i}`,
    status: 'idle',
    meta: { only: 1 },
    tags: ['a'],
  }))
  const html = renderToStaticMarkup(<JsonTree value={sessions} />)
  expect(html).toContain('5 keys')
  expect(html).not.toContain('ses_0')
})

it('marks error JSON blocks with a subtle danger hairline', () => {
  const html = renderToStaticMarkup(<JsonBlock value={{ error: 'not_found', status: 404 }} error />)
  expect(html).toContain('border-danger/20')
  expect(html).toContain('text-success">&quot;not_found&quot;')
})
