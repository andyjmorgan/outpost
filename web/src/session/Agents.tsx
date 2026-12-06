import { useEffect, useMemo, useRef, useState } from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { SquareTerminal, Users } from 'lucide-react'
import type { BackgroundTask, Harness } from '../outpost/sessions'
import { cn } from '../lib'
import { type Ctx } from './controls'
import { SubagentCard, taskCard } from './SubagentCard'
import { revealItem } from './Conversation'
import type { useSessionWork } from './sessionWork'
import { clock, endedOnOlderHost, taskView, type TaskOutput } from './backgroundTaskModel'
import { BackgroundTasksView, type StopResult } from './BackgroundTasks'

// Everything a session has going on beside its main thread: the sub-agents it started and the
// tasks it left running in the background. A small pill floats over the conversation while
// there is any; it opens a panel that lists them, with what each is doing and a way to stop it.

type WorkTab = 'agents' | 'jobs'

/** The program and first word shown for a background command on the pill. */
function short(t: BackgroundTask): string {
  const title = t.title || 'Background task'
  const words = title.trim().split(/\s+/)
  return words.slice(0, words[0] === 'npm' || words[0] === 'go' || words[0] === 'make' ? 2 : 1).join(' ')
}

function taskTitle(task: BackgroundTask) {
  return task.title || (task.kind === 'subagent' ? 'Sub-agent' : 'Background task')
}

