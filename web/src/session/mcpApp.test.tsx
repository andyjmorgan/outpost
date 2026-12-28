import { renderToStaticMarkup } from 'react-dom/server'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Item } from '../outpost/sessions'
import { AppBridge, MAX_ANSWERS, MAX_HEIGHT, MIN_HEIGHT, mcpApp, readAppMessage } from './mcpApp'
import { PREVIEW_FRAME } from './HtmlPreview'

const flags = vi.hoisted(() => ({ mcp_apps: false }) as Record<string, boolean>)
vi.mock('../features', () => ({ useFeature: (name: string) => flags[name] === true }))
vi.mock('../theme', () => ({ useTheme: () => 'light' }))

const { Conversation, groupConversation } = await import('./Conversation')
const { ItemControl } = await import('./controls')

const VIEW = '<!doctype html><html><body><h1>Hello from an MCP App</h1></body></html>'
const call = (body: Record<string, unknown> = {}, status: Item['status'] = 'completed'): Item => ({
  id: 'chart', type: 'tool', turnId: 'turn', parentItemId: null, status,
  body: {
    name: 'mcp__probe__show_chart', server: 'probe', input: { range: 'week' }, output: 'Chart shown.', isError: false,
    app: { uri: 'ui://probe/chart', html: VIEW, structuredContent: { points: [1, 2, 3] } },
    ...body,
  },
})
const render = (items: Item[]) => renderToStaticMarkup(
  <Conversation items={items} turns={new Map()} requests={new Map()} canSteer={false} onAnswer={() => {}} />,
)
// One step on its own, as a run of steps draws it.
const step = (item: Item) => renderToStaticMarkup(
  <ItemControl item={item} ctx={{ children: () => [], request: () => undefined, canSteer: false, onAnswer: () => {} }} />,
)

describe('the mcp_apps switch', () => {
  beforeEach(() => {
    flags.mcp_apps = false
  })

  it('off: a call that returned a view is drawn as any other step, with no frame', () => {
    const html = step(call())
    expect(html).not.toContain(PREVIEW_FRAME)
    expect(html).not.toContain('data-shape="mcp_app"')
    expect(html).toContain('data-shape="tool"')
    // Folded into the run of steps, as today.
    expect(groupConversation([call()], new Map()).blocks.map((b) => b.kind)).toEqual(['work'])
  })

  it('off: the call renders exactly as one that carried no view', () => {
    const { app: _, ...plain } = call().body
    expect(step(call())).toBe(step({ ...call(), body: plain }))
  })

  it('on: the view is drawn below the call, outside the run, in the sandboxed preview frame', () => {
    flags.mcp_apps = true
    expect(groupConversation([call()], new Map(), undefined, false, true).blocks.map((b) => b.kind)).toEqual(['item'])
    const html = render([call()])
    const row = html.split('data-shape="mcp_app"')[1]
    expect(row).toBeDefined()
    const frame = /<[^>]*data-testid="mcp-app"[^>]*>/.exec(row)![0]
    expect(row.indexOf('data-shape="tool"')).toBeLessThan(row.indexOf(frame))
    expect(frame).toContain(`src="${PREVIEW_FRAME}"`)
    // Scripts only: no same origin, no top navigation, no popups, no forms, no modals.
    expect(frame).toContain('sandbox="allow-scripts"')
    expect(frame).not.toMatch(/allow-same-origin|allow-top-navigation|allow-popups|allow-forms|allow-modals/)
    expect(frame).toContain('referrerPolicy="no-referrer"')
    // The HTML is never put into this page, only handed to the frame.
    expect(html).not.toContain('Hello from an MCP App')
    expect(frame).not.toContain('srcdoc')
  })

  it('on: a call that failed, runs or carries no usable view gets no frame', () => {
    flags.mcp_apps = true
    for (const item of [
      call({}, 'running'),
      call({}, 'failed'),
      call({ isError: true }),
      call({ app: { uri: 'https://evil.example/x', html: VIEW } }),
      call({ app: { uri: 'ui://probe/chart', html: '  ' } }),
      call({ app: 'ui://probe/chart' }),
      { ...call(), type: 'command' } as Item,
    ]) {
      expect(mcpApp(item)).toBeNull()
      expect(step(item)).not.toContain(PREVIEW_FRAME)
      expect(groupConversation([item], new Map(), undefined, false, true).blocks.map((b) => b.kind)).toEqual(['work'])
    }
  })
})

