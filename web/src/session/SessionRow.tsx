import type { ReactNode } from 'react'
import { RepositoryChip, PullRequestChip } from './RepositoryChip'
import { Cell, ListRow, Primary } from '../components/ListCard'
import { SessionIcon } from '../components/HarnessIcon'
import { StatusPill, type Tone } from '../components/StatusPill'
import { absoluteTime, cn, relativeTime } from '../lib'
import { needsYou, type Session } from '../outpost/sessions'
import { setupLabels } from './WorktreePreparation'
import { SESSION_STATUS } from '../pages/SessionPage'

export const TEXT_TONE: Record<Tone, string> = {
  success: 'text-success',
  warning: 'text-warning',
  danger: 'text-danger',
  info: 'text-info',
  accent: 'text-accent',
  muted: 'text-muted-foreground',
}

export const short = (ago: string) =>
  ago
    .replace(' ago', '')
    .replace(/ seconds?/, 's')
    .replace(/ minutes?/, 'm')
    .replace(/ hours?/, 'h')
    .replace(/ days?/, 'd')
    .replace(/ months?/, 'mo')
    .replace(/ years?/, 'y')

const ASKS: Record<string, string> = { question: 'Question', elicitation: 'Question', plan: 'Plan to review' }

/** What the agent is doing, in a word or two: busy, at rest, or held up and on what. */
export function sessionState(s: Session, stale = false, unread = false): { tone: Tone; label: string; live: boolean } {
  if (s.archivedAt) return { tone: 'muted', label: 'Complete', live: false }
  const p = s.preparation
  if (p) {
    const pct = p.total && !['failed', 'cancelled', 'cancelling'].includes(p.phase) ? ' ' + Math.floor(100 * (p.done ?? 0) / p.total) + '%' : ''
    return { label: setupLabels[p.phase] + pct, tone: stale ? 'muted' : p.phase === 'failed' ? 'danger' : p.phase === 'cancelled' ? 'muted' : 'info', live: !stale && s.status === 'starting' }
  }
  if (needsYou(s) && s.status !== 'running' && s.status !== 'starting') return { tone: 'warning', label: ASKS[s.pendingRequest?.kind ?? ''] ?? 'Approval', live: false }
  switch (s.status) {
    case 'running':
    case 'starting':
      // Not while its machine is reconnecting: what it is doing now is not known.
      return { ...SESSION_STATUS[s.status], live: !stale }
    case 'failed':
      return { tone: 'danger', label: s.lastError?.class === 'usage_limit' ? 'Usage limit' : 'Failed', live: false }
    default:
      if (unread && s.status === 'idle') return { tone: 'info', label: 'Unread', live: false }
      return { tone: 'muted', label: SESSION_STATUS[s.status]?.label ?? s.status, live: false }
  }
}

/**
 * One session in a list. On a phone it is a single compact line, the way a messages list
 * reads; from a tablet up it is a table row. `machine` is left out where the list is already
 * one machine's.
 */
