import type { ReactNode } from 'react'
import { ArrowRight, ChevronDown, Folder, GitBranch, MonitorCheck, Pencil } from 'lucide-react'
import { GitHubIcon } from '../components/GitHubIcon'
import { Segmented, Segment } from '../ui/components/segmented'
import { cn } from '../lib'

interface WorkspaceProps {
  machine: ReactNode
  group?: ReactNode
  githubOffered: boolean
  github: boolean
  onSource: (source: 'folder' | 'github') => void
  expanded: boolean
  required: boolean
  onExpand: (open: boolean) => void
  location: string
  base?: string
  branch?: string
  onEditBranch: () => void
  children: ReactNode
}

/** One source at a time. Keep the pickers mounted so a remembered GitHub branch is
 * validated even when the prompt has focus. */
export function ComposerWorkspace({
  machine, group, githubOffered, github, onSource, expanded, required, onExpand,
  location, base, branch, onEditBranch, children,
}: WorkspaceProps) {
  return (
    <div className="shrink-0 text-[13px]">
      <div className="mx-4 grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 [&_select]:[field-sizing:content]">
        <div className={cn(
          'flex min-h-11 min-w-0 items-center justify-between gap-2 md:min-h-14 md:justify-start md:gap-4',
          githubOffered ? 'max-md:col-span-2' : 'col-span-2 max-md:border-b max-md:border-border',
        )}>
          <div className="flex min-w-0 items-center gap-1.5 max-md:[&_select]:h-11">
            <span className="text-muted-foreground">Machine</span>
            <MonitorCheck aria-hidden className="size-3.5 shrink-0 text-muted-foreground max-[360px]:hidden" />
            {machine}
          </div>
          {group && (
            <>
              <span className="h-4 w-px shrink-0 bg-border" />
              <div className="flex min-w-0 items-center gap-1.5 max-md:[&_button]:h-11 max-md:[&_select]:h-11">
                <span className="text-muted-foreground">Group</span>
                {group}
              </div>
            </>
          )}
        </div>
        {githubOffered && (
          <Segmented aria-label="Work in" className="justify-self-start max-md:mb-1">
            <Segment selected={!github} onClick={() => onSource('folder')}><Folder />Folder</Segment>
            <Segment selected={github} onClick={() => onSource('github')}><GitHubIcon />GitHub</Segment>
          </Segmented>
        )}
        <div className="col-span-2 row-start-2 h-px bg-border max-md:hidden" />
        <div className={cn(
          'flex min-h-11 min-w-0 items-center md:row-start-3',
          githubOffered && (expanded ? 'max-md:hidden' : 'max-md:col-span-2 max-md:row-start-3 max-md:border-t max-md:border-border'),
        )}>
          {expanded ? (
            <span className="font-medium">Workspace</span>
          ) : (
            <div className="flex min-w-0 flex-1 flex-col items-start font-mono text-xs max-md:py-1 md:flex-row md:items-center md:gap-4">
              <button type="button" onClick={() => onExpand(true)} title={location}
                className="flex min-h-8 min-w-0 max-w-full cursor-pointer items-center gap-2 text-left md:max-w-[50%]">
                {github ? <GitHubIcon className="size-3.5 shrink-0" /> : <Folder className="size-3.5 shrink-0 text-muted-foreground" />}
                <span className="truncate">{location}</span>
              </button>
              {(base || branch) && (
                <button type="button" onClick={branch ? onEditBranch : () => onExpand(true)}
                  aria-label={branch ? 'Edit new branch' : 'Worktree settings'}
                  className="flex min-h-8 min-w-0 max-w-full cursor-pointer items-center gap-1.5 md:border-l md:border-border md:pl-4">
                  <GitBranch className="size-3.5 shrink-0 text-muted-foreground" />
                  <span className={cn('truncate', branch && 'max-w-[45%] shrink-0')} title={base}>{base}</span>
                  {branch && <>
                    <ArrowRight className="size-3.5 shrink-0 text-muted-foreground" />
                    <span className="truncate font-medium" title={branch}>{branch}</span>
                    <Pencil className="size-3 shrink-0 text-muted-foreground" />
                  </>}
                </button>
              )}
            </div>
          )}
        </div>
        {!required && (
          <button type="button" aria-expanded={expanded} aria-controls="session-workspace"
            onClick={() => onExpand(!expanded)}
            className="col-start-2 row-start-2 flex h-11 min-w-11 cursor-pointer items-center justify-end justify-self-end gap-1 font-medium text-muted-foreground hover:text-foreground md:row-start-3 md:h-8">
            <span className={!expanded && !githubOffered ? 'max-[360px]:sr-only' : undefined}>
              {expanded ? 'Collapse' : 'Expand'}
            </span>
            <ChevronDown className={cn('size-3.5', expanded && 'rotate-180')} />
          </button>
        )}
      </div>
      <div id="session-workspace" hidden={!expanded}>
        <div className={cn(
          'grid min-w-0 border-t border-border md:grid-cols-2 [&>div]:min-w-0 [&>div]:border-b [&>div]:border-border max-md:[&>div]:min-h-11 md:[&>div:only-child]:col-span-2',
          github && 'md:[&>div:first-child]:col-span-2',
        )}>
          {children}
        </div>
      </div>
    </div>
  )
}

export function ComposerTools({ agent, model, subscription, usage, attach }: {
  agent: ReactNode
  model: ReactNode
  subscription: ReactNode
  usage: ReactNode
  attach: ReactNode
}) {
  return (
    <div className="flex shrink-0 flex-wrap items-center gap-x-2 px-2 pb-1 text-[13px] md:gap-x-4 md:px-3 md:pb-2 [&_select]:[field-sizing:content] max-md:[&_select]:h-11 max-md:[&_button]:h-11">
      <div className="flex w-full min-w-0 items-center gap-2 md:contents">
        <div className="flex min-w-0 items-center md:max-w-[24%]">{agent}</div>
        <div className="flex min-w-0 items-center border-l border-border pl-1 md:max-w-[25%] md:pl-3">{model}</div>
        <div className="ml-auto shrink-0 md:order-last">{attach}</div>
      </div>
      {subscription && (
        <div className="flex min-w-0 max-w-full items-center gap-1 md:max-w-[32%] md:border-l md:border-border md:pl-4">
          <span className="text-muted-foreground max-[360px]:sr-only">Subscription</span>
          {subscription}
        </div>
      )}
      <div className="flex min-w-0 items-center max-md:py-1">{usage}</div>
    </div>
  )
}
