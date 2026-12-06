import { useEffect, useRef, useState, useSyncExternalStore } from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { ArrowDown, ArrowLeft, Check, CircleAlert, Copy, Download, Folder, MessageSquare, Square } from 'lucide-react'
import { toast } from 'sonner'
import { siGooglegemini } from 'simple-icons'
import { HarnessGlyph } from '../components/HarnessIcon'
import { Button } from '../ui/components/button'
import { cn, DESKTOP, useMedia } from '../lib'
import { elapsed, outputLines, outputPollDelay, type TaskOutput, type TaskStatus, type TaskView } from './backgroundTaskModel'

// Background commands beside the conversation: a list of what runs and what ended, and one
// task's details: its command, folder, status, time, exit code when known, and the output the
// machine kept. On a wide pane the two sit side by side; on a narrow one the details replace
// the list; on a phone they open full screen.

const STATUS: Record<TaskStatus, { label: string; color: string; dot: string }> = {
  running: { label: 'Running', color: 'text-info', dot: 'bg-info animate-pulse' },
  completed: { label: 'Completed', color: 'text-success', dot: 'bg-success' },
  failed: { label: 'Failed', color: 'text-danger', dot: 'bg-danger' },
  stopped: { label: 'Stopped', color: 'text-muted-foreground', dot: 'bg-faint-foreground' },
  unknown: { label: 'Outcome unknown', color: 'text-warning', dot: 'bg-warning' },
}

const HARNESS_NAME = { claude: 'Claude Code', codex: 'Codex', antigravity: 'Antigravity', gemini: 'Gemini CLI' } as Record<string, string>

function ProviderMark({ harness }: { harness: TaskView['harness'] }) {
  if (harness !== 'gemini') return <HarnessGlyph harness={harness} px={16} className="shrink-0" />
  return (
    <svg viewBox="0 0 24 24" width="16" height="16" aria-hidden className="shrink-0 fill-current text-info">
      <path d={siGooglegemini.path} />
    </svg>
  )
}

export function TaskStatusLabel({ status }: { status: TaskStatus }) {
  const state = STATUS[status] ?? STATUS.unknown
  return (
    <span className={cn('inline-flex items-center gap-1.5 text-xs', state.color)}>
      {status === 'completed' ? <Check className="size-3.5" /> : status === 'failed' ? <CircleAlert className="size-3.5" /> : <span className={cn('size-1.5 rounded-full', state.dot)} />}
      {state.label}
    </span>
  )
}

function useNow(on: boolean) {
  const [now, setNow] = useState(() => Date.now())
  useEffect(() => {
    if (!on) return
    setNow(Date.now())
    const t = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(t)
  }, [on])
  return now
}

/** What asking to stop gives back; it settles when the request is taken or refused. */
export type StopResult = void | boolean | Promise<boolean | void>

/** Whether a container is wide enough (Tailwind's @3xl, 48rem) for the list and details side by side. */
function useWide(box: React.RefObject<HTMLDivElement | null>) {
  const [wide, setWide] = useState(false)
  useEffect(() => {
    const el = box.current
    if (!el) return
    const rem = parseFloat(getComputedStyle(document.documentElement).fontSize) || 16
    const check = () => setWide(el.clientWidth >= 48 * rem)
    check()
    const watch = new ResizeObserver(check)
    watch.observe(el)
    return () => watch.disconnect()
  }, [box])
  return wide
}

function usePageVisible() {
  return useSyncExternalStore(
    (on) => {
      document.addEventListener('visibilitychange', on)
      return () => document.removeEventListener('visibilitychange', on)
    },
    () => document.visibilityState !== 'hidden',
    () => true,
  )
}

/** fetches counts answers received, so a browser test can see when output is (not) asked for. */
type Loaded = TaskOutput & { state: 'loading' | 'ready' | 'error' | 'latest'; fetches: number }

/**
 * A task's kept output, asked for as long as its details are open: every two seconds while it
 * runs, every five once it has ended (a harness can say a command ended before the last of its
 * output is in), and at once whenever its status or exit code changes.
 */
