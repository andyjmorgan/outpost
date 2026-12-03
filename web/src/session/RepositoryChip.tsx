import { CircleQuestionMark, FolderGit2, GitMerge, GitPullRequest, GitPullRequestClosed, GitPullRequestDraft, type LucideIcon } from 'lucide-react'
import type { PullRequestState, SessionPullRequest, SessionRepository } from '@wire/hostWire'
import { cn } from '../lib'
import { GitHubIcon } from '../components/GitHubIcon'

export function RepositoryChip({ repo, full = false }: { repo: SessionRepository; full?: boolean }) {
  const identity = repo.github ?? repo.root ?? ''
  const label = full ? identity : identity.split('/').filter(Boolean).at(-1) || identity
  const Icon = repo.github ? GitHubIcon : FolderGit2
  return (
    <span title={identity} className="inline-flex min-w-0 max-w-full items-center gap-1 rounded border border-border px-1.5 py-px text-xs leading-4 text-muted-foreground">
      <Icon className="size-3 shrink-0" />
      <span className="truncate">{label}</span>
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

export function PullRequestChip({ pr, showRepo = false }: { pr: SessionPullRequest; showRepo?: boolean }) {
  const { label, Icon, color } = pullStates[pr.state] ?? pullStates.unknown
  const description = `${pr.repo}#${pr.number} · ${label}`
  return (
    <span role="img" aria-label={description} title={pr.title ? `${description} · ${pr.title}` : description}
      className={cn('inline-flex min-w-0 max-w-full items-center gap-1 rounded border border-current/30 px-1.5 py-px text-xs leading-4', color)}>
      <Icon aria-hidden="true" className="size-3 shrink-0" />
      {showRepo && <span className="truncate">{pr.repo}</span>}
      <span className="shrink-0">#{pr.number}</span>
    </span>
  )
}