export function SessionRow({
  cols,
  session: s,
  title,
  machine,
  folder,
  stale,
  unread = false,
  onOpen,
  lead,
  marks,
  action,
}: {
  cols?: string
  session: Session
  title: string
  machine?: string
  folder: string
  stale?: boolean
  /** Idle worker with unseen output: shows the unread spot beside the title and keeps the mark crisp. */
  unread?: boolean
  onOpen: () => void
  /** A small icon before the title, such as a flag. */
  lead?: ReactNode
  /** Small icons after the title, such as pinned or a reminder. */
  marks?: ReactNode
  /** Replaces the complete/reopen button at the end of the row, such as with a menu. */
  action?: ReactNode
}) {
  const st = sessionState(s, stale, unread)
  const attention = st.tone === 'warning' || st.tone === 'danger' ? st.tone : undefined
  // On a phone the group heading and the animated icon already say Working/Starting/Idle/
  // Complete; the word earns its space only for setup progress, a hold-up, unread or a failure.
  const said = !!s.preparation || (!st.live && st.tone !== 'muted')
  const machineName = stale ? 'Reconnecting…' : machine
  const repo = s.repositories?.[0]
  const latestPR = s.pullRequests?.at(-1)
  const chips = (compact = false) => (
    <>
      {repo && <RepositoryChip repo={repo} compact={compact} />}
      {latestPR && <PullRequestChip pr={latestPR} compact={compact} />}
    </>
  )
  const branch = s.preparation?.branch
  const location = branch || (folder === '~' ? '' : folder.split('/.claude/worktrees/')[0].split('/').filter(Boolean).at(-1))
  const reportedAt = s.preparation?.reportedAt ?? s.updatedAt
  const ago = relativeTime(reportedAt)
  const quiet = s.status === 'idle' && !unread
  const tasks = s.archivedAt ? 0 : (s.backgroundTasks?.length ?? 0)
  const unreadSpot = unread ? <span aria-label="Unread" data-unread-spot className="size-1.5 shrink-0 rounded-full bg-info" /> : null
  return (
    <>
      <div className={cn('group flex items-center hover:bg-elevated focus-within:bg-elevated', cols && 'md:hidden')}>
        <button type="button" onClick={onOpen} className="session-summary min-w-0 flex-1 cursor-pointer text-left focus-visible:-outline-offset-2" data-show-status={said}>
          <SessionIcon session={s} size="inline" dim={quiet} working={st.live} count={tasks} attention={attention} className="[grid-area:mark] @min-[700px]/activity:size-9" />
          {lead || marks || unreadSpot ? (
            <span className="flex min-w-0 items-center gap-1.5 [grid-area:title]">
              {unreadSpot}
              {lead}
              <span className={cn('truncate text-sm leading-5', unread ? 'font-semibold text-foreground' : 'font-medium')} title={title}>{title}</span>
              {marks}
            </span>
          ) : <span className="truncate text-sm font-medium leading-5 [grid-area:title]" title={title}>{title}</span>}
          <span className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground [grid-area:meta] @min-[700px]/activity:flex-wrap">
            {machineName && <span className={cn('truncate', (repo || latestPR || location) && 'max-w-[46%] @min-[700px]/activity:max-w-full')} title={machineName}>{machineName}</span>}
            {machineName && (repo || latestPR || location) && <span aria-hidden="true">·</span>}
            {branch && <span className="truncate" title={branch}>{branch}</span>}
            {repo || latestPR ? <>
              <span className="contents @min-[700px]/activity:hidden">{chips(true)}</span>
              <span className="hidden @min-[700px]/activity:contents">
                {s.repositories?.map(repo => <RepositoryChip key={repo.github ?? repo.root} repo={repo} />)}
                {s.pullRequests?.map(pr => <PullRequestChip key={pr.repo + '#' + pr.number} pr={pr} />)}
              </span>
            </> : !branch && location && <span className="truncate" title={folder}>{location}</span>}
          </span>
          <span data-state={s.status} className={cn('session-summary-status text-xs', !said && 'sr-only @min-[700px]/activity:not-sr-only')}>
            <StatusPill tone={st.tone} className={cn('whitespace-normal', st.tone === 'muted' && 'font-medium', st.tone === 'accent' && 'text-foreground', st.live && '[&>svg]:animate-pulse')}>{st.label}</StatusPill>
          </span>
          <span className="whitespace-nowrap font-mono text-[11px] text-faint-foreground [grid-area:time] @min-[700px]/activity:text-xs @min-[700px]/activity:text-muted-foreground" title={absoluteTime(reportedAt)}>
            {stale && <span className="block">Last report </span>}
            <span className="@min-[700px]/activity:hidden">{short(ago)}</span>
            <span className="hidden @min-[700px]/activity:inline">{ago}</span>
          </span>
        </button>
        {action || (!cols && <span aria-hidden="true" className="w-11 shrink-0" />)}
      </div>
      {cols && <div className="hidden md:block">
        <ListRow cols={cols} onClick={onOpen}>
          <div className="flex min-w-0 items-center gap-3">
            <SessionIcon session={s} dim={quiet} working={st.live} count={tasks} attention={attention} className="bg-transparent" />
            <Primary title={title} subtitle={branch || s.git?.branch || undefined} />
          </div>
          <Cell label="Where">
            {repo || latestPR ? <span className="flex flex-wrap gap-1">{chips()}</span> : (
              <span className="block truncate text-xs text-muted-foreground" title={folder}>{location || '—'}</span>
            )}
          </Cell>
          <Cell label="Status">
            <StatusPill tone={st.tone} className={cn(st.tone === 'muted' && 'font-medium', st.live && '[&>svg]:animate-pulse')}>
              {st.label}
            </StatusPill>
          </Cell>
          <Cell label="Last active">
            <span className="font-mono text-xs text-muted-foreground" title={absoluteTime(reportedAt)}>{ago}</span>
          </Cell>
        </ListRow>
      </div>}
    </>
  )
}