function useTaskOutput(task: TaskView, load: ((id: string) => Promise<TaskOutput>) | undefined, shown: boolean): Loaded {
  const [out, setOut] = useState<Loaded>({ text: '', truncated: false, state: 'loading', fetches: 0 })
  // Not asked for while nobody can see it (another tab, a folded pane, a hidden page); asked
  // for at once when it can be seen again.
  const pageVisible = usePageVisible()
  const delay = outputPollDelay(task.status, shown && pageVisible)
  useEffect(() => {
    if (!load || delay === undefined) return
    let live = true
    let timer: ReturnType<typeof setTimeout> | undefined
    const tick = () =>
      load(task.id).then(
        (r) => live && setOut((o) => ({ text: r.text, truncated: r.truncated, state: 'ready', fetches: o.fetches + 1 })),
        () => live && setOut((o) => ({ ...(o.state === 'ready' ? o : { text: '', truncated: false, state: 'error' as const }), fetches: o.fetches + 1 })),
      ).finally(() => {
        if (live) timer = setTimeout(tick, delay)
      })
    void tick()
    return () => {
      live = false
      clearTimeout(timer)
    }
  }, [task.id, task.status, task.exitCode, load, delay])
  // A host that keeps no output has only the latest line, which is never all of it.
  if (!load) return { text: task.latest ?? '', truncated: true, state: 'latest', fetches: 0 }
  return out
}

/**
 * Asking to stop one task. The request settling means it was taken (or refused), not that the
 * task has stopped: that is its status, from the machine. A task still running after is offered
 * again. The session page toasts its own refusals.
 */
function useStop(task: TaskView, onStop?: (id: string) => StopResult) {
  const [stopping, setStopping] = useState(false)
  useEffect(() => setStopping(false), [task.status])
  const stop = () => {
    if (!onStop) return
    setStopping(true)
    const ask = async () => {
      try {
        await onStop(task.id)
      } catch {
        toast.error(`Could not stop ${task.title}.`)
      } finally {
        setStopping(false)
      }
    }
    void ask()
  }
  return { stopping, stop }
}

const ERROR_LINE = /\bERROR\b|\bError:|\bFAIL(ED)?\b|\bpanic:/
const OK_LINE = /✓|^ok\s|\bPASS\b/

