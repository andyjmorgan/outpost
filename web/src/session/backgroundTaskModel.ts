import type { BackgroundTask, Harness, Item } from '../outpost/sessions'

// One background command as the task panel shows it, whichever harness ran it. Only what the
// machine reported is filled in: no exit code, end time or folder is ever guessed.

export type TaskStatus = 'running' | 'completed' | 'failed' | 'stopped' | 'unknown'

export type TaskView = {
  id: string
  title: string
  /** Gemini appears only in the gallery's compatibility example: there is no Gemini adapter. */
  harness: Harness | 'gemini'
  status: TaskStatus
  command?: string
  cwd?: string
  startedAt?: string
  endedAt?: string
  exitCode?: number
  canStop: boolean
  /** Why it can't be stopped alone, when that is known. */
  stopNote?: string
  itemId?: string
  /** The latest line, for hosts that keep no output. */
  latest?: string
}

export type TaskOutput = { text: string; truncated: boolean }

const STATUSES: readonly string[] = ['running', 'completed', 'failed', 'stopped', 'unknown']

/**
 * A status as the panel knows it. Older hosts send none (they list only running tasks); one
 * the client doesn't know, from a newer host, claims nothing it can't back: outcome unknown.
 */
export function taskStatus(status: string | null | undefined): TaskStatus {
  if (status == null || status === '') return 'running'
  return STATUSES.includes(status) ? (status as TaskStatus) : 'unknown'
}

export function taskView(task: BackgroundTask, harness: Harness): TaskView {
  return {
    id: task.id,
    title: task.title || task.command || 'Background task',
    harness,
    status: taskStatus(task.status),
    command: task.command || undefined,
    cwd: task.cwd || undefined,
    startedAt: task.startedAt,
    endedAt: task.endedAt,
    exitCode: typeof task.exitCode === 'number' ? task.exitCode : undefined,
    // Older hosts offered a stop for every task.
    canStop: task.canStop ?? true,
    itemId: task.itemId,
    latest: task.output || undefined,
  }
}

/**
 * A task an older host stopped listing, which says nothing of how it ended: its card's result
 * when the card has one, and otherwise unknown. Leaving the list is not success.
 */
export function endedOnOlderHost(task: BackgroundTask, harness: Harness, card?: Item): TaskView {
  const status: TaskStatus =
    card?.status === 'failed' ? 'failed' : card?.status === 'completed' ? 'completed' : card?.status === 'interrupted' ? 'stopped' : 'unknown'
  const code = card?.body?.exitCode
  return {
    ...taskView(task, harness),
    status,
    canStop: false,
    exitCode: status !== 'unknown' && typeof code === 'number' ? code : undefined,
    endedAt: status !== 'unknown' && card?.endedAt ? card.endedAt : undefined,
  }
}

// Colours, cursor moves and window titles: what a terminal acts on and a log can't show.
// eslint-disable-next-line no-control-regex
const ESCAPES = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?|\x1b[@-Z\\-_]/g
// eslint-disable-next-line no-control-regex
const CONTROL = /[\x00-\x08\x0b-\x1f\x7f]/g

/** Output as a terminal would have left it: escapes dropped, a line redrawn shown as it ended. */
export function outputLines(text: string): string[] {
  if (!text) return []
  const lines = text.replace(ESCAPES, '').split('\n')
  if (lines.at(-1) === '') lines.pop()
  return lines.map((line) => {
    const body = line.endsWith('\r') ? line.slice(0, -1) : line
    return body.slice(body.lastIndexOf('\r') + 1).replace(CONTROL, '')
  })
}

export function clock(ms: number): string {
  const s = Math.max(0, Math.round(ms / 1000))
  if (s < 60) return `${s}s`
  const m = Math.floor(s / 60)
  return m < 60 ? `${m}m ${String(s % 60).padStart(2, '0')}s` : `${Math.floor(m / 60)}h ${String(m % 60).padStart(2, '0')}m`
}

/** How long it has run, or ran: nothing when its start or (once it is over) its end is not known. */
export function elapsed(task: TaskView, now: number): string | undefined {
  const start = Date.parse(task.startedAt ?? '')
  const end = task.status === 'running' ? now : Date.parse(task.endedAt ?? '')
  return Number.isFinite(start) && Number.isFinite(end) ? clock(end - start) : undefined
}

/**
 * How long until a task's output is asked for again: every two seconds while it runs, every
 * five once it has ended (a harness can say a command ended before the last of its output is
 * in), and never while its details can't be seen.
 */
export function outputPollDelay(status: TaskStatus, seen: boolean): number | undefined {
  if (!seen) return undefined
  return status === 'running' ? 2000 : 5000
}
