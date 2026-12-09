// A git step drawn as its own card: a commit, a push, a switch… one or two lines, with git's
// error line when it failed and its whole output a tap away.

import { useState, type ReactNode } from 'react'
import { Archive, ArrowDown, ArrowRight, ArrowUp, ChevronRight, GitBranch, GitCommitHorizontal, GitMerge, GitPullRequestArrow, Layers, LoaderCircle, Tag, TriangleAlert } from 'lucide-react'
import { cn } from '../lib'
import { LinkedText } from './links'
import type { ItemStatus } from '../outpost/sessions'
import type { IconComponent } from './toolIcons'
import type { GitActivity } from './gitActivity'

const ICON: Record<GitActivity['op'], IconComponent> = {
  commit: GitCommitHorizontal,
  push: ArrowUp,
  pull: ArrowDown,
  switch: GitBranch,
  merge: GitMerge,
  rebase: GitPullRequestArrow,
  stash: Archive,
  tag: Tag,
}

const Ref = ({ children }: { children: ReactNode }) => <span className="min-w-0 truncate font-mono text-[11.5px] text-foreground">{children}</span>
const Sha = ({ children }: { children: ReactNode }) => <span className="shrink-0 rounded-md bg-elevated px-1 font-mono text-[11px] text-muted-foreground">{children}</span>
const Pill = ({ children }: { children: ReactNode }) => <span className="shrink-0 rounded-md bg-info/15 px-1 text-[10px] font-semibold text-info">{children}</span>
const Dot = () => <span aria-hidden>·</span>

function Stat({ files, additions = 0, deletions = 0 }: { files: number; additions?: number; deletions?: number }) {
  return (
    <span className="shrink-0 font-mono text-[11px] tabular-nums">
      {files} {files === 1 ? 'file' : 'files'} <span className="text-success">+{additions}</span> <span className="text-danger">−{deletions}</span>
    </span>
  )
}

/** The first line's words after the label: the refs, or a commit's subject. */
function head(a: GitActivity): ReactNode {
  if (a.subject && (a.op === 'commit' || a.op === 'stash')) return <span className="min-w-0 truncate">{a.subject}</span>
  if (a.from && a.to)
    return (
      <>
        <Ref>{a.from}</Ref>
        {a.joiner === 'onto' ? <span className="shrink-0 text-muted-foreground">onto</span> : <ArrowRight aria-label="to" className="size-3 shrink-0 text-faint-foreground" />}
        <Ref>{a.to}</Ref>
      </>
    )
  if (a.joiner === 'onto' && a.to)
    return (
      <>
        <span className="shrink-0 text-muted-foreground">onto</span>
        <Ref>{a.to}</Ref>
      </>
    )
  const one = a.to ?? a.from
  return one ? <Ref>{one}</Ref> : null
}

/** The second line: where a commit went and how big it was, a range, conflicts, or the error. */
function meta(a: GitActivity, error: boolean): ReactNode[] {
  const parts: ReactNode[] = []
  if (a.conflicts?.length)
    return [
      <span key="c" className="min-w-0 truncate">
        <TriangleAlert className="-mt-0.5 mr-1 inline size-3 text-warning" />
        {a.conflicts.length} {a.conflicts.length === 1 ? 'file' : 'files'}: <span className="font-mono">{a.conflicts.map((c) => c.split('/').pop()).join(', ')}</span>
      </span>,
    ]
  if (error && a.error) return [<span key="e" className="min-w-0 truncate font-mono text-danger">{a.error}</span>]
  if (a.branch) parts.push(<span key="b" className="min-w-0 truncate font-mono">{a.branch}</span>)
  if (a.range) parts.push(<span key="r" className={cn('shrink-0 font-mono', a.tone === 'danger' && 'text-danger')}>{a.range}</span>)
  if (a.note) parts.push(<span key="n" className={cn('min-w-0 truncate', a.tone === 'danger' && 'text-danger')}>{a.note}</span>)
  if (a.files != null) parts.push(<Stat key="s" files={a.files} additions={a.additions} deletions={a.deletions} />)
  return parts.flatMap((p, i) => (i ? [<Dot key={'d' + i} />, p] : [p]))
}