export function TaskDetails({
  task,
  load,
  onBack,
  onStop,
  onReveal,
  canSteer = true,
  shown = true,
  className,
}: {
  task: TaskView
  load?: (id: string) => Promise<TaskOutput>
  onBack?: () => void
  onStop?: (id: string) => StopResult
  onReveal?: (itemId: string) => void
  canSteer?: boolean
  /** Whether it can be seen: output is not asked for while it can't. */
  shown?: boolean
  className?: string
}) {
  const running = task.status === 'running'
  const now = useNow(running)
  const out = useTaskOutput(task, load, shown)
  const lines = outputLines(out.text)
  const [following, setFollowing] = useState(true)
  const [copied, setCopied] = useState(false)
  const { stopping, stop } = useStop(task, onStop)
  const log = useRef<HTMLDivElement>(null)
  // Kept output is bounded, so new lines can arrive as old ones drop off and the count stays
  // the same: follow the text itself. Scrolling up (or the toggle) pauses until asked again.
  useEffect(() => {
    if (following && log.current) log.current.scrollTop = log.current.scrollHeight
  }, [following, out.text])
  useEffect(() => {
    if (!copied) return
    const timer = setTimeout(() => setCopied(false), 2000)
    return () => clearTimeout(timer)
  }, [copied])
  const plain = lines.join('\n')
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(plain)
      setCopied(true)
    } catch {
      toast.error('Could not copy the output. Try downloading it.')
    }
  }
  const download = () => {
    const url = URL.createObjectURL(new Blob([plain + '\n'], { type: 'text/plain' }))
    const a = document.createElement('a')
    a.href = url
    a.download = `${(task.title || task.id).replace(/[^\w.-]+/g, '-').slice(0, 60)}.log`
    a.click()
    setTimeout(() => URL.revokeObjectURL(url), 1000)
  }
  const time = elapsed(task, now)
  const stoppable = running && !!onStop
  const stopNote = !task.canStop ? (task.stopNote ?? 'This task can’t be stopped on its own.') : undefined
  const ended = task.endedAt ? new Date(task.endedAt) : undefined

  return (
    <section aria-label={`${task.title} details`} className={cn('flex min-h-0 min-w-0 flex-1 flex-col bg-card', className)} data-testid="task-detail" data-fetches={out.fetches}>
      <header className="shrink-0 border-b border-border px-4 py-4 @3xl:px-5">
        {onBack && (
          <button type="button" onClick={onBack} className="mb-4 flex cursor-pointer items-center gap-1.5 text-xs text-muted-foreground hover:text-foreground @3xl:hidden">
            <ArrowLeft className="size-3.5" /> All tasks
          </button>
        )}
        <div className="flex items-start gap-3">
          <div className="min-w-0 flex-1">
            {/* A Codex task is named by its command, which can be a long script: three lines of
                it here, all of it below and on hover. */}
            <h3 className="line-clamp-3 break-words text-base font-semibold [overflow-wrap:anywhere]" title={task.title}>
              {task.title}
            </h3>
            <div className="mt-1.5 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
              <span className="inline-flex items-center gap-1.5">
                <ProviderMark harness={task.harness} />
                {HARNESS_NAME[task.harness] ?? task.harness}
              </span>
              <span>Background command</span>
            </div>
          </div>
          {stoppable && (
            <Button
              variant="outline"
              size="sm"
              disabled={!task.canStop || !canSteer || stopping}
              aria-describedby={stopNote ? `stop-note-${task.id}` : undefined}
              className="shrink-0 text-danger hover:text-danger"
              onClick={stop}
              aria-label={`Stop ${task.title}`}
            >
              <Square className="size-3 fill-current" /> {stopping ? 'Stopping…' : 'Stop'}
            </Button>
          )}
        </div>
        <div className="mt-4 flex flex-wrap items-center gap-x-4 gap-y-2">
          <TaskStatusLabel status={task.status} />
          {time && (
            <span className="font-mono text-xs text-muted-foreground" title={task.startedAt ? `Started ${new Date(task.startedAt).toLocaleString()}` : undefined}>
              {time}
            </span>
          )}
          {task.exitCode !== undefined && <span className="font-mono text-xs text-muted-foreground">Exit {task.exitCode}</span>}
        </div>
        {stoppable && stopNote && (
          <p id={`stop-note-${task.id}`} className="mt-3 text-xs text-muted-foreground">
            {stopNote}
          </p>
        )}
      </header>

      {/* The command, its folder and any notice scroll within a quarter of the screen, so the
          output and its controls stay in reach on a short phone. */}
      <div className="max-h-[25dvh] shrink-0 overflow-y-auto px-4 pt-4 @3xl:px-5" data-testid="task-meta">
        {task.command && (
          <div className="rounded-md border border-border bg-code px-3 py-2.5" aria-label="Command">
            <code className="block whitespace-pre-wrap break-words text-xs leading-5 text-code-foreground [overflow-wrap:anywhere]">
              <span className="select-none text-faint-foreground">$ </span>
              {task.command}
            </code>
          </div>
        )}
        {task.cwd && (
          <div className="mt-2 flex items-start gap-1.5 text-[11px] text-muted-foreground">
            <Folder className="mt-0.5 size-3 shrink-0" />
            <span className="break-all font-mono">{task.cwd}</span>
          </div>
        )}
        {task.status === 'unknown' && (
          <p className="mt-3 border-l-2 border-border-strong py-1 pl-3 text-[13px] leading-5 text-muted-foreground">
            This task is no longer running, but no final result was received.
          </p>
        )}
      </div>

      <div className="mt-4 flex shrink-0 items-center justify-between gap-2 border-b border-border px-4 @3xl:px-5">
        <h4 className="pb-2.5 text-xs font-medium">Output</h4>
        {out.state !== 'latest' && lines.length > 0 && <span className="pb-2 text-[11px] text-faint-foreground">{lines.length} lines</span>}
      </div>

      <div className="flex min-h-0 flex-1 flex-col">
        {out.state === 'latest' ? (
          <p className="shrink-0 border-b border-border px-4 py-2 text-xs text-muted-foreground">Only the latest line is available from this machine.</p>
        ) : out.truncated ? (
          <p className="shrink-0 border-b border-border px-4 py-2 text-xs text-muted-foreground">Earlier output is unavailable. Copy and download include the retained output.</p>
        ) : null}
        <div
          ref={log}
          onScroll={() => {
            const el = log.current
            if (el && el.scrollHeight - el.scrollTop - el.clientHeight > 30) setFollowing(false)
          }}
          tabIndex={0}
          aria-label="Task output"
          className="min-h-24 flex-1 overflow-auto bg-code/40 py-3 outline-offset-[-2px]"
          data-testid="task-log"
        >
          {!lines.length && (
            <p className="px-4 text-xs text-muted-foreground">
              {out.state === 'loading' ? 'Loading output…' : out.state === 'error' ? 'Could not load the output.' : out.truncated ? 'This output is no longer kept.' : running ? 'Waiting for output…' : 'No output was captured.'}
            </p>
          )}
          {lines.length > 0 && (
            <pre className="m-0 w-max min-w-full font-mono text-[11px] leading-[1.9] @3xl:text-xs">
              {lines.map((line, i) => (
                <span key={i} className={cn('flex pr-5', ERROR_LINE.test(line) ? 'bg-danger/5 text-danger' : OK_LINE.test(line) ? 'text-success' : 'text-code-foreground')}>
                  <span aria-hidden className="sticky left-0 mr-3 w-9 shrink-0 select-none bg-card/95 pr-2 text-right text-faint-foreground/60">
                    {i + 1}
                  </span>
                  <span>{line || ' '}</span>
                </span>
              ))}
            </pre>
          )}
        </div>
        <footer className="flex shrink-0 flex-wrap items-center justify-between gap-2 border-t border-border px-3 py-2">
          {running ? (
            <Button variant="ghost" size="sm" aria-pressed={following} onClick={() => setFollowing(!following)} className={following ? 'text-info' : 'text-muted-foreground'}>
              <ArrowDown className="size-3.5" />
              {following ? 'Following output' : 'Follow output'}
            </Button>
          ) : (
            <span className="px-1 text-[11px] text-muted-foreground">{ended ? `Ended at ${ended.toLocaleTimeString()}` : 'Final result unavailable'}</span>
          )}
          <div className="flex items-center gap-1">
            {task.itemId && onReveal && (
              <Button variant="ghost" size="iconSm" aria-label="Show in conversation" title="Show in conversation" onClick={() => onReveal(task.itemId!)}>
                <MessageSquare />
              </Button>
            )}
            <Button variant="ghost" size="iconSm" aria-label="Copy output" title={copied ? 'Copied' : 'Copy output'} disabled={!lines.length} onClick={() => void copy()}>
              {copied ? <Check className="text-success" /> : <Copy />}
            </Button>
            <Button variant="ghost" size="iconSm" aria-label="Download output" title="Download output" disabled={!lines.length} onClick={download}>
              <Download />
            </Button>
          </div>
        </footer>
      </div>
    </section>
  )
}

