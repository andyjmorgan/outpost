import { useEffect, useRef, useState } from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { ChevronRight, Square, SquareTerminal, Users, X } from 'lucide-react'
import type { BackgroundTask, Item } from '../outpost/sessions'
import { cn } from '../lib'
import { describe, ItemControl, type Ctx } from './controls'
import { revealItem } from './Conversation'

// Everything a session has going on beside its main thread: the sub-agents it started and the
// tasks it left running in the background. A small pill floats over the conversation while
// there is any; it opens a panel that lists them, with what each is doing and a way to stop it.

function clock(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  return m < 60 ? `${m}m ${s % 60}s` : `${Math.floor(m / 60)}h ${m % 60}m`
}

// How long a task that ended stays in the list.
const ENDED_FOR = 60_000

/** The pill's name for a task: a command's program and first word, a sub-agent's title. */
function short(t: BackgroundTask): string {
  const title = t.title || 'Background task'
  if (t.kind === 'subagent') return title
  const words = title.trim().split(/\s+/)
  return words.slice(0, words[0] === 'npm' || words[0] === 'go' || words[0] === 'make' ? 2 : 1).join(' ')
}

/** A task's row: a button to its card when the card is known. */
function TaskRow({ task, onGo, children }: { task: BackgroundTask; onGo: (t: BackgroundTask) => void; children: React.ReactNode }) {
  if (!task.itemId) return <span className="flex min-w-0 flex-1 items-center gap-2.5">{children}</span>
  return (
    <button type="button" onClick={() => onGo(task)} aria-label={`Show ${task.title || 'the task'} in the conversation`} className="-my-2 -ml-4 flex min-w-0 flex-1 cursor-pointer items-center gap-2.5 py-2 pl-4 text-left hover:opacity-80">
      {children}
    </button>
  )
}

const STATE: Record<string, { word: string; tone: string; dot: string }> = {
  running: { word: 'Working', tone: 'text-info', dot: 'bg-info animate-pulse' },
  waiting: { word: 'Waiting', tone: 'text-warning', dot: 'bg-warning' },
  completed: { word: 'Done', tone: 'text-muted-foreground', dot: 'bg-success' },
  failed: { word: 'Failed', tone: 'text-danger', dot: 'bg-danger' },
  interrupted: { word: 'Stopped', tone: 'text-muted-foreground', dot: 'bg-faint-foreground' },
  declined: { word: 'Denied', tone: 'text-muted-foreground', dot: 'bg-faint-foreground' },
}

