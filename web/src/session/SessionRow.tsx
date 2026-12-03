import { RepositoryChip, PullRequestChip } from './RepositoryChip'
import { CircleCheck, RotateCcw } from 'lucide-react'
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

const short = (ago: string) =>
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
export function sessionState(s: Session, stale = false): { tone: Tone; label: string; live: boolean } {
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
      return { ...SESSION_STATUS[s.status], live: true }
    case 'failed':
      return { tone: 'danger', label: s.lastError?.class === 'usage_limit' ? 'Usage limit' : 'Failed', live: false }
    default:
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
  onOpen,
  onArchive,
}: {
  cols: string
  session: Session
  title: string
  machine?: string
  folder: string
  stale?: boolean
  onOpen: () => void
  /** Marks the session complete, or reopens a completed one. Left out, the row has no such button. */
  onArchive?: () => void
}) {
  const st = sessionState(s, stale)
  // On a phone the group heading and the animated icon already say Working/Starting/Idle/
  // Complete; the word earns its space only for setup progress, a hold-up or a failure.
  const said = !!s.preparation || (!st.live && st.tone !== 'muted')
  const machineName = stale ? 'Reconnecting…' : machine
  const repo = s.repositories?.[0]
  const latestPR = s.pullRequests?.at(-1)
  const firstSlug = repo?.github?.toLowerCase()
  const otherRepo = latestPR?.repo.toLowerCase() !== firstSlug ? latestPR?.repo : undefined
  const otherName = otherRepo?.split('/').at(-1)
  // Two owners can have repositories with the same name.
  const compactRepoLabel = otherName?.toLowerCase() === firstSlug?.split('/').at(-1) ? otherRepo : otherName
  const chips = (compact = false) => (
    <>
      {repo && <RepositoryChip repo={repo} compact={compact} className={compact && otherRepo ? 'max-w-1/4 shrink-0' : undefined} />}
      {latestPR && <PullRequestChip pr={latestPR} compact={compact} repoLabel={compact ? compactRepoLabel : otherRepo} />}
    </>
  )
  const location = s.preparation?.branch || (folder === '~' ? '' : folder.split('/.claude/worktrees/')[0].split('/').filter(Boolean).at(-1))
  const detail = [machineName, s.preparation?.branch].filter(Boolean).join(' · ')
  const quiet = s.status === 'idle'
  const tasks = s.archivedAt ? 0 : (s.backgroundTasks?.length ?? 0)
  const archive = !s.agent && onArchive && !stale && !(s.preparation && s.status === 'starting') && (
    <button
      type="button"
      aria-label={s.archivedAt ? 'Reopen' : 'Mark complete'}
      title={s.archivedAt ? 'Reopen' : 'Mark complete'}
      onClick={(e) => {
        e.stopPropagation()
        onArchive()
      }}
      className="mr-2 grid size-8 shrink-0 cursor-pointer place-items-center rounded-md text-faint-foreground hover:bg-elevated hover:text-foreground"
    >
      {s.archivedAt ? <RotateCcw className="size-3.5" /> : <CircleCheck className="size-3.5" />}
    </button>
  )
  return (
    <>
      <div className="flex items-center md:hidden">
        <button type="button" onClick={onOpen} className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 py-2.5 pl-3 pr-1 text-left active:bg-elevated">
          <SessionIcon session={s} size="inline" dim={quiet} working={st.live} count={tasks} />
          <span className="min-w-0 flex-1">
            <span className="flex items-center justify-between gap-2">
              <span className="truncate text-sm font-semibold leading-5">{title}</span>
              {said ? (
                <span data-state={s.status} className={cn('inline-flex shrink-0 items-center gap-1.5 text-xs', st.tone === 'muted' ? 'font-medium' : 'font-semibold', TEXT_TONE[st.tone])}>
                  <span className={cn('size-1.5 rounded-full bg-current', st.live && 'animate-pulse')} />
                  {st.label}
                </span>
              ) : (
                <span data-state={s.status} className="sr-only">{st.label}</span>
              )}
            </span>
            <span className="flex items-center justify-between gap-2">
              <span className="flex min-w-0 items-center gap-1.5 text-xs leading-4 text-muted-foreground">
                {machineName && <span className={cn('truncate', (repo || latestPR) && 'max-w-[42%] shrink-0', otherRepo && 'max-w-1/3')}>{machineName}</span>}
                {machineName && (repo || latestPR || location) && <span aria-hidden="true">·</span>}
                {repo || latestPR ? chips(true) : <span className="truncate">{location}</span>}
              </span>
              <span className="shrink-0 font-mono text-[11px] text-faint-foreground">{stale && 'Last report '}{short(relativeTime(s.preparation?.reportedAt ?? s.updatedAt))}</span>
            </span>
          </span>
        </button>
        {archive}
      </div>
      <div className="hidden md:block">
        <ListRow cols={cols} onClick={onOpen}>
          <div className="flex min-w-0 items-center gap-3">
            <SessionIcon session={s} dim={quiet} working={st.live} count={tasks} className="bg-transparent" />
            <Primary title={title} subtitle={s.preparation ? detail : machine ?? (s.git?.branch || undefined)} />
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
            <span className="flex items-center justify-between gap-2">
              <span className="font-mono text-xs text-muted-foreground" title={absoluteTime(s.updatedAt)}>
                {stale && 'Last report '}{relativeTime(s.preparation?.reportedAt ?? s.updatedAt)}
              </span>
              {archive}
            </span>
          </Cell>
        </ListRow>
      </div>
    </>
  )
}