export function TaskList({
  running,
  finished,
  selected,
  onSelect,
  onStop,
  canSteer = true,
  label = 'Background tasks',
}: {
  running: TaskView[]
  finished: TaskView[]
  selected?: string
  onSelect: (id: string, opener: HTMLButtonElement) => void
  onStop?: (id: string) => StopResult
  canSteer?: boolean
  label?: string
}) {
  const now = useNow(running.length > 0)
  if (!running.length && !finished.length) return <p className="px-4 py-6 text-center text-xs text-muted-foreground">Nothing is running in the background.</p>
  return (
    <nav aria-label={label}>
      {[
        { label: 'Running', tasks: running },
        { label: 'Recent', tasks: finished },
      ]
        .filter((g) => g.tasks.length > 0)
        .map((group) => (
          <div key={group.label} className="py-2">
            <div className="px-4 py-2 text-xs text-muted-foreground">
              {group.label}
              <span className="ml-2 text-faint-foreground">{group.tasks.length}</span>
            </div>
            <ul className="space-y-0.5 px-2">
              {group.tasks.map((t) => (
                <li
                  key={t.id}
                  className={cn(
                    'relative rounded-lg border',
                    selected === t.id ? 'border-border bg-card' : 'border-transparent hover:bg-elevated',
                  )}
                >
                  <button
                    type="button"
                    aria-label={`Inspect ${t.title}`}
                    aria-current={selected === t.id ? 'true' : undefined}
                    onClick={(e) => onSelect(t.id, e.currentTarget)}
                    className="flex w-full min-w-0 cursor-pointer items-start gap-2.5 rounded-lg px-2.5 py-2.5 text-left"
                  >
                    <span className="mt-0.5">
                      <ProviderMark harness={t.harness} />
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className={cn('block truncate text-[13px] font-medium', stoppable(t) && onStop && 'pr-6')}>{t.title}</span>
                      <span className="mt-1.5 flex items-center justify-between gap-2">
                        <TaskStatusLabel status={t.status} />
                        <span className="shrink-0 font-mono text-[10px] text-faint-foreground">{elapsed(t, now)}</span>
                      </span>
                    </span>
                  </button>
                  {stoppable(t) && onStop && (
                    <span className="absolute top-1.5 right-1.5">
                      <RowStop task={t} onStop={onStop} canSteer={canSteer} />
                    </span>
                  )}
                </li>
              ))}
            </ul>
          </div>
        ))}
    </nav>
  )
}

