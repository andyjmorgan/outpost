import type { ReactNode } from 'react'
import { RepositoryChip, PullRequestChip } from './RepositoryChip'
import { StatusPill } from '../components/StatusPill'
import { SessionIcon } from '../components/HarnessIcon'
import { absoluteTime, cn, relativeTime } from '../lib'
import type { Session } from '../outpost/sessions'
import { sessionState, short } from './SessionRow'
import { FlagMark } from './SessionRowMenu'

/**
 * One session as a card, for Activity's Cards view: its agent's mark and title, its state and when it last moved,
 * and where it runs (machine, first repository, latest pull request, with a count of the rest).
 * A design-system exception to "rows, not cards", for this view only.
 */
export function SessionCard({ session: s, title, machine, stale, unread = false, onOpen, flagged = false, marks, action }: {
  /** Taken so a card and a row take the same props; a card does not show it. */
  folder?: string
  session: Session
  title: string
  machine?: string
  stale?: boolean
  unread?: boolean
  onOpen: () => void
  /** Flagged on this device: the flag sits on the right, beside the menu. */
  flagged?: boolean
  /** Small icons after the title, such as pinned or a reminder. */
  marks?: ReactNode
  /** The ⋯ menu. */
  action?: ReactNode
}) {
  const st = sessionState(s, stale, unread)
  // As on a row: a ! on the mark for a hold-up or a failure, and a count of background tasks.
  const attention = st.tone === 'warning' || st.tone === 'danger' ? st.tone : undefined
  const tasks = s.archivedAt ? 0 : (s.backgroundTasks?.length ?? 0)
  const machineName = stale ? 'Reconnecting…' : machine
  const repos = s.repositories ?? []
  const prs = s.pullRequests ?? []
  const latestPR = prs.at(-1)
  const reportedAt = s.preparation?.reportedAt ?? s.updatedAt
  const more = (n: number, what: string) => n > 0 && (
    <span className="shrink-0 font-mono text-[11px] text-faint-foreground" title={`${n} more ${what}`}>+{n}</span>
  )
  return (
    <div data-session-card className="group relative flex h-28 min-w-0 flex-col gap-1.5 rounded-xl border border-border bg-card py-3 pl-3.5 pr-2 hover:bg-elevated focus-within:bg-elevated">
      {/* The whole card opens the session. What is drawn over it lets the pointer through, but for the menu. */}
      <button type="button" onClick={onOpen} aria-label={title} className="absolute inset-0 cursor-pointer rounded-xl focus-visible:-outline-offset-2" />
      <div className="pointer-events-none flex min-w-0 items-center gap-1.5">
        {/* The agent's mark, as on a row: working dots under it, a ! or a task count on its corner. */}
        <SessionIcon session={s} size="inline" dim={s.status === 'idle' && !unread} working={st.live} count={tasks} attention={attention} />
        {unread && <span aria-label="Unread" data-unread-spot className="size-1.5 shrink-0 rounded-full bg-info" />}
        <span className={cn('truncate text-sm leading-5', unread ? 'font-semibold text-foreground' : 'font-medium')} title={title}>{title}</span>
        {marks}
        <span className="ml-auto" />
        {flagged && <FlagMark />}
        <span className="pointer-events-auto relative flex shrink-0 [&_.list-row-action]:size-7">{action}</span>
      </div>
      <div className="pointer-events-none flex items-center gap-2 pr-1.5 text-xs">
        <StatusPill tone={st.tone} className={cn(st.tone === 'muted' && 'font-medium', st.tone === 'accent' && 'text-foreground', st.live && '[&>svg]:animate-pulse')}>{st.label}</StatusPill>
        <span className="ml-auto whitespace-nowrap font-mono text-muted-foreground" title={absoluteTime(reportedAt)}>{short(relativeTime(reportedAt))}</span>
      </div>
      <div className="pointer-events-none mt-auto flex min-w-0 items-center gap-1.5 overflow-hidden whitespace-nowrap text-xs text-muted-foreground">
        {machineName && <span className="min-w-0 shrink truncate" title={machineName}>{machineName}</span>}
        {machineName && (repos.length > 0 || latestPR) && <span aria-hidden="true">·</span>}
        {repos[0] && <span className="flex min-w-0 shrink items-center"><RepositoryChip repo={repos[0]} compact /></span>}
        {more(repos.length - 1, repos.length === 2 ? 'repository' : 'repositories')}
        {latestPR && <PullRequestChip pr={latestPR} compact />}
        {more(prs.length - 1, prs.length === 2 ? 'pull request' : 'pull requests')}
      </div>
    </div>
  )
}

/** Cards side by side, as many as fit at 280px or more. */
export function SessionCards({ children }: { children: ReactNode }) {
  return <div data-session-cards className="grid grid-cols-[repeat(auto-fill,minmax(280px,1fr))] gap-3 pb-2">{children}</div>
}
