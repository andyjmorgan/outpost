import { useEffect, useRef, useState, type ReactNode } from 'react'
import * as DialogPrimitive from '@radix-ui/react-dialog'
import { ChevronRight, X } from 'lucide-react'
import { Button } from '../ui/components/button'
import type { HostConnection } from '../outpost/connection'
import { cn } from '../lib'
import { Diff } from './controls'
import { FileView } from './FileView'
import { commitChanges, commitFileDiff, fileDiff, readWorkingFile, type ChangedFile, type CommitChanges, type GitState } from './git'

const MARK: Record<string, { letter: string; tone: string; word: string }> = {
  added: { letter: 'A', tone: 'text-success', word: 'Added' },
  untracked: { letter: 'U', tone: 'text-success', word: 'New, not yet tracked' },
  deleted: { letter: 'D', tone: 'text-danger', word: 'Deleted' },
  renamed: { letter: 'R', tone: 'text-info', word: 'Renamed' },
  modified: { letter: 'M', tone: 'text-warning', word: 'Modified' },
}

type FileText = { text?: string; note?: string }

/** Reads `load` while the row is open and in sight, again whenever `version` changes; null until it answers. */
function useRead<T>(load: (() => Promise<T>) | undefined, on: boolean, version: unknown, fail: (e: Error) => T): T | null {
  const [value, setValue] = useState<T | null>(null)
  const loader = useRef(load)
  loader.current = load
  const failer = useRef(fail)
  failer.current = fail
  useEffect(() => {
    if (!on || !loader.current) return
    let live = true
    loader.current().then(
      (v) => live && setValue(() => v),
      (e: Error) => live && setValue(() => failer.current(e)),
    )
    return () => {
      live = false
    }
  }, [on, version])
  return value
}

function FileRow({ file, load, readFile, version, shown = true }: { file: ChangedFile; load: () => Promise<string>; readFile?: () => Promise<FileText>; version: unknown; shown?: boolean }) {
  const [open, setOpen] = useState(false)
  // A file git does not track yet has no diff to show: it opens on what it holds.
  const [chosen, setView] = useState<'changes' | 'file'>(readFile && file.kind === 'untracked' ? 'file' : 'changes')
  // A file that is gone (deleted since it was opened) has only its changes to show.
  const view = readFile ? chosen : 'changes'
  // Out of sight (another tab, a folded pane) nothing is read; it is read again on coming back,
  // and whenever the folder is read again. What is shown stays until the new read arrives.
  const diff = useRead(load, open && shown && view === 'changes', version, (e) => e.message)
  const content = useRead(readFile, open && shown && view === 'file', version, (e): FileText => ({ note: e.message }))
  const mark = MARK[file.kind] ?? MARK.modified
  const dir = file.path.includes('/') ? file.path.slice(0, file.path.lastIndexOf('/') + 1) : ''
  return (
    <li>
      <div className="flex items-center hover:bg-elevated/70">
        <button type="button" aria-expanded={open} onClick={() => setOpen((o) => !o)} className="flex min-w-0 flex-1 cursor-pointer items-center gap-2 py-1.5 pl-4 pr-2 text-left">
          <ChevronRight className={cn('size-3 shrink-0 text-faint-foreground transition-transform', open && 'rotate-90')} />
          <span className={cn('w-3 shrink-0 text-center font-mono text-[11px] font-semibold', mark.tone)} title={mark.word}>
            {mark.letter}
          </span>
          <span className="min-w-0 flex-1 truncate font-mono text-xs [direction:rtl] [text-align:left]">
            <bdi>
              <span className="text-faint-foreground">{dir}</span>
              {file.path.slice(dir.length)}
            </bdi>
          </span>
          {(file.additions > 0 || file.deletions > 0) && (
            <span className="shrink-0 font-mono text-[11px]">
              <span className="text-success">+{file.additions}</span> <span className="text-danger">−{file.deletions}</span>
            </span>
          )}
        </button>
        {open && readFile && (
          <div role="group" aria-label="Show" className="mr-4 flex shrink-0 rounded-md border border-border bg-elevated/40 p-0.5 text-[11px]">
            {(['changes', 'file'] as const).map((v) => (
              <button
                key={v}
                type="button"
                aria-pressed={view === v}
                onClick={() => setView(v)}
                className={cn('cursor-pointer rounded px-2 py-0.5 font-medium', view === v ? 'bg-elevated text-foreground shadow-sm' : 'text-muted-foreground hover:text-foreground')}
              >
                {v === 'changes' ? 'Changes' : 'File'}
              </button>
            ))}
          </div>
        )}
      </div>
      {open && (
        <div className="px-4 pb-2">
          {view === 'file' ? (
            content === null ? (
              <p className="text-xs text-muted-foreground">Reading…</p>
            ) : (
              <>
                {content.text !== undefined && <FileView path={file.path} text={content.text} className="max-h-[60vh] overflow-hidden rounded-md border border-border" />}
                {content.note && <p className="mt-1 text-xs text-faint-foreground">{content.note}</p>}
              </>
            )
          ) : diff === null ? (
            <p className="text-xs text-muted-foreground">Reading…</p>
          ) : diff.trim() ? (
            <Diff text={diff.replace(/\n$/, '')} className="max-h-[60vh]" />
          ) : (
            <p className="text-xs text-faint-foreground">{file.kind === 'untracked' ? 'Git does not track this file yet, so it has no changes to show. Its contents are under File.' : 'Nothing to show as text (a new, empty or binary file).'}</p>
          )}
        </div>
      )}
    </li>
  )
}