function Card({ activity: a, status, command, output, truncated, cwd, onCommit }: { activity: GitActivity; status: ItemStatus; command: string; output: string; truncated: boolean; cwd?: string; onCommit?: (sha: string, subject?: string, cwd?: string) => void }) {
  const [open, setOpen] = useState(false)
  // A stash taken back out is drawn apart from one put away.
  const Icon = a.op === 'stash' && /pop|apply/.test(a.label) ? Layers : ICON[a.op]
  const tone = a.tone === 'danger' ? 'text-danger' : a.tone === 'warn' ? 'text-warning' : ''
  const words = head(a)
  // Git's error sits where the refs would, when there are none; else on the line below.
  const errorUp = !!a.error && !words && !a.conflicts?.length
  const below = meta(a, !errorUp)
  const opens = a.op === 'commit' && !!a.sha && !!onCommit && a.tone === 'ok' && !a.elsewhere
  // The command and all git printed (a link to open a pull request, a hook's warning) are a tap away.
  const discloses = status !== 'running'
  const printed = output.replace(/^Exit code \d+\n/, '')
  const Body = (
    <>
      <Icon className={cn('mt-0.5 size-3.5 shrink-0', tone || 'text-muted-foreground')} />
      <span className="min-w-0 flex-1">
        <span className="flex items-center gap-1.5">
          <span className={cn('shrink-0 text-xs font-semibold', tone || 'text-foreground')}>{a.label}</span>
          <span className="flex min-w-0 flex-1 items-center gap-1.5 text-xs">{errorUp ? <span className="min-w-0 truncate text-muted-foreground">{a.error}</span> : words}</span>
          {a.fresh && (a.op === 'push' || a.op === 'switch') && <Pill>New</Pill>}
          {a.sha && a.op !== 'stash' && <Sha>{a.sha.slice(0, 7)}</Sha>}
          {status === 'running' && <LoaderCircle className="size-3.5 shrink-0 animate-spin text-muted-foreground" aria-label="Running" />}
          {!opens && discloses && <ChevronRight className={cn('size-3 shrink-0 text-faint-foreground transition-transform', open && 'rotate-90')} />}
        </span>
        {below.length > 0 && <span className="mt-0.5 flex min-w-0 items-center gap-1.5 text-[11.5px] text-muted-foreground">{below}</span>}
      </span>
    </>
  )
  const box = cn(
    '-mx-1.5 my-0.5 flex w-[calc(100%+0.75rem)] items-start rounded-lg border text-left',
    a.tone === 'danger' ? 'border-danger/30 bg-danger/5' : a.tone === 'warn' ? 'border-warning/30 bg-warning/5' : 'border-border bg-elevated/40',
  )
  const press = 'flex min-w-0 flex-1 cursor-pointer items-start gap-2 rounded-lg px-2 py-1.5 text-left hover:bg-elevated/70'
  return (
    <div data-git={a.op} data-tone={a.tone}>
      {opens ? (
        // Two things to do with a commit: read what it changed, or what the command said.
        <div className={box}>
          <button type="button" className={press} onClick={() => onCommit(a.sha!, a.subject, cwd)} aria-label={`${a.label} ${a.sha!.slice(0, 7)}: ${a.subject ?? ''}`.trim()}>
            {Body}
          </button>
          <button type="button" aria-label="Command and output" aria-expanded={open} onClick={() => setOpen((o) => !o)} className="grid w-9 shrink-0 cursor-pointer place-items-center self-stretch rounded-r-lg border-l border-border/60 text-faint-foreground hover:bg-elevated/70">
            <ChevronRight className={cn('size-3 transition-transform', open && 'rotate-90')} />
          </button>
        </div>
      ) : discloses ? (
        <button type="button" className={cn(box, press, 'flex-none')} aria-expanded={open} onClick={() => setOpen((o) => !o)}>
          {Body}
        </button>
      ) : (
        <div className={cn(box, 'gap-2 px-2 py-1.5')}>{Body}</div>
      )}
      {discloses && open && (
        <>
          <pre className="mb-1.5 ml-[6px] mt-1 max-h-80 overflow-auto whitespace-pre-wrap break-words rounded-md bg-code px-2.5 py-2 font-mono text-[11.5px] leading-[1.5] text-code-foreground">
            <span className="select-none text-faint-foreground">$ </span>
            <LinkedText>{command}</LinkedText>
            {printed.trim() && <LinkedText>{'\n\n' + printed.replace(/\n$/, '')}</LinkedText>}
          </pre>
          {truncated && <p className="ml-[6px] text-xs text-muted-foreground">Only the end of the output is kept.</p>}
        </>
      )}
    </div>
  )
}

/** A command made of git steps: a card for each step that changed the repository. */
export function GitCards({ activities, status, command, output, truncated = false, cwd, onCommit }: { activities: GitActivity[]; status: ItemStatus; command: string; output: string; truncated?: boolean; cwd?: string; onCommit?: (sha: string, subject?: string, cwd?: string) => void }) {
  return (
    <div data-shape="command" data-status={status} className="max-w-3xl">
      {activities.map((a, i) => (
        <Card key={i} activity={a} status={status} command={command} output={output} truncated={truncated} cwd={cwd} onCommit={onCommit} />
      ))}
    </div>
  )
}
