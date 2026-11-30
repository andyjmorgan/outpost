import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react'
import { useParams } from 'react-router-dom'
import { ArrowUp, LoaderCircle, Square } from 'lucide-react'
import { toast } from 'sonner'
import { Button } from '../ui/components/button'
import { Callout } from '../components/Callout'
import { HarnessIcon } from '../components/HarnessIcon'
import { StatusPill, type Tone } from '../components/StatusPill'
import { command, refusal, SessionView, type Answer, type Session, type SessionStatus } from '../outpost/sessions'
import { Conversation } from '../session/Conversation'
import { FailureNote } from '../session/controls'
import { BackLink } from './MachinePage'
import { useHost } from './useHost'

export const SESSION_STATUS: Record<SessionStatus, { tone: Tone; label: string }> = {
  idle: { tone: 'muted', label: 'Idle' },
  starting: { tone: 'info', label: 'Starting' },
  running: { tone: 'info', label: 'Working' },
  waiting: { tone: 'warning', label: 'Needs you' },
  failed: { tone: 'danger', label: 'Failed' },
}

export const MODE_LABEL: Record<string, string> = { ask: 'Ask', 'accept-edits': 'Accept edits', auto: 'Auto', 'full-access': 'Full access' }

const leaf = (path: string) => path.replace(/\/+$/, '').split('/').pop() || path
export const sessionTitle = (s: Pick<Session, 'title' | 'cwd'>) => s.title || leaf(s.cwd) || 'Untitled session'

