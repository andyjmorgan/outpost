import { FolderGit2, GitMerge, GitPullRequest } from 'lucide-react'
import type { SessionPullRequest, SessionRepository } from '@wire/hostWire'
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

const pullStates: Record<string, [string, string]> = {
  draft: ['Draft', 'text-muted-foreground'],
  open: ['Open', 'text-success'],
  closed: ['Closed', 'text-danger'],
  merged: ['Merged', 'text-plum'],
}

export function PullRequestChip({ pr, showRepo = false }: { pr: SessionPullRequest; showRepo?: boolean }) {
  const [state, color] = pullStates[pr.state] ?? ['Unknown', 'text-muted-foreground']
  const Icon = pr.state === 'merged' ? GitMerge : GitPullRequest
  return (
    <span title={`${pr.repo}#${pr.number} · ${pr.title || state}`} className={cn('inline-flex min-w-0 max-w-full items-center gap-1 rounded border border-border px-1.5 py-px text-xs leading-4', color)}>
      <Icon className="size-3 shrink-0" />
      {showRepo && <span className="truncate">{pr.repo}</span>}
      <span className="shrink-0">#{pr.number} {state}</span>
    </span>
  )
}