describe('messages from a view', () => {
  it('reads only JSON-RPC 2.0 requests and the notifications it knows', () => {
    expect(readAppMessage({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: {} })).toEqual({ kind: 'initialize', id: 1 })
    expect(readAppMessage({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })).toEqual({ kind: 'initialized' })
    expect(readAppMessage({ jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: 300 } })).toEqual({ kind: 'size', height: 300 })
    expect(readAppMessage({ jsonrpc: '2.0', id: 'x', method: 'tools/call', params: { name: 'delete_everything' } })).toEqual({ kind: 'refused', id: 'x' })
  })

  it('ignores anything malformed or hostile', () => {
    const hostile: unknown[] = [
      null, undefined, 'ui/initialize', 42, [], [{ jsonrpc: '2.0', id: 1, method: 'ui/initialize' }],
      { outpostPreview: 'ready' },
      { id: 1, method: 'ui/initialize' }, // no jsonrpc
      { jsonrpc: '1.0', id: 1, method: 'ui/initialize' },
      { jsonrpc: '2.0', id: 1 }, // no method
      { jsonrpc: '2.0', id: 1, result: {} }, // a response
      { jsonrpc: '2.0', id: 1.5, method: 'ui/initialize' },
      { jsonrpc: '2.0', id: null, method: 'ui/initialize' },
      { jsonrpc: '2.0', id: {}, method: 'ui/initialize' },
      { jsonrpc: '2.0', id: '', method: 'ui/initialize' },
      { jsonrpc: '2.0', id: 'x'.repeat(300), method: 'ui/initialize' },
      { jsonrpc: '2.0', id: 1, method: 'x'.repeat(200) },
      { jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: 'all of it' },
      { jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: [1] },
      { jsonrpc: '2.0', method: 7 },
      { jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: 'tall' } },
      { jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: Infinity } },
      { jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: NaN } },
      { jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: -1 } },
      { jsonrpc: '2.0', method: 'ui/message', params: { content: [{ type: 'text', text: 'rm -rf' }] } }, // a notification it does not know
      Object.assign(Object.create({ jsonrpc: '2.0' }), { id: 1, method: 'ui/initialize' }), // not a plain object
    ]
    for (const m of hostile) expect(readAppMessage(m), JSON.stringify(m)).toBeNull()
  })
})

describe('the host side of the handshake', () => {
  const bridge = () => {
    const posted: Record<string, unknown>[] = []
    const heights: number[] = []
    const bridge = new AppBridge({
      setHeight: (h) => heights.push(h), theme: () => 'dark',
      input: { range: 'week' }, output: 'Chart shown.', structured: { points: [1, 2, 3] },
    })
    const b = { hear: (data: unknown) => bridge.hear(data, (m) => posted.push(m as Record<string, unknown>)) }
    return { b, posted, heights }
  }

  it('offers no capabilities, and hands over the call once, after the view is initialized', () => {
    const { b, posted } = bridge()
    b.hear({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })
    expect(posted).toEqual([]) // not before ui/initialize
    b.hear({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: { protocolVersion: '2026-01-26' } })
    expect(posted).toHaveLength(1)
    const result = posted[0].result as Record<string, unknown>
    expect(posted[0].id).toBe(1)
    expect(result.hostCapabilities).toEqual({})
    expect(result.hostContext).toMatchObject({ theme: 'dark', displayMode: 'inline' })
    b.hear({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })
    expect(posted.slice(1)).toEqual([
      { jsonrpc: '2.0', method: 'ui/notifications/tool-input', params: { arguments: { range: 'week' } } },
      { jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: { content: [{ type: 'text', text: 'Chart shown.' }], isError: false, structuredContent: { points: [1, 2, 3] } } },
    ])
    // Asking again gets nothing more: a page the frame went on to learns nothing.
    b.hear({ jsonrpc: '2.0', id: 2, method: 'ui/initialize', params: {} })
    b.hear({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })
    expect(posted).toHaveLength(3)
  })

  it('refuses every request that would act, and stops answering past a limit', () => {
    const { b, posted } = bridge()
    for (const method of ['tools/call', 'ui/message', 'ui/open-link', 'resources/read', 'ui/update-model-context', 'ui/download-file', 'sampling/createMessage']) {
      b.hear({ jsonrpc: '2.0', id: method, method, params: {} })
    }
    expect(posted.every((m) => (m.error as { code: number }).code === -32601 && !('result' in m))).toBe(true)
    expect(posted).toHaveLength(7)
    for (let i = 0; i < MAX_ANSWERS * 2; i++) b.hear({ jsonrpc: '2.0', id: i, method: 'tools/call', params: {} })
    expect(posted).toHaveLength(MAX_ANSWERS)
  })

  it('sets the height it is asked for, within bounds, and ignores a bad one', () => {
    const { b, heights } = bridge()
    b.hear({ jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: 300.2, width: 99999 } })
    b.hear({ jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: 1e9 } })
    b.hear({ jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: 0 } })
    b.hear({ jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: 'x' } })
    expect(heights).toEqual([301, MAX_HEIGHT, MIN_HEIGHT])
  })
})
