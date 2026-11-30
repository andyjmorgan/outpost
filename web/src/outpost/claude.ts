// A Claude Code session as the browser sees it. The host runs the CLI in stream-json mode and
// carries its stdin and stdout as byte streams; this file speaks the CLI's protocol on them:
// user messages in, assistant output, tool calls and permission requests out.

import { RpcError, type HostConnection } from './connection'

export type Item =
  | { kind: 'user'; key: string; text: string }
  | { kind: 'assistant'; key: string; text: string }
  | { kind: 'tool'; key: string; id: string; name: string; input: unknown; result?: string; isError?: boolean }
  | { kind: 'approval'; key: string; requestId: string; tool: string; input: unknown; answer?: 'allowed' | 'denied' }
  | { kind: 'notice'; key: string; text: string; tone: 'muted' | 'danger' }

/** How to start a session that does not exist yet. */
export interface FreshSession {
  cwd: string
  permissionMode?: string
  /** Start with no approvals at all (Claude Code's bypass mode). */
  skipPermissions?: boolean
  name?: string
  model?: string
  /** Sent as soon as the session is ready. */
  prompt?: string
}

export type SessionState = 'connecting' | 'idle' | 'working' | 'blocked' | 'ended'

export interface SessionSnapshot {
  state: SessionState
  items: Item[]
  error?: string
}

const enc = new TextEncoder()

function textOf(content: unknown): string {
  if (typeof content === 'string') return content
  if (!Array.isArray(content)) return ''
  return content
    .map((b: any) => (b?.type === 'text' ? b.text : typeof b === 'string' ? b : ''))
    .filter(Boolean)
    .join('\n')
}

export class ClaudeSession {
  private items: Item[] = []
  private seen = new Set<string>()
  private state: SessionState = 'connecting'
  private error?: string
  private listeners = new Set<() => void>()
  private snapshot: SessionSnapshot = { state: 'connecting', items: [] }
  private stdin?: number
  private stdinOffset = 0
  private buffer = ''
  private decoder = new TextDecoder()
  private cleanup: (() => void)[] = []
  private n = 0

  constructor(
    private conn: HostConnection,
    readonly sessionId: string,
    /** Set for a session that does not exist yet: where to start it and how. */
    private fresh?: FreshSession,
  ) {}

  subscribe = (fn: () => void) => (this.listeners.add(fn), () => this.listeners.delete(fn))
  getSnapshot = () => this.snapshot

  private emit() {
    this.snapshot = { state: this.state, items: this.items, error: this.error }
    this.listeners.forEach((l) => l())
  }

  private add(item: Item) {
    this.items = [...this.items, item]
  }

  private key(prefix: string) {
    return `${prefix}-${this.n++}`
  }

  /** Loads the transcript, then starts or rejoins the CLI. */
  async start() {
    try {
      const session = this.fresh
        ? { cwd: this.fresh.cwd, hasTranscript: false, status: 'idle', processId: undefined }
        : (await this.conn.call<{ session: any }>('claude.sessions.get', { sessionId: this.sessionId })).session
      if (session.hasTranscript) {
        const history = await this.conn.call<{ messages: any[] }>('claude.sessions.history', { sessionId: this.sessionId, limit: 200 })
        for (const m of history.messages) {
          if (m.parentToolUseId) continue
          this.seen.add(m.uuid)
          this.ingestMessage(m.role, m.content, m.uuid)
        }
      }
      let channels: { stdin?: number; stdout?: number }
      let firstPrompt: string | undefined
      try {
        const res = await this.conn.call<any>('claude.spawn', {
          sessionId: this.sessionId,
          cwd: session.cwd,
          resume: !this.fresh,
          permissionMode: this.fresh?.permissionMode,
          dangerouslySkipPermissions: this.fresh?.skipPermissions || undefined,
          name: this.fresh?.name,
          model: this.fresh?.model,
          allowOutsideHome: true,
        })
        firstPrompt = this.fresh?.prompt
        this.fresh = undefined
        channels = res.channels
        this.stdin = channels.stdin
        // A fresh CLI process: tell it this client answers its permission requests.
        this.control({ subtype: 'initialize', hooks: null })
      } catch (e) {
        if (!(e instanceof RpcError) || e.code !== 409 || !session.processId) throw e
        // Already running (another tab, or this one before a reconnect): rejoin its streams.
        const res = await this.conn.call<any>('process.reattach', { id: session.processId })
        channels = res.channels
        this.stdinOffset = res.offsets?.stdin ?? 0
      }
      this.stdin = channels.stdin
      if (channels.stdout !== undefined) {
        this.cleanup.push(
          this.conn.readStream(channels.stdout, {
            onData: (bytes) => this.onOutput(bytes),
            onEnd: () => {
              if (this.state !== 'ended') {
                this.state = 'ended'
                this.emit()
              }
            },
          }),
        )
      }
      this.state = session.status === 'busy' && channels.stdin === undefined ? 'working' : 'idle'
      this.emit()
      if (firstPrompt) this.send(firstPrompt)
    } catch (e) {
      this.state = 'ended'
      this.error = (e as Error).message
      this.emit()
    }
  }