export function Agents({
  items,
  tasks,
  canSteer,
  onStop,
  ctx,
  inline,
}: {
  /** Every item held for the session, in order. */
  items: Item[]
  tasks: BackgroundTask[]
  canSteer: boolean
  onStop: (taskId: string) => void
  /** How the sub-agent's own steps are drawn (requests, images, answering). */
  ctx: Ctx
  /** Drawn in place, in a desktop session's side pane: no pill and no sheet, just the lists. */
  inline?: boolean
}) {
  const [open, setOpen] = useState<null | 'agents' | 'tasks'>(null)
  // The sub-agent whose own conversation is open in a panel of its own.
  const [viewing, setViewing] = useState<string | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const [tab, setTab] = useState<'agents' | 'tasks'>('agents')
  const agents = items.filter((i) => i.type === 'subagent')
  const working = agents.filter((a) => a.status === 'running' || a.status === 'waiting').length
  const live = working + tasks.length
  // Tasks that ended in the last minute, as they last were, so how each ended can be seen.
  const [ended, setEnded] = useState<{ task: BackgroundTask; at: number }[]>([])
  const before = useRef(tasks)
  useEffect(() => {
    const gone = before.current.filter((t) => !tasks.some((n) => n.id === t.id))
    before.current = tasks
    if (gone.length) setEnded((e) => [...gone.map((task) => ({ task, at: Date.now() })), ...e.filter((x) => !gone.some((g) => g.id === x.task.id))])
  }, [tasks])
  const recent = ended.filter((e) => now - e.at < ENDED_FOR)
  useEffect(() => {
    if (((open === null && !inline) || live === 0) && tasks.length === 0 && ended.length === 0) return
    const t = setInterval(() => {
      const at = Date.now()
      setNow(at)
      setEnded((e) => (e.some((x) => at - x.at >= ENDED_FOR) ? e.filter((x) => at - x.at < ENDED_FOR) : e))
    }, 1000)
    return () => clearInterval(t)
  }, [open, live, tasks.length, ended.length, inline])
  const outcome = (t: BackgroundTask) => {
    const card = t.itemId ? items.find((i) => i.id === t.itemId) : undefined
    return card?.status === 'running' || !card ? 'completed' : card.status
  }
  // A failure stays on the pill for a few seconds, so it is noticed with the panel shut.
  const failure = recent.find((e) => outcome(e.task) === 'failed' && now - e.at < 8000)
  if (!inline && agents.length === 0 && tasks.length === 0 && recent.length === 0) return null
  const shown = inline ? tab : open
  const since = (t: BackgroundTask) => {
    const at = Date.parse(t.startedAt ?? '')
    return Number.isFinite(at) ? clock(now - at) : ''
  }
  const go = (t: BackgroundTask) => {
    if (!t.itemId) return
    setOpen(null)
    revealItem(t.itemId)
  }

  // What a sub-agent is doing now: its own latest step that is still running.
  const doing = (a: Item) => {
    const step = [...items].reverse().find((i) => i.parentItemId === a.id && i.status === 'running')
    return step ? describe(step) : ''
  }
  const list = (
    <>
              <div role="tablist" aria-label="What is running beside the conversation" className="flex shrink-0 gap-1 border-b border-border px-3">
                {(
                  [
                    ['agents', 'Sub-agents', agents.length],
                    ['tasks', 'Background tasks', tasks.length],
                  ] as const
                ).map(([id, name, count]) => (
                  <button
                    key={id}
                    type="button"
                    role="tab"
                    aria-selected={shown === id}
                    onClick={() => (inline ? setTab(id) : setOpen(id))}
                    className={cn('-mb-px flex cursor-pointer items-center gap-1.5 border-b-2 px-2 py-2 text-xs font-medium', shown === id ? 'border-accent text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground')}
                  >
                    {name}
                    <span className="font-mono text-[11px] text-faint-foreground">{count}</span>
                  </button>
                ))}
              </div>
              <ul role="tabpanel" className="min-h-24 flex-1 divide-y divide-border overflow-y-auto">
                {shown === 'agents' && agents.length === 0 && <li className="px-4 py-6 text-center text-xs text-muted-foreground">No sub-agents in this session.</li>}
                {shown === 'tasks' && tasks.length === 0 && <li className="px-4 py-6 text-center text-xs text-muted-foreground">Nothing is running in the background.</li>}
                {shown === 'agents' && agents.map((a) => {
                  const st = STATE[a.status] ?? STATE.completed
                  const start = Date.parse(a.startedAt ?? '')
                  const end = a.endedAt ? Date.parse(a.endedAt) : now
                  const took = Number.isFinite(start) && Number.isFinite(end) ? clock(end - start) : ''
                  const line = [a.body?.agentType, a.status === 'running' ? doing(a) : ''].filter(Boolean).join(' · ')
                  return (
                    <li key={a.id}>
                      <button
                        type="button"
                        onClick={() => {
                          setOpen(null)
                          setViewing(a.id)
                        }}
                        className="flex w-full cursor-pointer items-center gap-2.5 px-4 py-2 text-left hover:bg-elevated/70"
                      >
                        <span className={cn('size-1.5 shrink-0 rounded-full', st.dot)} />
                        <span className="min-w-0 flex-1">
                          <span className="flex items-baseline gap-2 text-[13px]">
                            <span className="truncate font-medium">{a.body?.title || 'Sub-agent'}</span>
                            <span className={cn('shrink-0 text-[11px]', st.tone)}>{st.word}</span>
                          </span>
                          {line && <span className="block truncate text-[11.5px] leading-4 text-muted-foreground">{line}</span>}
                        </span>
                        <span className="shrink-0 font-mono text-[11px] text-faint-foreground">{took}</span>
                        <ChevronRight className="size-3 shrink-0 text-faint-foreground" />
                      </button>
                    </li>
                  )
                })}
                {shown === 'tasks' &&
                  tasks.map((t) => {
                    const line =
                      t.kind === 'subagent'
                        ? [t.agentType || 'Sub-agent', t.tools ? `${t.tools} ${t.tools === 1 ? 'tool' : 'tools'}` : '', t.lastTool].filter(Boolean).join(' · ')
                        : t.output
                    return (
                      <li key={t.id} className="flex items-center gap-2.5 px-4 py-2">
                        <TaskRow task={t} onGo={go}>
                          <span className="size-1.5 shrink-0 animate-pulse rounded-full bg-info" />
                          <span className="min-w-0 flex-1">
                            <span className="flex items-baseline gap-2 text-[13px]">
                              <span className={cn('truncate font-medium', t.kind !== 'subagent' && 'font-mono text-xs')}>{t.title || 'Background task'}</span>
                              <span className="shrink-0 text-[11px] text-info">Running</span>
                            </span>
                            {line && <span className={cn('block truncate text-[11.5px] leading-4 text-muted-foreground', t.kind !== 'subagent' && 'font-mono text-[11px] text-foreground/80')}>{line}</span>}
                          </span>
                          <span className="shrink-0 font-mono text-[11px] text-faint-foreground">{since(t)}</span>
                        </TaskRow>
                        <button
                          type="button"
                          aria-label={`Stop ${t.title || 'the background task'}`}
                          title="Stop"
                          disabled={!canSteer}
                          onClick={() => onStop(t.id)}
                          className="grid size-7 shrink-0 cursor-pointer place-items-center rounded-lg bg-danger/15 text-danger hover:bg-danger/25 disabled:opacity-50"
                        >
                          <Square className="size-3.5 fill-current" />
                        </button>
                      </li>
                    )
                  })}
                {shown === 'tasks' && recent.length > 0 && (
                  <li className="px-4 pb-1 pt-2.5 text-[10.5px] font-semibold uppercase tracking-wider text-faint-foreground">Just finished</li>
                )}
                {shown === 'tasks' &&
                  recent.map(({ task: t, at }) => {
                    const st = STATE[outcome(t)] ?? STATE.completed
                    const card = t.itemId ? items.find((i) => i.id === t.itemId) : undefined
                    const result = t.kind === 'subagent' ? String(card?.body?.result ?? '').trim().split('\n')[0] : t.output
                    return (
                      <li key={'ended-' + t.id} data-testid="task-ended" className="flex items-center gap-2.5 px-4 py-2 opacity-80">
                        <TaskRow task={t} onGo={go}>
                          <span className={cn('size-1.5 shrink-0 rounded-full', st.dot)} />
                          <span className="min-w-0 flex-1">
                            <span className="flex items-baseline gap-2 text-[13px]">
                              <span className={cn('truncate font-medium', t.kind !== 'subagent' && 'font-mono text-xs')}>{t.title || 'Background task'}</span>
                              <span className={cn('shrink-0 text-[11px]', st.tone)}>{st.word}</span>
                            </span>
                            {result && <span className={cn('block truncate text-[11.5px] leading-4', outcome(t) === 'failed' ? 'text-danger' : 'text-muted-foreground', t.kind !== 'subagent' && 'font-mono text-[11px]')}>{result}</span>}
                          </span>
                          <span className="shrink-0 font-mono text-[11px] text-faint-foreground">{clock(now - at)} ago</span>
                        </TaskRow>
                      </li>
                    )
                  })}
              </ul>
    </>
  )
  return (
    <>
      {/* One control, a count for each kind: sub-agents (how many are working, or how many
          there were) and background tasks. Each half opens the panel on its own tab. */}
      {inline && <div data-testid="agents-pane" className="flex min-h-0 flex-1 flex-col">{list}</div>}
      {!inline && <div data-testid="agents-pill" className="absolute bottom-2 left-1/2 flex h-7 -translate-x-1/2 items-stretch divide-x divide-border overflow-hidden rounded-full border border-border bg-card text-[11px] font-medium shadow-lg">
        {agents.length > 0 && (
          <button type="button" aria-label={`${working} of ${agents.length} sub-agents working`} onClick={() => setOpen('agents')} className="flex cursor-pointer items-center gap-1.5 px-2.5 text-muted-foreground hover:bg-elevated hover:text-foreground">
            <Users className={cn('size-3.5', working > 0 && 'text-info')} />
            <span className="font-mono">{working > 0 ? working : agents.length}</span>
          </button>
        )}
        {failure ? (
          <button type="button" aria-label={`${failure.task.title || 'A background task'} failed`} onClick={() => setOpen('tasks')} className="flex max-w-56 cursor-pointer items-center gap-1.5 bg-danger/10 px-2.5 text-danger hover:bg-danger/15">
            <SquareTerminal className="size-3.5 shrink-0" />
            <span className="truncate">{failure.task.title || 'Background task'}</span>
            <span className="shrink-0">failed</span>
          </button>
        ) : tasks.length === 1 ? (
          <button type="button" aria-label="1 background task running" onClick={() => setOpen('tasks')} className="flex max-w-56 cursor-pointer items-center gap-1.5 px-2.5 text-muted-foreground hover:bg-elevated hover:text-foreground">
            <SquareTerminal className="size-3.5 shrink-0 text-info" />
            <span className="truncate">{short(tasks[0])}</span>
            {since(tasks[0]) && <span className="shrink-0 font-mono text-foreground">{since(tasks[0])}</span>}
          </button>
        ) : tasks.length > 0 || (agents.length === 0 && recent.length > 0) ? (
          <button type="button" aria-label={`${tasks.length} background ${tasks.length === 1 ? 'task' : 'tasks'} running`} onClick={() => setOpen('tasks')} className="flex cursor-pointer items-center gap-1.5 px-2.5 text-muted-foreground hover:bg-elevated hover:text-foreground">
            <SquareTerminal className={cn('size-3.5', tasks.length > 0 && 'text-info')} />
            <span className="font-mono">{tasks.length}</span>
          </button>
        ) : null}
      </div>}
      {open !== null && !inline && (
        <DialogPrimitive.Root open onOpenChange={(o) => !o && setOpen(null)}>
          <DialogPrimitive.Portal>
            <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/30 animate-overlay-in" />
            <DialogPrimitive.Content
              aria-describedby={undefined}
              onOpenAutoFocus={(e) => e.preventDefault()}
              className="fixed inset-x-0 bottom-0 z-50 mx-auto flex max-h-[70dvh] w-full max-w-3xl flex-col rounded-t-xl border border-b-0 border-border bg-card pb-[env(safe-area-inset-bottom)] text-foreground shadow-2xl outline-none motion-safe:animate-[sheet-in_180ms_ease-out]"
            >
              <DialogPrimitive.Close aria-label="Close" className="mx-auto block shrink-0 cursor-pointer px-8 pb-1 pt-2">
                <span className="block h-1 w-8 rounded-full bg-border-strong" />
              </DialogPrimitive.Close>
              <DialogPrimitive.Title className="sr-only">Agents and background tasks</DialogPrimitive.Title>
              {list}
            </DialogPrimitive.Content>
          </DialogPrimitive.Portal>
        </DialogPrimitive.Root>
      )}
      {(() => {
        const a = viewing ? agents.find((x) => x.id === viewing) : undefined
        if (!a) return null
        const st = STATE[a.status] ?? STATE.completed
        const steps = items.filter((i) => i.parentItemId === a.id)
        return (
          <DialogPrimitive.Root open onOpenChange={(o) => !o && setViewing(null)}>
            <DialogPrimitive.Portal>
              <DialogPrimitive.Overlay className="fixed inset-0 z-[60] bg-black/60 data-[state=open]:animate-[overlay-in_150ms_ease-out]" />
              <DialogPrimitive.Content
                aria-describedby={undefined}
                onOpenAutoFocus={(e) => e.preventDefault()}
                data-testid="subagent-canvas"
                className="fixed inset-0 z-[60] flex flex-col bg-background shadow-2xl outline-none sm:left-auto sm:w-full sm:max-w-2xl sm:border-l sm:border-border data-[state=open]:animate-[panel-in_200ms_ease-out]"
              >
                <div className="flex items-center gap-2.5 border-b border-border py-2 pl-4 pr-2">
                  <span className={cn('size-1.5 shrink-0 rounded-full', st.dot)} />
                  <div className="min-w-0 flex-1">
                    <DialogPrimitive.Title className="truncate text-sm font-semibold leading-5">{a.body?.title || 'Sub-agent'}</DialogPrimitive.Title>
                    <p className="truncate text-[11px] leading-4 text-muted-foreground">
                      <span className={st.tone}>{st.word}</span>
                      {a.body?.agentType ? ` · ${a.body.agentType}` : ''}
                    </p>
                  </div>
                  <DialogPrimitive.Close aria-label="Close" className="grid size-7 shrink-0 cursor-pointer place-items-center rounded-lg text-muted-foreground hover:bg-elevated hover:text-foreground">
                    <X className="size-3.5" />
                  </DialogPrimitive.Close>
                </div>
                {/* Its own conversation: what it was asked, then what it did and said, newest last. */}
                <div className="min-h-0 flex-1 space-y-3 overflow-y-auto overscroll-contain px-4 py-4 pb-[max(1rem,env(safe-area-inset-bottom))]">
                  {a.body?.prompt && !steps.some((k) => k.type === 'user_message') && (
                    <div className="flex justify-end">
                      <div className="max-w-[85%] whitespace-pre-wrap break-words rounded-lg border border-border bg-elevated px-3 py-1.5 text-[13px] leading-5">{String(a.body.prompt)}</div>
                    </div>
                  )}
                  {steps.map((k) => (
                    <ItemControl key={k.id} item={k} ctx={ctx} />
                  ))}
                  {steps.length === 0 && !a.body?.prompt && <p className="py-8 text-center text-xs text-muted-foreground">Nothing from this sub-agent yet.</p>}
                </div>
              </DialogPrimitive.Content>
            </DialogPrimitive.Portal>
          </DialogPrimitive.Root>
        )
      })()}
    </>
  )
}
