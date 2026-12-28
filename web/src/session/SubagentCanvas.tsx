import { useContext, useEffect, useLayoutEffect, useRef, useState } from 'react'
import * as Dialog from '@radix-ui/react-dialog'
import { ArrowLeft, ArrowUp, CornerDownLeft, ListCollapse, Plus, X } from 'lucide-react'
import type { ClaudeHistoryMessage } from '@wire/hostWire'
import type { HostConnection } from '../outpost/connection'
import { refusal, type Item, type Request } from '../outpost/sessions'
import { usePreferences } from '../preferences'
import { Button } from '../ui/components/button'
import { TRANSCRIPT_TYPES, type Ctx } from './controls'
import { Conversation, revealItem } from './Conversation'
import { AgentNavigation, AgentStop, StatusMark, agentState, stoppable, type AgentSelection } from './SubagentCard'
import { imagesIn } from './attachments'
import { useAttachments } from './useAttachments'
import { SubagentIdentity } from './SubagentHeader'
import type { ChildRoute } from './subagentRoute'

// Keep the Claude transcript in chronological order. A result completes the original tool row.
function transcriptItems(messages: ClaudeHistoryMessage[]): Item[] {
  const items: Item[] = []
  const tools = new Map<string, Item>()
  for (const message of messages) {
    const blocks = Array.isArray(message.content) ? message.content : [{ type: 'text', text: message.content }]
    for (const [index, block] of blocks.entries()) {
      if (!block || typeof block !== 'object') continue
      const item: Item = {
        id: message.uuid + ':' + index,
        type: '',
        status: 'completed',
        parentItemId: null,
        startedAt: message.at,
        body: {},
      }
      if (block.type === 'tool_use') {
        item.id = 'tool:' + block.id
        item.type = 'tool'
        item.status = 'running'
        item.body = { name: block.name, input: block.input, output: '' }
        tools.set(block.id, item)
      } else if (block.type === 'tool_result') {
        const tool = tools.get(block.tool_use_id)
        if (tool) {
          tool.body.output = typeof block.content === 'string' ? block.content : JSON.stringify(block.content)
          tool.status = block.is_error ? 'failed' : 'completed'
          tool.endedAt = message.at
        }
        continue
      } else if (block.type === 'text' || block.type === 'thinking') {
        item.type = block.type === 'thinking' ? 'reasoning' : message.role === 'user' ? 'user_message' : 'assistant_message'
        item.body = { text: block.text ?? block.thinking }
      } else continue
      items.push(item)
    }
  }
  return items
}

const noTurns = new Map()
const noRequests = new Map<string, Request>()

type History = { messages: ClaudeHistoryMessage[]; hasOlder: boolean }

function mergePage(history: History, page: { messages: ClaudeHistoryMessage[]; truncated: boolean }): History {
  const combined = new Map(history.messages.map((message) => [message.uuid, message]))
  for (const message of page.messages) combined.set(message.uuid, message)
  const messages = [...combined.values()].sort((a, b) => a.position - b.position)
  const hasOlder = messages[0]?.uuid === page.messages[0]?.uuid ? page.truncated : history.hasOlder
  return { messages, hasOlder }
}