export function SessionPage() {
  const { hostId, sessionId } = useParams() as { hostId: string; sessionId: string }
  const host = useHost(hostId)
  // The view outlives a connection: when the machine comes back it asks only for what it missed.
  const view = useMemo(() => new SessionView(sessionId), [sessionId])
  const conn = host.status === 'ready' ? host.conn : undefined
  useEffect(() => {
    if (conn) view.attach(conn)
    return () => view.dispose()
  }, [conn, view])

  const snap = useSyncExternalStore(view.subscribe, view.getSnapshot)
  const canSteer = host.status === 'ready' && host.info.scopes.includes('steer')
  const online = host.status === 'ready'
  const { session, items } = snap
  const [draft, setDraft] = useState('')

  const run = useCallback(
    (op: string, args: unknown) => {
      command(hostId, op, sessionId, args).catch((e) => toast.error(refusal(e)))
    },
    [hostId, sessionId],
  )
  const onAnswer = useCallback((requestId: string, a: Answer) => run('request.answer', { requestId, ...a }), [run])

  // Stay at the newest message while it grows, unless the person has scrolled up to read.
  const end = useRef<HTMLDivElement>(null)
  const top = useRef<HTMLDivElement>(null)
  const pinned = useRef(true)
  const scroller = () => end.current?.closest('main') ?? null
  useEffect(() => {
    const el = scroller()
    if (!el) return
    const onScroll = () => {
      pinned.current = el.scrollHeight - el.scrollTop - el.clientHeight < 120
    }
    el.addEventListener('scroll', onScroll, { passive: true })
    return () => el.removeEventListener('scroll', onScroll)
  }, [])
  // Reading an older page adds height above: keep what the person was looking at in place.
  const before = useRef<{ height: number; first?: string }>({ height: 0 })
  useLayoutEffect(() => {
    const el = scroller()
    if (!el) return
    const first = items[0]?.id
    if (before.current.first && first !== before.current.first && !pinned.current) el.scrollTop += el.scrollHeight - before.current.height
    else if (pinned.current) el.scrollTop = el.scrollHeight
    before.current = { height: el.scrollHeight, first }
  })
  // Older items are read when the top of the list comes into view.
  useEffect(() => {
    const el = top.current
    if (!el || !snap.hasMore) return
    const io = new IntersectionObserver((entries) => entries.some((e) => e.isIntersecting) && void view.older(), { root: scroller(), rootMargin: '400px 0px 0px 0px' })
    io.observe(el)
    return () => io.disconnect()
  }, [view, snap.hasMore, items.length])

  const working = session?.status === 'running' || session?.status === 'starting'
  const canSend = canSteer && !!session && draft.trim() !== ''
  const submit = () => {
    if (!canSend) return
    pinned.current = true
    run('turn.send', { messageId: 'msg_' + crypto.randomUUID(), text: draft.trim() })
    setDraft('')
  }
  const status = session ? SESSION_STATUS[session.status] : undefined
  const tasks = session?.backgroundTasks ?? []

  return (
    <>
      <BackLink to="/sessions">Sessions</BackLink>
      <div className="flex flex-col gap-4">
        <div className="flex items-center gap-3">
          {session && <HarnessIcon harness={session.harness} />}
          <div className="min-w-0 flex-1">
            <h1 className="truncate text-xl font-semibold tracking-tight md:text-2xl">{session ? sessionTitle(session) : 'Session'}</h1>
            {session && (
              <p className="truncate text-xs text-muted-foreground">
                {[host.status === 'ready' ? host.info.host.hostname : '', session.git?.branch, MODE_LABEL[session.mode] ?? session.mode, session.plan ? 'Planning' : '', session.model].filter(Boolean).join(' · ')}
              </p>
            )}
          </div>
          {status && online && <StatusPill tone={status.tone}>{status.label}</StatusPill>}
          {!online && <StatusPill tone="muted">{host.status === 'connecting' ? 'Connecting' : 'Offline'}</StatusPill>}
        </div>

        {host.status === 'error' && (
          <Callout tone={host.retrying ? 'warning' : 'danger'}>
            {host.message} {host.retrying && 'Trying again.'}
            <span className="mt-1 block font-mono text-xs text-muted-foreground">{host.reason}</span>
          </Callout>
        )}
        {snap.phase === 'missing' && <Callout tone="warning">This session is not on this machine any more.</Callout>}
        {snap.phase === 'error' && snap.error && <Callout tone="danger">{snap.error}</Callout>}

        <div className="space-y-4 pb-2">
          <div ref={top} />
          {snap.hasMore && (
            <div className="flex justify-center">
              <Button variant="ghost" size="sm" disabled={snap.loadingOlder} onClick={() => void view.older()}>
                {snap.loadingOlder ? <LoaderCircle className="animate-spin" /> : null}
                {snap.loadingOlder ? 'Loading earlier messages' : 'Show earlier messages'}
              </Button>
            </div>
          )}
          {snap.phase === 'loading' && online && <p className="py-12 text-center text-sm text-muted-foreground">Opening the session…</p>}
          {snap.phase === 'live' && items.length === 0 && <p className="py-12 text-center text-sm text-muted-foreground">Nothing here yet. Say what you want done.</p>}
          <Conversation items={items} turns={snap.turns} requests={snap.requests} canSteer={canSteer} onAnswer={onAnswer} />
          {session?.status === 'failed' && session.lastError && !items.some((i) => i.turnId === session.activeTurnId) && <FailureNote failure={session.lastError} />}
          {working && (
            <p className="flex items-center gap-2 text-xs text-muted-foreground" role="status">
              <LoaderCircle className="size-3.5 animate-spin" />
              {session?.status === 'starting' ? 'Starting…' : 'Working…'}
            </p>
          )}
          {tasks.length > 0 && (
            <ul className="flex flex-wrap gap-2" aria-label="Running in the background">
              {tasks.map((t) => (
                <li key={t.id} className="flex max-w-full items-center gap-2 rounded-full border border-border bg-card py-1 pl-3 pr-1 text-xs">
                  <span className="size-1.5 shrink-0 animate-pulse rounded-full bg-info" />
                  <span className="truncate">{t.title || 'Background task'}</span>
                  <Button variant="ghost" size="sm" className="h-6 px-2" disabled={!canSteer} onClick={() => run('task.stop', { taskId: t.id })}>
                    Stop
                  </Button>
                </li>
              ))}
            </ul>
          )}
          <div ref={end} />
        </div>

        <form
          className="sticky bottom-0 -mx-4 border-t border-border bg-background px-4 pb-[max(0.75rem,env(safe-area-inset-bottom))] pt-3 md:-mx-6 md:px-6 lg:-mx-8 lg:px-8"
          onSubmit={(e) => {
            e.preventDefault()
            submit()
          }}
        >
          <div className="flex items-end gap-2 rounded-2xl border border-border bg-card p-2 focus-within:border-accent focus-within:ring-[3px] focus-within:ring-accent/15">
            <textarea
              rows={1}
              value={draft}
              disabled={!canSteer || !session}
              placeholder={!online ? 'Waiting for the machine…' : !canSteer ? 'This browser can only view this session' : working ? 'Add to the queue…' : `Message ${session?.harness === 'codex' ? 'Codex' : 'Claude'}…`}
              className="max-h-48 min-h-9 flex-1 resize-none bg-transparent px-2 py-1.5 text-base outline-none placeholder:text-faint-foreground disabled:opacity-50 md:text-sm"
              onChange={(e) => setDraft(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter' && !e.shiftKey && !e.nativeEvent.isComposing) {
                  e.preventDefault()
                  submit()
                }
              }}
            />
            {(working || session?.status === 'waiting') && canSteer && (
              <Button variant="outline" size="icon" aria-label="Stop" title="Stop" onClick={() => run('turn.interrupt', {})}>
                <Square />
              </Button>
            )}
            <Button variant="primary" size="icon" type="submit" aria-label="Send" disabled={!canSend}>
              <ArrowUp />
            </Button>
          </div>
        </form>
      </div>
    </>
  )
}
