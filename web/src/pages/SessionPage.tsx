import { useEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { useLocation, useNavigate, useParams } from 'react-router-dom'
import { ArrowUp, ShieldQuestion, Square, Wrench } from 'lucide-react'
import { Button } from '../ui/components/button'
import { Callout } from '../components/Callout'
import { StatusPill, type Tone } from '../components/StatusPill'
import { ClaudeSession, type Item, type SessionState } from '../outpost/claude'
import type { HostConnection } from '../outpost/connection'
import { cn } from '../lib'
import { BackLink } from './MachinePage'
import { useHost } from './useHost'

const states: Record<SessionState, { tone: Tone; label: string }> = {
  connecting: { tone: 'muted', label: 'Connecting' },
  idle: { tone: 'muted', label: 'Idle' },
  working: { tone: 'info', label: 'Working' },
  blocked: { tone: 'warning', label: 'Needs you' },
  ended: { tone: 'muted', label: 'Ended' },
}

export function SessionPage() {
  const { hostId, sessionId } = useParams() as { hostId: string; sessionId: string }
  const host = useHost(hostId)
  const back = `/machines/${encodeURIComponent(hostId)}`
  return (
    <>
      <BackLink to={back}>{host.status === 'ready' ? (host.info.host.hostname ?? 'Machine') : 'Machine'}</BackLink>
      {host.status === 'error' && (
        <Callout tone={host.retrying ? 'warning' : 'danger'}>
          {host.message} {host.retrying && 'Trying again.'}
          <span className="mt-1 block font-mono text-xs text-muted-foreground">{host.reason}</span>
        </Callout>
      )}
      {host.status === 'ready' && <Transcript key={sessionId} conn={host.conn} sessionId={sessionId} canSteer={host.info.scopes.includes('steer')} />}
    </>
  )
}

function Transcript({ conn, sessionId, canSteer }: { conn: HostConnection; sessionId: string; canSteer: boolean }) {
  const fresh = (useLocation().state as { fresh?: { cwd: string; permissionMode: string } } | null)?.fresh
  // Only the first connection starts a new session; after a reconnect it is an existing one.
  const started = useRef(false)
  const session = useMemo(() => {
    const s = new ClaudeSession(conn, sessionId, started.current ? undefined : fresh)
    started.current = true
    return s
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [conn, sessionId])
  const navigate = useNavigate()
  useEffect(() => {
    void session.start()
    // "Start a new session" is a one-time instruction. Drop it from the history entry so a
    // reload rejoins the session instead of trying to create it again.
    if (fresh) navigate('.', { replace: true, state: null })
    return () => session.dispose()
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [session])
  const { state, items, error } = useSyncExternalStore(session.subscribe, session.getSnapshot)
  const [draft, setDraft] = useState('')
  const end = useRef<HTMLDivElement>(null)
  useEffect(() => {
    // Braces matter: scrollIntoView returns a promise in newer browsers, and an effect must
    // return nothing or a cleanup function.
    end.current?.scrollIntoView({ block: 'end' })
  }, [items.length, state])

  const canSend = canSteer && draft.trim() !== '' && (state === 'idle' || state === 'working')
  const submit = () => {
    if (!canSend) return
    try {
      session.send(draft.trim())
      setDraft('')
    } catch {
      // The stream is gone; the status pill already says so.
    }
  }
  const s = states[state]
  return (
    <div className="flex flex-col gap-4">
      <div className="flex items-center justify-between gap-3">
        <h1 className="truncate text-2xl font-semibold tracking-tight">Session</h1>
        <div className="flex items-center gap-2">
          <span className="hidden font-mono text-xs text-muted-foreground sm:inline">{sessionId.slice(0, 8)}</span>
          <StatusPill tone={s.tone}>{s.label}</StatusPill>
        </div>
      </div>
      {error && <Callout tone="danger">{error}</Callout>}
      <div className="space-y-4 pb-2">
        {items.length === 0 && state !== 'connecting' && !error && (
          <p className="py-12 text-center text-sm text-muted-foreground">Nothing here yet. Say what you want done.</p>
        )}
        {items.map((item) => (
          <Row key={item.key} item={item} canSteer={canSteer} onAnswer={(id, allow) => session.answer(id, allow)} />
        ))}
        <div ref={end} />
      </div>
      <form
        className="sticky bottom-0 -mx-4 border-t border-border bg-background px-4 py-3 md:-mx-6 md:px-6 lg:-mx-8 lg:px-8"
        onSubmit={(e) => {
          e.preventDefault()
          submit()
        }}
      >
        <div className="flex items-end gap-2 rounded-2xl border border-border bg-card p-2 focus-within:border-accent focus-within:ring-[3px] focus-within:ring-accent/15">
          <textarea
            rows={1}
            value={draft}
            disabled={!canSteer || state === 'ended' || state === 'connecting'}
            placeholder={canSteer ? 'Message Claude…' : 'This browser can only view this session'}
            className="max-h-48 min-h-9 flex-1 resize-none bg-transparent px-2 py-1.5 text-sm outline-none placeholder:text-faint-foreground disabled:opacity-50"
            onChange={(e) => setDraft(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                e.preventDefault()
                submit()
              }
            }}
          />
          {state === 'working' && canSteer && (
            <Button variant="outline" size="icon" aria-label="Stop" title="Stop" onClick={() => session.interrupt()}>
              <Square />
            </Button>
          )}
          <Button variant="primary" size="icon" type="submit" aria-label="Send" disabled={!canSend}>
            <ArrowUp />
          </Button>
        </div>
      </form>
    </div>
  )
}

const pretty = (v: unknown) => (typeof v === 'string' ? v : JSON.stringify(v, null, 2))

function summary(input: unknown): string {
  if (!input || typeof input !== 'object') return ''
  const o = input as Record<string, unknown>
  const v = o.command ?? o.file_path ?? o.path ?? o.pattern ?? o.url ?? o.description ?? o.prompt
  return typeof v === 'string' ? v : ''
}

function Row({ item, canSteer, onAnswer }: { item: Item; canSteer: boolean; onAnswer: (id: string, allow: boolean) => void }) {
  switch (item.kind) {
    case 'user':
      return (
        <div className="flex justify-end">
          <div className="max-w-[85%] whitespace-pre-wrap rounded-2xl bg-elevated px-4 py-2.5 text-sm leading-6">{item.text}</div>
        </div>
      )
    case 'assistant':
      return <div className="max-w-3xl whitespace-pre-wrap text-sm leading-6">{item.text}</div>
    case 'notice':
      return <p className={cn('font-mono text-xs', item.tone === 'danger' ? 'text-danger' : 'text-muted-foreground')}>{item.text}</p>
    case 'tool':
      return (
        <details className="group max-w-3xl rounded-lg border border-border bg-card text-sm">
          <summary className="flex cursor-pointer list-none items-center gap-2 px-3 py-2">
            <Wrench className={cn('size-3.5 shrink-0', item.isError ? 'text-danger' : 'text-muted-foreground')} />
            <span className="font-mono text-xs font-medium">{item.name}</span>
            <span className="min-w-0 flex-1 truncate font-mono text-xs text-muted-foreground">{summary(item.input)}</span>
            {item.result === undefined && <span className="text-xs text-muted-foreground">running</span>}
            {item.isError && <span className="text-xs font-semibold text-danger">failed</span>}
          </summary>
          <div className="space-y-2 border-t border-border p-3">
            <pre className="max-h-64 overflow-auto rounded-lg bg-code p-3 font-mono text-xs text-code-foreground">{pretty(item.input)}</pre>
            {item.result !== undefined && (
              <pre className="max-h-80 overflow-auto whitespace-pre-wrap rounded-lg bg-code p-3 font-mono text-xs text-code-foreground">{item.result || '(no output)'}</pre>
            )}
          </div>
        </details>
      )
    case 'approval':
      return (
        <div className="max-w-3xl rounded-2xl border border-warning/20 bg-warning/5 p-4">
          <div className="flex items-center gap-2 text-sm font-semibold">
            <ShieldQuestion className="size-4 text-warning" />
            Claude wants to use <span className="font-mono text-xs">{item.tool}</span>
          </div>
          <pre className="mt-3 max-h-64 overflow-auto whitespace-pre-wrap rounded-lg bg-code p-3 font-mono text-xs text-code-foreground">{pretty(item.input)}</pre>
          <div className="mt-3 flex items-center justify-end gap-2">
            {item.answer ? (
              <span className="text-xs font-semibold text-muted-foreground">{item.answer === 'allowed' ? 'Allowed' : 'Denied'}</span>
            ) : (
              <>
                <Button variant="outline" size="sm" disabled={!canSteer} onClick={() => onAnswer(item.requestId, false)}>
                  Deny
                </Button>
                <Button variant="primary" size="sm" disabled={!canSteer} onClick={() => onAnswer(item.requestId, true)}>
                  Allow
                </Button>
              </>
            )}
          </div>
        </div>
      )
  }
}
