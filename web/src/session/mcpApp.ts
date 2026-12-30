// An MCP App (SEP-1865): the view of an MCP tool, a ui:// resource holding HTML. The machine
// passes it on as the tool body's "app" (internal/host/harness/mcpapp): whole, when it came back
// inside the result, or as the address the tool names in tools/list (_meta.ui.resourceUri),
// which is then read from the machine (session.mcpAppView). The view is a third party's HTML,
// so it is drawn only in the sandboxed preview frame (McpAppView.tsx). What it says is read
// here. It is offered what an McpAppHost can do, and nothing else: calling its own server's
// tools (the machine decides which, and whether the person is asked), and proposing a message,
// which only the person sends. Everything else is turned away.

import type { Item } from '../outpost/sessions'

export interface McpApp {
  uri: string
  /** Absent: the tool names the view, and it is read from the machine. */
  html?: string
  /** The tool's server, as its step names it: where the view is read and its calls go. */
  server?: string
  /** The result's structuredContent, which the view is handed with the result. */
  structured?: unknown
}

/** The view a finished tool call returned, or null. Behind the mcp_apps switch, which the caller checks. */
export function mcpApp(item: Item): McpApp | null {
  if (item.type !== 'tool' || item.status !== 'completed' || item.body?.isError) return null
  const app = item.body?.app
  if (!app || typeof app !== 'object') return null
  const { uri, html, structuredContent } = app as Record<string, unknown>
  if (typeof uri !== 'string' || !uri.startsWith('ui://')) return null
  const server = typeof item.body?.server === 'string' && item.body.server ? item.body.server : undefined
  const out: McpApp = { uri }
  if (html !== undefined) {
    if (typeof html !== 'string' || !html.trim()) return null
    out.html = html
  } else if (!server) return null // a view that is only named can only be read from its server
  if (server) out.server = server
  if (structuredContent !== undefined && structuredContent !== null) out.structured = structuredContent
  return out
}

/** A tools/call result, as a view is handed it. */
export interface McpAppCallResult {
  content: unknown[]
  structuredContent?: unknown
  isError?: boolean
}

/**
 * What the page can do for the views of one session. Each is absent where it cannot be done:
 * an older machine, or a browser that may only look.
 */
export interface McpAppHost {
  /** Reads the view a tool names, from the machine. */
  view?: (server: string, uri: string) => Promise<{ html: string }>
  /** Runs a tool of the view's own server for it. The machine decides whether it may. */
  call?: (server: string, tool: string, args: Record<string, unknown>) => Promise<McpAppCallResult>
  /** Sends a message the person agreed to, as their own. */
  send?: (text: string) => Promise<void>
}

/** The longest message a view may propose, and the most tool calls it may have running. */
export const MAX_MESSAGE = 4000
export const MAX_CALLS = 4

/** The heights a view may ask for, in CSS pixels. Its width is always the column's. */
export const MIN_HEIGHT = 48
export const MAX_HEIGHT = 720
/** Its height before it says. */
export const START_HEIGHT = 160
/** The most requests a view is answered, each with a refusal. Past that it is not answered. */
export const MAX_ANSWERS = 64

/** The MCP Apps protocol version this host speaks (@modelcontextprotocol/ext-apps). */
export const PROTOCOL_VERSION = '2026-01-26'

type Id = string | number

/** What a message from a view is taken to be. Anything else is dropped unanswered. */
export type AppMessage =
  | { kind: 'initialize'; id: Id }
  | { kind: 'initialized' }
  | { kind: 'size'; height: number }
  | { kind: 'ping'; id: Id }
  | { kind: 'call'; id: Id; name: string; args: Record<string, unknown> }
  /** A message the view proposes; text is empty when it carried anything but text. */
  | { kind: 'message'; id: Id; text: string }
  // A request for anything else: links, downloads, resources, model context, display modes.
  | { kind: 'refused'; id: Id }
  | null

const plain = (v: unknown): v is Record<string, unknown> =>
  typeof v === 'object' && v !== null && !Array.isArray(v) && Object.getPrototypeOf(v) === Object.prototype

const validId = (v: unknown): v is Id =>
  (typeof v === 'string' && v.length > 0 && v.length <= 256) || (typeof v === 'number' && Number.isSafeInteger(v))

/** Reads one message from a view: JSON-RPC 2.0, a request or a notification, nothing else. */
export function readAppMessage(data: unknown): AppMessage {
  if (!plain(data) || data.jsonrpc !== '2.0' || typeof data.method !== 'string' || data.method.length > 128) return null
  const hasId = 'id' in data
  if (hasId && !validId(data.id)) return null
  if (data.params !== undefined && !plain(data.params)) return null
  const params = data.params ?? {}
  if (hasId) {
    const id = data.id as Id
    switch (data.method) {
      case 'ui/initialize':
        return { kind: 'initialize', id }
      case 'ping':
        return { kind: 'ping', id }
      case 'tools/call': {
        const args = params.arguments ?? {}
        if (typeof params.name !== 'string' || !params.name || params.name.length > 256 || !plain(args)) return { kind: 'refused', id }
        return { kind: 'call', id, name: params.name, args }
      }
      case 'ui/message': {
        const blocks = Array.isArray(params.content) ? params.content : []
        const text = params.role === 'user' && blocks.length > 0 && blocks.every((b) => plain(b) && b.type === 'text' && typeof b.text === 'string')
          ? blocks.map((b) => (b as { text: string }).text).join('\n').trim()
          : ''
        return { kind: 'message', id, text: text.length <= MAX_MESSAGE ? text : '' }
      }
      default:
        return { kind: 'refused', id }
    }
  }
  switch (data.method) {
    case 'ui/notifications/initialized':
      return { kind: 'initialized' }
    case 'ui/notifications/size-changed': {
      const h = params.height
      return typeof h === 'number' && Number.isFinite(h) && h >= 0 ? { kind: 'size', height: h } : null
    }
    default:
      return null
  }
}

