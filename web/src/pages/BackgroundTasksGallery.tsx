import { useCallback, useRef, useState } from 'react'
import { Link } from 'react-router-dom'
import { ArrowDown, ArrowLeft, RotateCcw, SquareTerminal } from 'lucide-react'
import { PageHeader } from '../components/PageHeader'
import { Button } from '../ui/components/button'
import { BackgroundTasksView } from '../session/BackgroundTasks'
import type { TaskView } from '../session/backgroundTaskModel'
import { backgroundTaskSamples, type TaskSample } from './backgroundTaskSamples'

function fresh(): { tasks: TaskView[]; output: Map<string, { lines: string[]; truncated: boolean; next?: string[] }> } {
  const now = Date.now()
  const tasks = backgroundTaskSamples.map(({ ago, ran, output: _o, outputTruncated: _t, nextOutput: _n, ...t }: TaskSample) => ({
    ...t,
    startedAt: new Date(now - ago * 1000).toISOString(),
    endedAt: ran !== undefined ? new Date(now - (ago - ran) * 1000).toISOString() : undefined,
  }))
  const output = new Map(backgroundTaskSamples.map((t) => [t.id, { lines: [...t.output], truncated: !!t.outputTruncated, next: t.nextOutput }]))
  return { tasks, output }
}

/** The session's background task panel on sample data. Nothing here talks to a machine. */
export function BackgroundTasksGallery() {
  const [state, setState] = useState(fresh)
  const output = useRef(state.output)
  output.current = state.output
  const load = useCallback(async (id: string) => {
    const o = output.current.get(id)
    return { text: o ? o.lines.join('\n') + '\n' : '', truncated: !!o?.truncated }
  }, [])
  const running = state.tasks.filter((t) => t.status === 'running')
  const finished = state.tasks.filter((t) => t.status !== 'running')
  const reset = () => setState(fresh())
  const stop = (id: string) =>
    setState((s) => ({
      ...s,
      tasks: s.tasks.map((t) => (t.id === id && t.canStop && t.status === 'running' ? { ...t, status: 'stopped', canStop: false, endedAt: new Date().toISOString() } : t)),
    }))
  const simulate = () =>
    setState((s) => {
      const next = new Map(s.output)
      for (const t of s.tasks.filter((t) => t.status === 'running')) {
        const o = next.get(t.id)!
        next.set(t.id, { ...o, lines: [...o.lines, ...(o.next ?? [])], next: [] })
      }
      return { ...s, output: next }
    })
  return (
    <div data-testid="background-tasks-gallery">
      <div className="mb-3 flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
        <span>Sample data. Gemini is a compatibility example.</span>
        <div className="flex items-center gap-1">
          <Button size="sm" variant="ghost" onClick={simulate} disabled={!running.length}>
            <ArrowDown className="size-3.5" /> Simulate output
          </Button>
          <Button size="sm" variant="ghost" onClick={reset}>
            <RotateCcw className="size-3.5" /> Reset
          </Button>
        </div>
      </div>
      <div className="flex h-[min(740px,calc(100dvh-240px))] min-h-[530px] flex-col overflow-hidden rounded-xl border border-border md:h-[650px]">
        <BackgroundTasksView
          key={state.tasks[0]?.startedAt}
          running={running}
          finished={finished}
          load={load}
          onStop={stop}
          canSteer
          header={
            <header className="flex items-center gap-2 border-b border-border px-4 py-4">
              <SquareTerminal className="size-4 text-muted-foreground" />
              <h3 className="text-sm font-semibold">Background tasks</h3>
            </header>
          }
        />
      </div>
    </div>
  )
}

export function BackgroundTasksPreviewPage() {
  return (
    <div className="mx-auto w-full max-w-6xl pb-6">
      <div className="mb-2">
        <Link to="/gallery" className="inline-flex items-center gap-1 text-xs text-muted-foreground hover:text-foreground">
          <ArrowLeft className="size-3.5" /> Gallery
        </Link>
      </div>
      <div className="mb-4">
        <PageHeader title="Background tasks" description="Open a task to inspect its output, progress and result." />
      </div>
      <BackgroundTasksGallery />
    </div>
  )
}
