import { CircleQuestionMark, FolderGit2, GitMerge, GitPullRequest, GitPullRequestClosed, GitPullRequestDraft, type LucideIcon } from 'lucide-react'
import type { PullRequestState, SessionPullRequest, SessionRepository } from '@wire/hostWire'
import { cn } from '../lib'
import { GitHubIcon } from '../components/GitHubIcon'

export function RepositoryChip({ repo, full = false, compact = false }: { repo: SessionRepository; full?: boolean; compact?: boolean }) {
  const identity = repo.github ?? repo.root ?? ''
  const label = full ? identity : identity.split('/').filter(Boolean).at(-1) || identity
  const Icon = repo.github ? GitHubIcon : FolderGit2
  return (
    <span title={identity} className={cn('inline-flex min-w-0 max-w-full items-center gap-1 text-xs leading-4 text-muted-foreground',
      !compact && 'rounded-md border border-border px-1.5 py-px')}>
      <Icon className="size-3 shrink-0" />
      <span className="truncate" dir={full ? undefined : 'rtl'}><bdi>{label}</bdi></span>
    </span>
  )
}

const pullStates: Record<PullRequestState, { label: string; Icon: LucideIcon; color: string }> = {
  draft: { label: 'Draft', Icon: GitPullRequestDraft, color: 'bg-elevated text-muted-foreground' },
  open: { label: 'Open', Icon: GitPullRequest, color: 'bg-success/10 text-success-strong' },
  closed: { label: 'Closed', Icon: GitPullRequestClosed, color: 'bg-danger/10 text-danger-strong' },
  merged: { label: 'Merged', Icon: GitMerge, color: 'bg-plum/10 text-plum' },
  unknown: { label: 'Status unknown', Icon: CircleQuestionMark, color: 'text-muted-foreground' },
}

export function PullRequestChip({ pr, compact = false }: { pr: SessionPullRequest; compact?: boolean }) {
  const { label, Icon, color } = pullStates[pr.state] ?? pullStates.unknown
  const description = `${pr.repo}#${pr.number} · ${label}`
  return (
    <span role="img" aria-label={description} title={pr.title ? `${description} · ${pr.title}` : description}
      className={cn('inline-flex shrink-0 items-center gap-1 rounded-md text-xs leading-4', color,
        compact ? 'px-1' : 'border border-current/30 px-1.5 py-px')}>
      <Icon aria-hidden="true" className="size-3 shrink-0" />
      <span className="shrink-0">#{pr.number}</span>
    </span>
  )
}
