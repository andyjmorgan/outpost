import { renderToStaticMarkup } from 'react-dom/server'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import type { Item } from '../outpost/sessions'
import { AppBridge, MAX_ANSWERS, MAX_CALLS, MAX_HEIGHT, MAX_MESSAGE, MIN_HEIGHT, mcpApp, readAppMessage, type BridgeOptions, type McpAppCallResult } from './mcpApp'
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
      call({ app: { uri: 'ui://probe/chart' }, server: null }), // named, with no server to read it from
      call({ app: { uri: 'ui://probe/chart', html: 7 } }),
      { ...call(), type: 'command' } as Item,
    ]) {
      expect(mcpApp(item)).toBeNull()
      expect(step(item)).not.toContain(PREVIEW_FRAME)
      expect(groupConversation([item], new Map(), undefined, false, true).blocks.map((b) => b.kind)).toEqual(['work'])
    }
  })
})

describe('a view its tool only names', () => {
  it('is read from the machine: the step carries its address and server, and no frame is drawn until it is read', () => {
    flags.mcp_apps = true
    const item = call({ app: { uri: 'ui://probe/chart', structuredContent: { points: [1, 2, 3] } } })
    expect(mcpApp(item)).toEqual({ uri: 'ui://probe/chart', server: 'probe', structured: { points: [1, 2, 3] } })
    expect(groupConversation([item], new Map(), undefined, false, true).blocks.map((b) => b.kind)).toEqual(['item'])
    const html = render([item])
    expect(html).toContain('data-shape="mcp_app"')
    expect(html).toContain('data-testid="mcp-app-pending"')
    expect(html).not.toContain(PREVIEW_FRAME)
  })

  it('a view that came with its HTML keeps it, and learns its server for its calls', () => {
    expect(mcpApp(call())).toEqual({ uri: 'ui://probe/chart', html: VIEW, server: 'probe', structured: { points: [1, 2, 3] } })
  })
})