/** Stop beside a running task's row: only that task, as in its details. */
function stoppable(t: TaskView) {
  return t.status === 'running' && t.canStop
}

function RowStop({ task, onStop, canSteer }: { task: TaskView; onStop: (id: string) => StopResult; canSteer: boolean }) {
  const { stopping, stop } = useStop(task, onStop)
  return (
    <Button
      variant="ghost"
      size="iconSm"
      disabled={!canSteer || stopping}
      aria-label={`Stop ${task.title}`}
      title={stopping ? 'Stopping…' : 'Stop'}
      className="shrink-0 text-danger hover:text-danger"
      onClick={stop}
    >
      <Square className="size-3 fill-current" />
    </Button>
  )
}

/**
 * The list and the details of one task. Wide (the container at 3xl and up): side by side. On a
 * desktop narrower than that the details replace the list, with a way back; on a phone they
 * open full screen over everything, and closing them returns focus to the row that opened them.
 */
export function BackgroundTasksView({
  running,
  finished,
  load,
  onStop,
  onReveal,
  canSteer,
  visible = true,
  header,
  className,
}: {
  running: TaskView[]
  finished: TaskView[]
  load?: (id: string) => Promise<TaskOutput>
  onStop?: (id: string) => StopResult
  onReveal?: (itemId: string) => void
  canSteer: boolean
  /** Whether the view can be seen (its pane may stay mounted while folded or on another tab). */
  visible?: boolean
  header?: React.ReactNode
  className?: string
}) {
  const desktop = useMedia(DESKTOP)
  const opener = useRef<HTMLButtonElement | null>(null)
  const box = useRef<HTMLDivElement>(null)
  const wide = useWide(box)
  const [selected, setSelected] = useState<string | null>(null)
  const all = [...running, ...finished]
  // The one chosen; on a wide pane, the first one when none is.
  const task = all.find((t) => t.id === selected) ?? null
  const shown = task ?? all[0] ?? null
  const details = (t: TaskView, back: boolean) => (
    // On a pane too narrow for both, the first task's details are drawn but hidden until one is
    // picked: nobody sees them, so they ask for nothing.
    <TaskDetails key={t.id} task={t} load={load} onBack={back ? () => setSelected(null) : undefined} onStop={onStop} onReveal={onReveal} canSteer={canSteer} shown={visible && (task !== null || wide)} />
  )
  return (
    <div ref={box} className={cn('@container flex min-h-0 flex-1 flex-col', className)} data-testid="background-tasks">
      <div className={cn('grid min-h-0 flex-1 overflow-hidden', shown && '@3xl:grid-cols-[250px_minmax(0,1fr)]')}>
        <div className={cn('min-h-0 min-w-0 flex-col overflow-y-auto bg-sidebar @3xl:flex @3xl:border-r @3xl:border-border', desktop && task ? 'hidden' : 'flex')}>
          {header}
          <TaskList running={running} finished={finished} selected={desktop ? shown?.id : undefined} onSelect={(id, el) => ((opener.current = el), setSelected(id))} onStop={onStop} canSteer={canSteer} />
        </div>
        {desktop && shown && <div className={cn('min-h-0 min-w-0 flex-col @3xl:flex', task ? 'flex' : 'hidden')}>{details(shown, true)}</div>}
      </div>
      <DialogPrimitive.Root open={!desktop && task !== null} onOpenChange={(open) => !open && setSelected(null)}>
        <DialogPrimitive.Portal>
          <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-black/60" />
          <DialogPrimitive.Content
            aria-describedby={undefined}
            onCloseAutoFocus={(e) => {
              e.preventDefault()
              opener.current?.focus()
            }}
            className="fixed inset-0 z-50 flex min-w-0 flex-col bg-card pb-[env(safe-area-inset-bottom)] pt-[env(safe-area-inset-top)] text-foreground outline-none"
          >
            <DialogPrimitive.Title className="sr-only">Background task details</DialogPrimitive.Title>
            {task && details(task, true)}
          </DialogPrimitive.Content>
        </DialogPrimitive.Portal>
      </DialogPrimitive.Root>
    </div>
  )
}