export const clampHeight = (h: number) => Math.min(MAX_HEIGHT, Math.max(MIN_HEIGHT, Math.ceil(h)))

export interface BridgeOptions {
  setHeight: (height: number) => void
  theme: () => 'light' | 'dark'
  /** The call's arguments and result, as the view is told them once. */
  input: unknown
  output: string
  structured?: unknown
  /** Runs a tool of the view's server for it. Absent: the view is not offered tool calls. */
  call?: (tool: string, args: Record<string, unknown>) => Promise<McpAppCallResult>
  /**
   * Shows the person a message the view wants sent as theirs; resolves true once they sent it,
   * false when they did not. Absent: the view is not offered messages.
   */
  message?: (text: string) => Promise<boolean>
}

/**
 * The host's half of MCP Apps. The view is told the call's arguments and result once and may
 * set its height. It is offered tool calls on its own server and messages only where the page
 * can do them (BridgeOptions), and gets "method not found" for anything else it asks.
 */
export class AppBridge {
  private initialized = false
  private delivered = false
  private answers = 0
  private calls = 0
  private asking = false
  private post: (message: unknown) => void = () => {}
  constructor(private readonly o: BridgeOptions) {}

  /** Hears one message from the view's frame; post answers that frame, and only it. */
  hear(data: unknown, post: (message: unknown) => void) {
    const m = readAppMessage(data)
    if (!m) return
    this.post = post
    switch (m.kind) {
      case 'initialize':
        // Once: a page the frame went on to would get nothing.
        if (this.initialized) return
        this.initialized = true
        this.post({
          jsonrpc: '2.0',
          id: m.id,
          result: {
            protocolVersion: PROTOCOL_VERSION,
            hostInfo: { name: 'Outpost', version: '1' },
            hostCapabilities: {
              ...(this.o.call ? { serverTools: {} } : {}),
              ...(this.o.message ? { message: { text: {} } } : {}),
            },
            hostContext: {
              theme: this.o.theme(),
              displayMode: 'inline',
              availableDisplayModes: ['inline'],
              containerDimensions: { maxHeight: MAX_HEIGHT },
              platform: 'web',
              locale: typeof navigator === 'undefined' ? undefined : navigator.language,
            },
          },
        })
        return
      case 'initialized': {
        if (!this.initialized || this.delivered) return
        this.delivered = true
        const args = plain(this.o.input) ? this.o.input : {}
        this.post({ jsonrpc: '2.0', method: 'ui/notifications/tool-input', params: { arguments: args } })
        const result: Record<string, unknown> = { content: this.o.output ? [{ type: 'text', text: this.o.output }] : [], isError: false }
        if (this.o.structured !== undefined) result.structuredContent = this.o.structured
        this.post({ jsonrpc: '2.0', method: 'ui/notifications/tool-result', params: result })
        return
      }
      case 'size':
        this.o.setHeight(clampHeight(m.height))
        return
      case 'ping':
        if (this.initialized) this.post({ jsonrpc: '2.0', id: m.id, result: {} })
        return
      case 'call': {
        const call = this.o.call
        if (!this.initialized || !call) return this.refuse(m.id)
        // A view that asks faster than its server answers is told so, not queued without end.
        if (this.calls >= MAX_CALLS) return this.fail(m.id, 'Too many tool calls at once.')
        this.calls++
        const post = this.post
        call(m.name, m.args)
          .then(
            (r) => post({ jsonrpc: '2.0', id: m.id, result: { content: Array.isArray(r.content) ? r.content : [], ...(plain(r.structuredContent) ? { structuredContent: r.structuredContent } : {}), isError: r.isError === true } }),
            // Not reaching the tool is the call failing, which a view reads as a result.
            (e: unknown) => post({ jsonrpc: '2.0', id: m.id, result: { content: [{ type: 'text', text: e instanceof Error ? e.message : 'The tool could not be called.' }], isError: true } }),
          )
          .finally(() => this.calls--)
        return
      }
      case 'message': {
        const message = this.o.message
        if (!this.initialized || !message) return this.refuse(m.id)
        // One question to the person at a time, and never for something that is not plain text.
        if (!m.text || this.asking) return this.post({ jsonrpc: '2.0', id: m.id, result: { isError: true } })
        this.asking = true
        const post = this.post
        message(m.text)
          .then((sent) => post({ jsonrpc: '2.0', id: m.id, result: sent ? {} : { isError: true } }), () => post({ jsonrpc: '2.0', id: m.id, result: { isError: true } }))
          .finally(() => (this.asking = false))
        return
      }
      case 'refused':
        return this.refuse(m.id)
    }
  }

  private fail(id: Id, message: string) {
    this.post({ jsonrpc: '2.0', id, error: { code: -32000, message } })
  }

  /** Turns a request away, up to a limit: past it a view that keeps asking hears nothing. */
  private refuse(id: Id) {
    if (this.answers >= MAX_ANSWERS) return
    this.answers++
    this.post({ jsonrpc: '2.0', id, error: { code: -32601, message: 'Outpost does not offer this to a view.' } })
  }

  /** Tells an initialized view the theme changed. */
  themeChanged() {
    if (this.initialized) this.post({ jsonrpc: '2.0', method: 'ui/notifications/host-context-changed', params: { theme: this.o.theme() } })
  }
}