describe('messages from a view', () => {
  it('reads only JSON-RPC 2.0 requests and the notifications it knows', () => {
    expect(readAppMessage({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: {} })).toEqual({ kind: 'initialize', id: 1 })
    expect(readAppMessage({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })).toEqual({ kind: 'initialized' })
    expect(readAppMessage({ jsonrpc: '2.0', method: 'ui/notifications/size-changed', params: { height: 300 } })).toEqual({ kind: 'size', height: 300 })
    expect(readAppMessage({ jsonrpc: '2.0', id: 'x', method: 'tools/call', params: { name: 'price_pizza', arguments: { size: 'small' } } })).toEqual({ kind: 'call', id: 'x', name: 'price_pizza', args: { size: 'small' } })
    expect(readAppMessage({ jsonrpc: '2.0', id: 2, method: 'tools/call', params: { name: 'menu' } })).toEqual({ kind: 'call', id: 2, name: 'menu', args: {} })
    expect(readAppMessage({ jsonrpc: '2.0', id: 3, method: 'ping' })).toEqual({ kind: 'ping', id: 3 })
    expect(readAppMessage({ jsonrpc: '2.0', id: 4, method: 'ui/message', params: { role: 'user', content: [{ type: 'text', text: 'Open the builder.' }, { type: 'text', text: 'Please.' }] } }))
      .toEqual({ kind: 'message', id: 4, text: 'Open the builder.\nPlease.' })
    expect(readAppMessage({ jsonrpc: '2.0', id: 5, method: 'ui/open-link', params: { url: 'https://evil.example' } })).toEqual({ kind: 'refused', id: 5 })
  })

  it('reads a tool call or a message that is not what it should be as one to turn away', () => {
    for (const params of [{}, { name: '' }, { name: 7 }, { name: 'x'.repeat(300) }, { name: 'menu', arguments: [1] }, { name: 'menu', arguments: 'all' }]) {
      expect(readAppMessage({ jsonrpc: '2.0', id: 1, method: 'tools/call', params }), JSON.stringify(params)).toEqual({ kind: 'refused', id: 1 })
    }
    // A message that is not the person's own plain text has no text to show them.
    for (const params of [
      {},
      { role: 'assistant', content: [{ type: 'text', text: 'hi' }] },
      { role: 'user', content: [] },
      { role: 'user', content: 'hi' },
      { role: 'user', content: [{ type: 'text', text: 'hi' }, { type: 'image', data: 'AAAA', mimeType: 'image/png' }] },
      { role: 'user', content: [{ type: 'text', text: 7 }] },
      { role: 'user', content: [{ type: 'text', text: '   ' }] },
      { role: 'user', content: [{ type: 'text', text: 'x'.repeat(MAX_MESSAGE + 1) }] },
    ]) {
      expect(readAppMessage({ jsonrpc: '2.0', id: 1, method: 'ui/message', params }), JSON.stringify(params)).toEqual({ kind: 'message', id: 1, text: '' })
    }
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
  const bridge = (can: Pick<BridgeOptions, 'call' | 'message'> = {}) => {
    const posted: Record<string, unknown>[] = []
    const heights: number[] = []
    const bridge = new AppBridge({
      setHeight: (h) => heights.push(h), theme: () => 'dark',
      input: { range: 'week' }, output: 'Chart shown.', structured: { points: [1, 2, 3] },
      ...can,
    })
    const b = { hear: (data: unknown) => bridge.hear(data, (m) => posted.push(m as Record<string, unknown>)) }
    return { b, posted, heights }
  }

  it('with nothing the page can do for it, offers no capabilities, and hands over the call once, after the view is initialized', () => {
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

  const ready = (b: { hear: (data: unknown) => void }, posted: unknown[]) => {
    b.hear({ jsonrpc: '2.0', id: 'init', method: 'ui/initialize', params: {} })
    b.hear({ jsonrpc: '2.0', method: 'ui/notifications/initialized' })
    posted.length = 0
  }
  const settled = () => new Promise((r) => setTimeout(r, 0))

  it('offers tool calls and messages only where the page can do them', () => {
    const { b, posted } = bridge({ call: async () => ({ content: [] }), message: async () => true })
    b.hear({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: {} })
    expect((posted[0].result as Record<string, unknown>).hostCapabilities).toEqual({ serverTools: {}, message: { text: {} } })
    const only = bridge({ call: async () => ({ content: [] }) })
    only.b.hear({ jsonrpc: '2.0', id: 1, method: 'ui/initialize', params: {} })
    expect((only.posted[0].result as Record<string, unknown>).hostCapabilities).toEqual({ serverTools: {} })
  })

  it('runs a tool call for the view and answers with its result, or with the failure as a result', async () => {
    const calls: unknown[] = []
    const { b, posted } = bridge({
      call: async (tool, args) => {
        calls.push([tool, args])
        if (tool === 'offline') throw new Error('The machine is offline.')
        return { content: [{ type: 'text', text: '$8.50' }], structuredContent: { total: '$8.50' }, isError: false }
      },
    })
    // Not before the handshake: a page that never said who it is gets nothing done for it.
    b.hear({ jsonrpc: '2.0', id: 0, method: 'tools/call', params: { name: 'price_pizza' } })
    expect(calls).toEqual([])
    ready(b, posted)
    b.hear({ jsonrpc: '2.0', id: 1, method: 'tools/call', params: { name: 'price_pizza', arguments: { size: 'small' } } })
    b.hear({ jsonrpc: '2.0', id: 2, method: 'tools/call', params: { name: 'offline' } })
    b.hear({ jsonrpc: '2.0', id: 3, method: 'ping' })
    await settled()
    expect(calls).toEqual([['price_pizza', { size: 'small' }], ['offline', {}]])
    expect(posted).toEqual([
      { jsonrpc: '2.0', id: 3, result: {} },
      { jsonrpc: '2.0', id: 1, result: { content: [{ type: 'text', text: '$8.50' }], structuredContent: { total: '$8.50' }, isError: false } },
      { jsonrpc: '2.0', id: 2, result: { content: [{ type: 'text', text: 'The machine is offline.' }], isError: true } },
    ])
  })

  it('runs only so many tool calls at once', async () => {
    const waiting: ((r: McpAppCallResult) => void)[] = []
    const { b, posted } = bridge({ call: () => new Promise((r) => waiting.push(r)) })
    ready(b, posted)
    for (let i = 0; i < MAX_CALLS + 2; i++) b.hear({ jsonrpc: '2.0', id: i, method: 'tools/call', params: { name: 'slow' } })
    expect(waiting).toHaveLength(MAX_CALLS)
    expect(posted.map((m) => (m.error as { code: number }).code)).toEqual([-32000, -32000])
    waiting[0]({ content: [] })
    await settled()
    b.hear({ jsonrpc: '2.0', id: 'next', method: 'tools/call', params: { name: 'slow' } })
    expect(waiting).toHaveLength(MAX_CALLS + 1)
  })

  it('asks the person before a message is sent, one at a time, and says whether it was', async () => {
    const asked: { text: string; settle: (sent: boolean) => void }[] = []
    const { b, posted } = bridge({ message: (text) => new Promise((settle) => asked.push({ text, settle })) })
    ready(b, posted)
    const say = (id: number, text: string) => b.hear({ jsonrpc: '2.0', id, method: 'ui/message', params: { role: 'user', content: [{ type: 'text', text }] } })
    say(1, 'Open the builder.')
    say(2, 'And another thing.') // while the first waits: turned down, not queued
    b.hear({ jsonrpc: '2.0', id: 3, method: 'ui/message', params: { role: 'user', content: [{ type: 'image', data: 'AAAA' }] } })
    expect(asked.map((a) => a.text)).toEqual(['Open the builder.'])
    expect(posted).toEqual([{ jsonrpc: '2.0', id: 2, result: { isError: true } }, { jsonrpc: '2.0', id: 3, result: { isError: true } }])
    asked[0].settle(true)
    await settled()
    expect(posted[2]).toEqual({ jsonrpc: '2.0', id: 1, result: {} })
    say(4, 'Cancel it.')
    asked[1].settle(false)
    await settled()
    expect(posted[3]).toEqual({ jsonrpc: '2.0', id: 4, result: { isError: true } })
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