  dispose() {
    this.cleanup.forEach((f) => f())
  }

  private write(line: unknown) {
    if (this.stdin === undefined) throw new Error('the session is not accepting input')
    this.stdinOffset = this.conn.writeStream(this.stdin, this.stdinOffset, enc.encode(JSON.stringify(line) + '\n'))
  }

  private control(request: unknown) {
    this.write({ type: 'control_request', request_id: crypto.randomUUID(), request })
  }

  send(text: string) {
    this.write({ type: 'user', message: { role: 'user', content: [{ type: 'text', text }] } })
    this.add({ kind: 'user', key: this.key('u'), text })
    this.state = 'working'
    this.emit()
  }

  interrupt() {
    this.control({ subtype: 'interrupt' })
  }

  /** Answers a permission request. Only this click allows a tool call; nothing is automatic. */
  answer(requestId: string, allow: boolean) {
    const item = this.items.find((i) => i.kind === 'approval' && i.requestId === requestId)
    if (!item || item.kind !== 'approval' || item.answer) return
    const response = allow ? { behavior: 'allow', updatedInput: item.input ?? {} } : { behavior: 'deny', message: 'The user did not allow this tool call.' }
    this.write({ type: 'control_response', response: { subtype: 'success', request_id: requestId, response } })
    this.items = this.items.map((i) => (i === item ? { ...item, answer: allow ? 'allowed' : 'denied' } : i))
    this.state = 'working'
    this.emit()
  }

  private onOutput(bytes: Uint8Array) {
    this.buffer += this.decoder.decode(bytes, { stream: true })
    let nl: number
    while ((nl = this.buffer.indexOf('\n')) >= 0) {
      const line = this.buffer.slice(0, nl).trim()
      this.buffer = this.buffer.slice(nl + 1)
      if (!line) continue
      try {
        this.onEvent(JSON.parse(line))
      } catch {
        // Not JSON: the CLI printed something else. Show it rather than drop it.
        this.add({ kind: 'notice', key: this.key('n'), text: line, tone: 'muted' })
      }
    }
    this.emit()
  }

  private onEvent(ev: any) {
    if (ev.uuid && this.seen.has(ev.uuid)) return
    if (ev.uuid) this.seen.add(ev.uuid)
    switch (ev.type) {
      case 'assistant':
      case 'user':
        if (ev.parent_tool_use_id) return
        // The CLI echoes nothing for our own prompts, so a user event here is tool results.
        this.ingestMessage(ev.type, ev.message?.content, ev.uuid, ev.type === 'user')
        if (ev.type === 'assistant') this.state = 'working'
        return
      case 'result':
        this.state = 'idle'
        if (ev.is_error) this.add({ kind: 'notice', key: this.key('n'), text: String(ev.result ?? ev.subtype ?? 'The turn failed.'), tone: 'danger' })
        return
      case 'control_request':
        if (ev.request?.subtype === 'can_use_tool') {
          this.add({ kind: 'approval', key: this.key('a'), requestId: ev.request_id, tool: ev.request.tool_name, input: ev.request.input })
          this.state = 'blocked'
        } else {
          this.write({ type: 'control_response', response: { subtype: 'error', request_id: ev.request_id, error: 'unsupported request' } })
        }
        return
      case 'control_cancel_request': {
        const id = ev.request_id
        this.items = this.items.map((i) => (i.kind === 'approval' && i.requestId === id && !i.answer ? { ...i, answer: 'denied' } : i))
        return
      }
    }
  }

  private ingestMessage(role: string, content: unknown, uuid?: string, toolResultsOnly = false) {
    const blocks: any[] = Array.isArray(content) ? content : [{ type: 'text', text: textOf(content) }]
    for (const b of blocks) {
      if (b.type === 'text' && b.text?.trim() && !toolResultsOnly) {
        this.add({ kind: role === 'assistant' ? 'assistant' : 'user', key: this.key(uuid ?? 'm'), text: b.text })
      } else if (b.type === 'tool_use') {
        this.add({ kind: 'tool', key: this.key('t'), id: b.id, name: b.name, input: b.input })
      } else if (b.type === 'tool_result') {
        const result = textOf(b.content)
        this.items = this.items.map((i) => (i.kind === 'tool' && i.id === b.tool_use_id ? { ...i, result, isError: !!b.is_error } : i))
      }
    }
  }
}