export function SubagentCanvas({
  selection,
  inline,
  onClose,
  ctx,
  requests = noRequests,
  focusRequest,
  focusVisit,
  send,
  route,
  unavailable,
  update,
  relay,
  conn,
  nativeId,
  older,
  home = '',
  sessionId = '',
}: {
  selection: AgentSelection
  inline?: boolean
  onClose: () => void
  ctx: Ctx
  requests?: Map<string, Request>
  focusRequest?: string
  focusVisit?: string
  send?: (text: string, commandId: string, images: string[]) => Promise<void>
  /** How send reaches the agent: only direct takes images. */
  route?: ChildRoute
  unavailable?: string
  /** The agent has a route this machine does not offer yet. */
  update?: boolean
  /** What became of the latest message sent via the parent. */
  relay?: string
  conn?: HostConnection
  nativeId?: string | null
  home?: string
  sessionId?: string
  older?: () => void
}) {
  const { item, task, steps } = selection
  const nav = useContext(AgentNavigation)
  const title = item.body?.title || 'Sub-agent'
  const quiet = usePreferences().quiet !== false
  const [draft, setDraft] = useState('')
  const [sending, setSending] = useState(false)
  const images = !!send && route === 'direct'
  const { attachments, picker, attach, unattach } = useAttachments(images ? conn : undefined, home, sessionId)
  const paths = attachments.flatMap((a) => (a.path ? [a.path] : []))
  // Images left from when the agent took them are not sent another way: they are removed first.
  const ready = !!send && !sending && !!(draft.trim() || paths.length) && attachments.every((a) => a.path) && (images || !attachments.length)
  const attempt = useRef({ key: '', id: '' })
  const [error, setError] = useState('')
  const [{ messages, hasOlder }, setHistory] = useState<History>({ messages: [], hasOlder: false })
  const [before, setBefore] = useState('')
  const [historyError, setHistoryError] = useState('')
  const agentId = task?.id ?? item.body?.agentId
  const readTranscript = !!(conn && nativeId && agentId && !item.body?.childSessionId && !steps.some((s) => TRANSCRIPT_TYPES.has(s.type)))
  const active = agentState(item) === 'Working'
  const list = useRef<HTMLDivElement>(null)
  const bottom = useRef(true)
  const pageAnchor = useRef<{ height: number; top: number; first?: string } | undefined>(undefined)
  useEffect(() => {
    if (!readTranscript || !conn || !nativeId) return
    let cancelled = false
    let timer: ReturnType<typeof setTimeout>
    const load = async () => {
      try {
        const res = await conn.call('claude.sessions.agentHistory', { sessionId: nativeId, agentId, limit: 100 })
        if (cancelled) return
        setHistory((prev) => mergePage(prev, res))
        setHistoryError('')
      } catch (e) {
        if (!cancelled) setHistoryError(refusal(e))
      }
      if (!cancelled && active) timer = setTimeout(load, 2000)
    }
    void load()
    return () => {
      cancelled = true
      clearTimeout(timer)
    }
  }, [conn, nativeId, agentId, readTranscript, active])
  useEffect(() => {
    if (!before || !conn || !nativeId || !readTranscript) return
    let cancelled = false
    conn.call('claude.sessions.agentHistory', { sessionId: nativeId, agentId, limit: 100, before }).then(
      (page) => {
        if (cancelled) return
        if (list.current) pageAnchor.current = { height: list.current.scrollHeight, top: list.current.scrollTop, first: before }
        setHistory((prev) => mergePage(prev, page))
        setHistoryError('')
        setBefore('')
      },
      (error) => {
        if (!cancelled) {
          setHistoryError(refusal(error))
          setBefore('')
        }
      },
    )
    return () => {
      cancelled = true
    }
  }, [conn, nativeId, agentId, readTranscript, before])
  const rows = readTranscript
    ? [...transcriptItems(messages), ...steps].sort((a, b) => (a.startedAt ?? '').localeCompare(b.startedAt ?? ''))
    : steps
  const conversation = [...rows]
  const { prompt, result } = item.body ?? {}
  if (prompt && !rows.some((row) => row.type === 'user_message' && row.body?.text === prompt)) {
    conversation.unshift({ id: item.id + ':prompt', parentItemId: null, type: 'user_message', status: 'completed', body: { text: prompt } })
  }
  if (result && item.endedAt && !rows.some((row) => row.type === 'assistant_message' && row.body?.text === result)) {
    conversation.push({
      id: item.id + ':result',
      parentItemId: null,
      type: 'assistant_message',
      status: 'completed',
      startedAt: item.endedAt,
      body: { text: result },
    })
  }
  const first = readTranscript ? messages[0]?.uuid : steps[0]?.id
  useLayoutEffect(() => {
    const el = list.current
    if (!el) return
    const anchor = pageAnchor.current
    if (anchor && anchor.first !== first) {
      el.scrollTop = anchor.top + el.scrollHeight - anchor.height
      pageAnchor.current = undefined
    } else if (bottom.current) el.scrollTop = el.scrollHeight
  }, [steps, messages, first])
  const focused = useRef('')
  useEffect(() => {
    const visit = focusVisit + '\n' + focusRequest
    if (!focusRequest || focused.current === visit) return
    const request = steps.find(step => step.type === 'request' && step.body?.requestId === focusRequest)
    if (!request) return
    focused.current = visit
    bottom.current = false
    revealItem(request.id)
  }, [focusRequest, focusVisit, steps])
  const loadEarlier = () => {
    bottom.current = false
    if (readTranscript) setBefore(messages[0]?.uuid ?? '')
    else {
      if (list.current) pageAnchor.current = { height: list.current.scrollHeight, top: list.current.scrollTop, first }
      older?.()
    }
  }
  const submit = async () => {
    if (!send || !ready) return
    const key = JSON.stringify([draft, paths])
    if (attempt.current.key !== key) attempt.current = { key, id: crypto.randomUUID() }
    setSending(true)
    setError('')
    try {
      await send(draft, attempt.current.id, paths)
      setDraft('')
      unattach(new Set(attachments.map((a) => a.id)))
      attempt.current = { key: '', id: '' }
    } catch (e) {
      setError(refusal(e))
    } finally {
      setSending(false)
    }
  }
  const content = (
    <section data-testid="subagent-canvas" aria-label={title} className="flex h-full min-h-0 flex-1 flex-col bg-background">
      <div className="flex items-center justify-between border-b border-border px-3 py-1.5">
        <Button variant="ghost" size="sm" onClick={onClose} aria-label="Close">
          <ArrowLeft />
          Back
        </Button>
        {quiet && (
          <span className="flex items-center gap-1.5 text-xs text-muted-foreground">
            <ListCollapse className="size-3.5" />
            Quiet mode
          </span>
        )}
      </div>
      <header className="grid grid-cols-[1fr_auto] items-center gap-x-2 gap-y-1 border-b border-border px-4 py-3">
        <h2 className="text-base font-semibold">{title}</h2>
        <span className="flex items-center gap-1.5 text-xs text-muted-foreground">
          <StatusMark item={item} />
          {agentState(item)}
        </span>
        <SubagentIdentity item={item} harness={nav.harness} />
        {nav.stop && (!item.body?.childSessionId || nav.childControls) && stoppable(item, task) && (
          <span className="col-start-2 justify-self-end">
            <AgentStop title={title} onClick={() => nav.stop!(item, task)} />
          </span>
        )}
      </header>
      <div
        ref={list}
        onScroll={(e) => {
          const el = e.currentTarget
          bottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 64
        }}
        className="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain px-4 py-4"
      >
        {(readTranscript ? hasOlder : !!older) && (
          <Button variant="ghost" size="sm" disabled={!!before} aria-label="Load earlier activity" onClick={loadEarlier}>
            <ArrowUp />Earlier
          </Button>
        )}
        {historyError && (
          <p role="status" className="text-xs text-warning">
            {historyError}
          </p>
        )}
        <Conversation
          items={conversation}
          turns={noTurns}
          requests={requests}
          canSteer={ctx.canSteer}
          onAnswer={ctx.onAnswer}
          image={ctx.image}
          loopback={ctx.loopback}
          quiet={quiet}
          childWorking={active}
          artifacts={ctx.artifacts}
        />
        {!conversation.length && <p className="text-sm text-muted-foreground">No activity recorded yet.</p>}
      </div>
      <form
        className="shrink-0 border-t border-border px-3 pt-2 pb-[max(.75rem,env(safe-area-inset-bottom))]"
        onSubmit={(e) => {
          e.preventDefault()
          void submit()
        }}
      >
        {error && (
          <p role="alert" className="mb-1 text-xs text-danger">
            {error}
          </p>
        )}
        {!error && relay && (
          <p role="status" className="mb-1 text-xs text-muted-foreground">
            {relay}
          </p>
        )}
        {!images && attachments.length > 0 && <p className="mb-1 text-xs text-warning">Text only</p>}
        {attachments.length > 0 && (
          <ul className="mb-1.5 flex flex-wrap gap-2">
            {attachments.map((a) => (
              <li key={a.id} className="relative">
                <img src={a.url} alt={a.name} title={a.error ?? a.name} className="size-10 rounded-md border border-border object-cover" />
                <button
                  type="button"
                  onClick={() => unattach(new Set([a.id]))}
                  aria-label={'Remove ' + a.name}
                  className="absolute -right-1 -top-1 rounded-md bg-card"
                >
                  <X className="size-3" />
                </button>
                {a.error && <span className="text-xs text-danger">{a.error}</span>}
              </li>
            ))}
          </ul>
        )}
        <div className="flex items-end gap-1 rounded-lg border border-border bg-card p-1 has-[textarea:focus-visible]:border-faint-foreground">
          {images && conn && (
            <>
              <input
                type="file"
                accept="image/*"
                multiple
                hidden
                ref={picker}
                onChange={(e) => {
                  attach(imagesIn(e.target.files))
                  e.target.value = ''
                }}
              />
              <Button type="button" variant="ghost" size="iconSm" aria-label="Attach an image" onClick={() => picker.current?.click()}>
                <Plus />
              </Button>
            </>
          )}
          <textarea
            rows={1}
            onPaste={(e) => {
              const files = imagesIn(e.clipboardData.files)
              if (files.length && images) {
                e.preventDefault()
                attach(files)
              }
            }}
            aria-label={'Message ' + title}
            value={draft}
            onChange={(e) => setDraft(e.target.value)}
            disabled={!send}
            readOnly={sending}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault()
                void submit()
              }
            }}
            placeholder={
              send
                ? route === 'parent'
                  ? 'Send via parent…'
                  : 'Message ' + title + '…'
                : !ctx.canSteer
                  ? 'View only'
                  : unavailable
                    ? unavailable
                    : update
                      ? 'Update this machine to message this agent'
                      : 'Messaging unavailable for this agent'
            }
            className="max-h-40 min-w-0 flex-1 resize-none bg-transparent px-2 py-1 text-[13px] leading-5 outline-none [field-sizing:content]"
          />
          <Button type="submit" variant="ghost" size="iconSm" aria-label={route === 'parent' ? 'Send via parent' : 'Send to ' + title} disabled={!ready}>
            <CornerDownLeft />
          </Button>
        </div>
      </form>
    </section>
  )
  if (inline) return content
  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className="fixed inset-0 z-50 bg-black/30" />
        <Dialog.Content
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => e.preventDefault()}
          className="fixed inset-0 z-[60] flex flex-col bg-background outline-none"
        >
          <Dialog.Title className="sr-only">{title}</Dialog.Title>
          {content}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  )
}