export function Agents({
  work,
  canSteer,
  onStop,
  ctx,
  panel,
  visible = true,
  harness,
  loadOutput,
}: {
  work: ReturnType<typeof useSessionWork>
  canSteer: boolean
  onStop: (taskId: string) => StopResult
  /** The session's harness, which ran its background commands. */
  harness: Harness
  /** A task's kept output (session.taskOutput), when the machine keeps it. */
  loadOutput?: (taskId: string) => Promise<TaskOutput>
  /** How the sub-agent's own steps are drawn (requests, images, answering). */
  ctx: Ctx
  /** A desktop panel shows only its own list. On phones the pill opens either list in a sheet. */
  panel?: WorkTab
  visible?: boolean
}) {
  const [open, setOpen] = useState<WorkTab | null>(null)
  const [now, setNow] = useState(() => Date.now())
  const { items, agents, linked, tasks, working, agentCount, agentsWithoutCards, recent, ended } = work
  const ticking = visible && (tasks.length > 0 || recent.length > 0)
  useEffect(() => {
    if (!ticking) return
    setNow(Date.now())
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [ticking])
  const running = useMemo(() => tasks.map((t) => taskView(t, harness)), [tasks, harness])
  const finished = useMemo(
    () => [
      ...ended.filter((t) => t.kind !== 'subagent').map((t) => taskView(t, harness)),
      ...recent
        .filter(({ task }) => task.kind !== 'subagent')
        .map(({ task }) => endedOnOlderHost(task, harness, items.find((i) => i.id === task.itemId))),
    ],
    [ended, recent, items, harness],
  )
  // A failure stays on the pill for a few seconds, so it is noticed with the panel shut: one
  // that failed while the session was open, not one it already had.
  const failedSeen = useRef<Set<string> | null>(null)
  const [failedNow, setFailedNow] = useState<{ title: string; kind: string } | null>(null)
  useEffect(() => {
    const failed = finished.filter((t) => t.status === 'failed').map((t) => t.id)
    if (failedSeen.current === null) {
      failedSeen.current = new Set(failed)
      return
    }
    const fresh = finished.find((t) => t.status === 'failed' && !failedSeen.current!.has(t.id))
    failed.forEach((id) => failedSeen.current!.add(id))
    if (fresh) setFailedNow({ title: fresh.title, kind: 'command' })
  }, [finished])
  useEffect(() => {
    if (!failedNow) return
    const t = setTimeout(() => setFailedNow(null), 8000)
    return () => clearTimeout(t)
  }, [failedNow])
  const agentFailure = recent.find((e) => e.task.kind === 'subagent' && items.find((i) => i.id === e.task.itemId)?.status === 'failed' && now - e.at < 8000)
  const failure = failedNow ?? (agentFailure ? { title: taskTitle(agentFailure.task), kind: 'subagent' } : null)
  if (!panel && agentCount === 0 && tasks.length === 0 && recent.length === 0 && finished.length === 0) return null
  const shown = panel ?? open
  const recentAgents = recent.filter(
    ({ task }) => task.kind === 'subagent' && !agents.some((a) => a.id === task.itemId || a.body?.agentId === task.id),
  )
  const totalAgents = agentCount + recentAgents.length
  const since = (t: BackgroundTask) => {
    const at = Date.parse(t.startedAt ?? '')
    return Number.isFinite(at) ? clock(now - at) : ''
  }
  const reveal = (itemId: string) => {
    setOpen(null)
    revealItem(itemId)
  }
  const jobs = (
    <BackgroundTasksView
      running={running}
      finished={finished}
      load={loadOutput}
      onStop={onStop}
      onReveal={reveal}
      canSteer={canSteer}
      visible={visible}
    />
  )

  const openAgent = () => {
    if (panel) return
    setOpen(null)
    return () => setOpen('agents')
  }
  const list = (
    <>
      {!panel && <div role="tablist" aria-label="What is running beside the conversation" className="flex shrink-0 gap-1 border-b border-border px-3">
        {(
          [
            ['agents', 'Sub-agents', totalAgents],
            ['jobs', 'Background tasks', tasks.length],
          ] as const
        ).map(([id, name, count]) => (
          <button
            key={id}
            type="button"
            role="tab"
            aria-selected={shown === id}
            onClick={() => setOpen(id)}
            className={cn(
              '-mb-px flex cursor-pointer items-center gap-1.5 border-b-2 px-2 py-2 text-xs font-medium',
              shown === id ? 'border-accent text-foreground' : 'border-transparent text-muted-foreground hover:text-foreground',
            )}
          >
            {name}
            <span className="font-mono text-[11px] text-faint-foreground">{count}</span>
          </button>
        ))}
      </div>}
      {shown === 'jobs' ? (
        <div role={panel ? undefined : 'tabpanel'} className="flex min-h-24 flex-1 flex-col overflow-hidden">{jobs}</div>
      ) : (
      <ul role={panel ? undefined : 'tabpanel'} className="min-h-24 flex-1 divide-y divide-border overflow-y-auto">
        {totalAgents === 0 && (
          <li className="px-4 py-6 text-center text-xs text-muted-foreground">No sub-agents in this session.</li>
        )}
        {agents.map((a) => (
          <li key={a.id} className="p-2">
            <SubagentCard
              item={a}
              steps={ctx.children(a.id)}
              task={linked.get(a.id)}
              onOpen={openAgent}
              onStop={canSteer && linked.has(a.id) ? () => onStop(linked.get(a.id)!.id) : undefined}
            />
          </li>
        ))}
        {agentsWithoutCards.map((t) => (
          <li key={t.id} className="p-2">
            <SubagentCard item={taskCard(t)} steps={[]} task={t} onOpen={openAgent} onStop={canSteer ? () => onStop(t.id) : undefined} />
          </li>
        ))}
        {recentAgents.length > 0 && (
          <li className="px-4 pb-1 pt-2.5 text-[10.5px] font-semibold uppercase tracking-wider text-faint-foreground">Just finished</li>
        )}
        {recentAgents.map(({ task: t, at }) => (
          <li key={t.id} data-testid="task-ended" className="p-2">
            <SubagentCard item={taskCard(t, at)} steps={[]} onOpen={openAgent} />
          </li>
        ))}
      </ul>
      )}
    </>
  )
  if (panel) return list
  return (
    <>
      {/* One control, a count for each kind: sub-agents (how many are working, or how many
          there were) and background tasks. Each half opens the panel on its own tab. */}
      <div
        data-testid="agents-pill"
        className={cn('absolute bottom-2 left-1/2 flex h-7 -translate-x-1/2 items-stretch divide-x divide-border overflow-hidden rounded-full border bg-card text-[11px] font-medium shadow-lg', failure ? 'border-danger' : 'border-border')}
      >
        {totalAgents > 0 && (
          <button
            type="button"
            aria-label={`${working} of ${totalAgents} sub-agents working`}
            onClick={() => setOpen('agents')}
            className="flex cursor-pointer items-center gap-1.5 px-2.5 text-muted-foreground hover:bg-elevated hover:text-foreground"
          >
            <Users className={cn('size-3.5', working > 0 && 'text-accent')} />
            <span className="font-mono">{working || totalAgents}</span>
          </button>
        )}
        {failure ? (
          <button
            type="button"
            aria-label={`${failure.title} failed`}
            onClick={() => setOpen(failure.kind === 'subagent' ? 'agents' : 'jobs')}
            className="flex max-w-56 cursor-pointer items-center gap-1.5 px-2.5 text-danger hover:text-danger-strong"
          >
            {failure.kind === 'subagent' ? (
              <Users className="size-3.5 shrink-0" />
            ) : (
              <SquareTerminal className="size-3.5 shrink-0" />
            )}
            <span className="truncate">{failure.title}</span>
            <span className="shrink-0">failed</span>
          </button>
        ) : tasks.length === 1 ? (
          <button
            type="button"
            aria-label="1 background task running"
            onClick={() => setOpen('jobs')}
            className="flex max-w-56 cursor-pointer items-center gap-1.5 px-2.5 text-muted-foreground hover:bg-elevated hover:text-foreground"
          >
            <SquareTerminal className="size-3.5 shrink-0 text-info" />
            <span className="truncate">{short(tasks[0])}</span>
            {since(tasks[0]) && <span className="shrink-0 font-mono text-foreground">{since(tasks[0])}</span>}
          </button>
        ) : tasks.length > 0 || finished.length > 0 ? (
          <button
            type="button"
            aria-label={`${tasks.length} background ${tasks.length === 1 ? 'task' : 'tasks'} running`}
            onClick={() => setOpen('jobs')}
            className="flex cursor-pointer items-center gap-1.5 px-2.5 text-muted-foreground hover:bg-elevated hover:text-foreground"
          >
            <SquareTerminal className={cn('size-3.5', tasks.length > 0 && 'text-info')} />
            <span className="font-mono">{tasks.length}</span>
          </button>
        ) : null}
      </div>
      {open !== null && (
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
    </>
  )
}
