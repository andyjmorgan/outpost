import { createContext, useContext, useId } from 'react'
import { ArrowRightLeft, Check, ChevronRight, Circle, CircleAlert, Clock, OctagonX, Square, Wrench } from 'lucide-react'
import type { BackgroundTask, Harness, Item } from '../outpost/sessions'
import { cn } from '../lib'
import { Button } from '../ui/components/button'
import { Elapsed, SubagentIdentity } from './SubagentHeader'
import { ToolStack } from './ToolStack'
import { serverIconsOf, toolIcon } from './toolIcons'

export interface AgentSelection {
  item: Item
  steps: Item[]
  task?: BackgroundTask
  back?: () => void
}

export const AgentNavigation = createContext<{
  open: (selection: AgentSelection) => void
  selected?: string
  childControls?: boolean
  harness?: Harness
  linked?: Map<string, BackgroundTask>
  stop?: (item: Item, task?: BackgroundTask) => void
}>({ open: () => {} })

export function taskCard(task: BackgroundTask, ended?: number): Item {
  return {
    id: task.itemId || 'task:' + task.id,
    type: 'subagent',
    status: ended ? 'completed' : 'running',
    startedAt: task.startedAt,
    endedAt: ended ? new Date(ended).toISOString() : undefined,
    parentItemId: null,
    body: { title: task.title, agentId: task.id, agentType: task.agentType, toolCount: task.tools, lastTool: task.lastTool },
  }
}

export function agentState(item: Item) {
  if (item.status === 'running' && item.body?.activity === 'idle') return 'Idle'
  return { running: 'Working', completed: 'Complete', waiting: 'Waiting', interrupted: 'Stopped', failed: 'Failed', declined: 'Denied', blocked: 'Blocked' }[
    item.status
  ]
}

export function StatusMark({ item }: { item: Item }) {
  const state = agentState(item)
  const Icon =
    state === 'Complete' ? Check : state === 'Idle' ? Circle : state === 'Waiting' ? Clock : state === 'Failed' || state === 'Blocked' ? CircleAlert : OctagonX
  return (
    <span
      role="img"
      aria-label={state}
      title={state}
      className={cn(
        'inline-grid size-3.5 shrink-0 place-items-center text-muted-foreground',
        state === 'Waiting' && 'text-warning',
        (state === 'Failed' || state === 'Blocked') && 'text-danger',
      )}
    >
      {state === 'Working' ? (
        <span className="size-2 rounded-full bg-accent" />
      ) : (
        <Icon className={state === 'Idle' ? 'size-2.5' : 'size-3.5'} />
      )}
    </span>
  )
}

export function stoppable(item: Item, task?: BackgroundTask) {
  return (
    (item.status === 'running' || item.status === 'waiting') &&
    agentState(item) !== 'Idle' &&
    !!(task || item.body?.childSessionId || item.body?.agentId)
  )
}

export function AgentStop({ title, onClick }: { title: string; onClick: () => void }) {
  return (
    <Button
      variant="ghost"
      size="sm"
      aria-label={'Stop ' + title}
      onClick={onClick}
      className="relative z-10 shrink-0 gap-1 self-end rounded-md px-2 [&_svg]:size-2"
    >
      <Square className="fill-current" />
      Stop
    </Button>
  )
}

export function SubagentCard({
  item,
  steps,
  task: given,
  onOpen,
  onStop,
}: {
  item: Item
  steps: Item[]
  task?: BackgroundTask
  onOpen?: () => (() => void) | undefined
  onStop?: () => void
}) {
  const nav = useContext(AgentNavigation)
  const description = useId()
  const task = given ?? nav.linked?.get(item.id)
  const waiting = steps.some((s) => s.type === 'request' && s.status === 'waiting')
  const live = waiting
    ? { ...item, status: 'waiting' as const }
    : task && item.status !== 'waiting'
      ? { ...item, status: 'running' as const }
      : item
  const title = item.body?.title || task?.title || 'Sub-agent'
  const observed = steps.filter((i) => toolIcon(i)).length
  const known = typeof item.body?.toolCount === 'number' ? item.body.toolCount : task?.tools
  const count = known === undefined ? (observed ? observed + '+' : '—') : Math.max(known, observed)
  const turns = item.body?.turnCount ?? '—'
  const toolsLabel =
    known === undefined ? (observed ? 'At least ' + observed + ' tool calls' : 'Tool count unavailable') : count + ' tool calls'
  const turnsLabel = turns === '—' ? 'Turn count unavailable' : turns + (turns === 1 ? ' turn' : ' turns')
  const stop = onStop ?? (nav.stop && (() => nav.stop!(item, task)))
  const last = task?.lastTool || item.body?.lastTool
  const icons = observed || !last ? steps : [{ ...item, type: last === 'Bash' ? 'command' : 'tool', body: { name: last } }]
  return (
    <div
      data-shape="subagent"
      data-status={live.status}
      className={cn(
        'group relative isolate grid grid-cols-[minmax(0,1fr)_auto] items-start gap-x-2 gap-y-1 rounded-lg border border-border-strong bg-card px-3 py-2.5 hover:border-accent/65',
        nav.selected === item.id && 'border-accent',
      )}
    >
      <button
        type="button"
        aria-label={'Open ' + title}
        aria-describedby={description}
        title={[agentState(live), toolsLabel, turnsLabel].join(' · ')}
        onClick={() => {
          const back = onOpen?.()
          nav.open({ item: live, steps, task, back })
        }}
        className="absolute inset-0 z-[1] cursor-pointer rounded-lg focus-visible:outline-2 focus-visible:outline-accent"
      />
      <span id={description} className="sr-only">
        {[agentState(live), nav.harness, item.body?.model, item.body?.role || task?.agentType, toolsLabel, turnsLabel]
          .filter(Boolean)
          .join(', ')}
      </span>
      <span className="flex min-w-0 items-center gap-1.5 text-sm font-semibold">
        <StatusMark item={live} />
        <span className="truncate">{title}</span>
        <ChevronRight className="size-3 shrink-0 text-faint-foreground" />
      </span>
      <Elapsed item={live} />
      <SubagentIdentity item={item} fallbackRole={task?.agentType} harness={nav.harness} />
      <span className="isolate col-start-1 row-start-3 flex items-center gap-1.5 font-mono text-xs leading-5 text-muted-foreground">
        <span className="inline-flex items-center gap-1.5" aria-label={toolsLabel} title={toolsLabel}>
          {icons.some((i) => toolIcon(i)) ? (
            <ToolStack compact items={icons} serverIcons={serverIconsOf(icons)} />
          ) : (
            <Wrench className="size-3.5" />
          )}
          {count}
        </span>
        <span className="ml-2 inline-flex items-center gap-1" aria-label={turnsLabel} title={turnsLabel}>
          <ArrowRightLeft className="size-3.5" />
          {turns}
        </span>
      </span>
      {stop && (!item.body?.childSessionId || nav.childControls) && stoppable(live, task) && (
        <span className="relative z-[2] col-start-2 row-start-2 row-end-4 self-end">
          <AgentStop title={title} onClick={stop} />
        </span>
      )}
    </div>
  )
}