/** The changed files, each opening to its diff: in the panel on a phone, in the side pane on a desktop. */
export function ChangesList({ conn, cwd, git, shown, onShown }: { conn: HostConnection; cwd: string; git: GitState; shown?: boolean; onShown?: () => void }) {
  // Kept mounted in the side pane: each time it comes into view, the folder is read again.
  const seen = useRef(onShown)
  seen.current = onShown
  useEffect(() => {
    if (shown) seen.current?.()
  }, [shown])
  if (git.files.length === 0) return <p className="px-4 py-8 text-center text-sm text-muted-foreground">Nothing has changed since the last commit.</p>
  return (
    <ul className="min-h-0 flex-1 divide-y divide-border overflow-y-auto pb-[env(safe-area-inset-bottom)]">
      {git.files.map((f) => (
        <FileRow
          key={f.path}
          file={f}
          load={() => fileDiff(conn, cwd, f.path)}
          // A deleted file is not there to read; the others are read as they are now.
          readFile={git.root && f.kind !== 'deleted' ? () => readWorkingFile(conn, git.root!, f.path) : undefined}
          version={git}
          shown={shown}
        />
      ))}
    </ul>
  )
}

const Size = ({ files, additions, deletions }: { files: number; additions: number; deletions: number }) => (
  <span className="ml-2 font-mono text-[11px] font-normal text-muted-foreground">
    {files} {files === 1 ? 'file' : 'files'}
    {(additions > 0 || deletions > 0) && (
      <>
        {' '}
        <span className="text-success">+{additions}</span> <span className="text-danger">−{deletions}</span>
      </>
    )}
  </span>
)

function Panel({ title, sub, onClose, children }: { title: ReactNode; sub?: ReactNode; onClose: () => void; children: ReactNode }) {
  return (
    <DialogPrimitive.Root open onOpenChange={(open) => !open && onClose()}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-[60] bg-black/60 data-[state=open]:animate-[overlay-in_150ms_ease-out]" />
        <DialogPrimitive.Content
          aria-describedby={undefined}
          onOpenAutoFocus={(e) => e.preventDefault()}
          className="fixed inset-0 z-[60] flex flex-col bg-card shadow-2xl outline-none sm:left-auto sm:w-full sm:max-w-2xl sm:border-l sm:border-border data-[state=open]:animate-[panel-in_200ms_ease-out]"
        >
          <div className="flex items-center justify-between gap-3 border-b border-border py-2 pl-4 pr-2">
            <div className="min-w-0">
              <DialogPrimitive.Title className="truncate text-sm font-semibold">{title}</DialogPrimitive.Title>
              {sub && <p className="truncate text-xs text-muted-foreground">{sub}</p>}
            </div>
            <Button variant="ghost" size="iconSm" aria-label="Close" onClick={onClose}>
              <X />
            </Button>
          </div>
          {children}
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  )
}

/** What one commit changed, read from the machine when the panel opens. */
function CommitPanel({ conn, cwd, sha, subject, onClose }: { conn: HostConnection; cwd: string; sha: string; subject?: string; onClose: () => void }) {
  const [changes, setChanges] = useState<CommitChanges | string | null>(null)
  useEffect(() => {
    let live = true
    commitChanges(conn, cwd, sha).then(
      (c) => live && setChanges(c),
      () => live && setChanges('This commit isn’t in the session’s repository.'),
    )
    return () => {
      live = false
    }
  }, [conn, cwd, sha])
  const ready = changes !== null && typeof changes === 'object'
  return (
    <Panel
      title={
        <>
          Commit <span className="font-mono">{sha.slice(0, 7)}</span>
          {ready && <Size files={changes.files.length} additions={changes.additions} deletions={changes.deletions} />}
        </>
      }
      sub={subject}
      onClose={onClose}
    >
      {changes === null ? (
        <p className="px-4 py-8 text-center text-sm text-muted-foreground">Reading…</p>
      ) : typeof changes === 'string' ? (
        <p className="px-4 py-8 text-center text-sm text-muted-foreground">{changes}</p>
      ) : changes.files.length === 0 ? (
        <p className="px-4 py-8 text-center text-sm text-muted-foreground">This commit changed no files.</p>
      ) : (
        <ul className="min-h-0 flex-1 divide-y divide-border overflow-y-auto pb-[env(safe-area-inset-bottom)]">
          {changes.files.map((f) => (
            <FileRow
              key={f.path}
              file={f}
              version={changes}
              load={() => {
                if (changes.diffs?.has(f.path)) return Promise.resolve(changes.diffs.get(f.path)!)
                // Read alone, a renamed file loses what it was renamed from and would read as new.
                return f.oldPath ? Promise.resolve(`Renamed from ${f.oldPath}. The commit is too long to show what changed in it.`) : commitFileDiff(conn, cwd, sha, f.path)
              }}
            />
          ))}
        </ul>
      )}
    </Panel>
  )
}

/**
 * What has changed in the session's folder since the last commit, file by file; or, given a
 * commit, what that commit changed.
 */
export function ChangesPanel(props: { conn: HostConnection; cwd: string; onClose: () => void } & ({ git: GitState; commit?: undefined } | { commit: { sha: string; subject?: string }; git?: undefined })) {
  const { conn, cwd, onClose } = props
  if (props.commit) return <CommitPanel conn={conn} cwd={cwd} sha={props.commit.sha} subject={props.commit.subject} onClose={onClose} />
  const git = props.git
  return (
    <Panel title={<>Changes<Size files={git.files.length} additions={git.additions} deletions={git.deletions} /></>} onClose={onClose}>
      <ChangesList conn={conn} cwd={cwd} git={git} />
    </Panel>
  )
}
