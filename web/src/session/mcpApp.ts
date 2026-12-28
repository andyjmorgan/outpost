// An MCP App: the view an MCP tool returned with its result (a ui:// resource holding HTML),
// which the host passes on as the tool body's "app" (internal/host/harness/mcpapp). The view is
// a third party's HTML, so it is drawn only in the sandboxed preview frame (McpAppView.tsx), and
// only shown: what it says is read here, and almost all of it is turned away.

import type { Item } from '../outpost/sessions'

export interface McpApp {
  uri: string
  html: string
  /** The result's structuredContent, which the view is handed with the result. */
  structured?: unknown
}

/** The view a finished tool call returned, or null. Behind the mcp_apps switch, which the caller checks. */
export function mcpApp(item: Item): McpApp | null {
  if (item.type !== 'tool' || item.status !== 'completed' || item.body?.isError) return null
  const app = item.body?.app
  if (!app || typeof app !== 'object') return null
  const { uri, html, structuredContent } = app as Record<string, unknown>
  if (typeof uri !== 'string' || !uri.startsWith('ui://') || typeof html !== 'string' || !html.trim()) return null
  return structuredContent === undefined || structuredContent === null ? { uri, html } : { uri, html, structured: structuredContent }
}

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
  // A request for anything else: tool calls, messages, links, resources, model context.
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
    return data.method === 'ui/initialize' ? { kind: 'initialize', id: data.id as Id } : { kind: 'refused', id: data.id as Id }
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
}

/**
 * The host's half of the MCP Apps handshake, as little of it as showing a view takes. It offers
 * no capabilities: the view is told the call's arguments and result once, may set its height,
 * and gets "method not found" for anything it asks.
 */
export class AppBridge {
  private initialized = false
  private delivered = false
  private answers = 0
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
            hostCapabilities: {},
            hostContext: {
              theme: this.o.theme(),
              displayMode: 'inline',
              availableDisplayModes: ['inline'],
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
      case 'refused':
        if (this.answers >= MAX_ANSWERS) return
        this.answers++
        this.post({ jsonrpc: '2.0', id: m.id, error: { code: -32601, message: 'Outpost only shows this view.' } })
        return
    }
  }

  /** Tells an initialized view the theme changed. */
  themeChanged() {
    if (this.initialized) this.post({ jsonrpc: '2.0', method: 'ui/notifications/host-context-changed', params: { theme: this.o.theme() } })
  }
}
