// Copied from Fabric (src/frontend/src/features/workspaces/workspaceRoom/DirectoryTree.tsx, 5db4ed95).
// Changes: the import paths, slightly taller rows below the md breakpoint for a thumb, and an
// optional menu at the end of each row.
import { useEffect, useState, type ReactNode } from 'react'
import { AlertTriangle, ChevronRight, File, Folder, FolderOpen, Loader2 } from 'lucide-react'
import { cn } from '../lib'
import { joinPath, visibleEntries, type DirNode } from './host'

export interface DirectoryTreeProps {
  /** The folder the tree starts at (a session's folder, the home folder, `/`). */
  root: string
  /** Listings read so far, by absolute path; folders not in it are read on expand. */
  dirs: Record<string, DirNode>
  /** Reads a folder (`files.list`); called for the root and each folder as it opens. */
  onLoad: (path: string, force?: boolean) => void
  showHidden: boolean
  inert?: boolean
  /** The highlighted path: a folder in the picker, a file in the browser. */
  selected?: string
  onSelectDir?: (path: string) => void
  onSelectFile?: (path: string) => void
  /** Folders open from the start besides the root (the home folder inside a tree from `/`). */
  initialOpen?: string[]
  /** A badge after an entry's name. */
  badge?: (path: string) => ReactNode
  /** A menu after a row (the file browser's actions), beside the row's button, not in it. */
  menu?: (path: string, isDir: boolean) => ReactNode
  className?: string
}

const INDENT = 14

function reveal(row: HTMLButtonElement | null) {
  row?.scrollIntoView({ block: 'nearest' })
}

/**
 * A lazy directory tree after the prototype's: the root open, folders first, a folder reads
 * its listing the first time it opens, hidden entries behind the toggle. Which folders are
 * open is this component's; what they hold is the caller's cache (useHostFs in FolderPanel).
 */
export function DirectoryTree({
  root,
  dirs,
  onLoad,
  showHidden,
  inert,
  selected,
  onSelectDir,
  onSelectFile,
  initialOpen,
  badge,
  menu,
  className,
}: DirectoryTreeProps) {
  const [open, setOpen] = useState<Set<string>>(() => new Set([root, ...(initialOpen ?? [])]))
  // A new root (another session's folder) starts the tree over, during the render that sees it.
  const [lastRoot, setLastRoot] = useState(root)
  if (lastRoot !== root) {
    setLastRoot(root)
    setOpen(new Set([root, ...(initialOpen ?? [])]))
  }
  const initialKey = (initialOpen ?? []).join('\n')
  useEffect(() => {
    onLoad(root)
    for (const path of initialKey ? initialKey.split('\n') : []) onLoad(path)
  }, [root, onLoad, initialKey])

  const toggle = (path: string) => {
    setOpen((prev) => {
      const next = new Set(prev)
      if (next.has(path)) next.delete(path)
      else {
        next.add(path)
        onLoad(path)
      }
      return next
    })
  }

  const branch = (path: string, depth: number) => {
    const node = dirs[path]
    const pad = { paddingLeft: `${8 + depth * INDENT}px` }
    if (!node || (node.loading && !node.entries))
      return (
        <p
          key={`${path}:loading`}
          style={pad}
          className="flex items-center gap-1.5 py-1 text-[11px] text-[var(--muted-foreground)]"
          role="status"
        >
          <Loader2 className="size-3 animate-spin" /> Listing…
        </p>
      )
    if (node.error && !node.entries)
      return (
        <p
          key={`${path}:error`}
          style={pad}
          className="flex items-start gap-1.5 py-1 text-[11px] text-danger"
          role="alert"
          title={node.error}
        >
          <AlertTriangle className="mt-0.5 size-3 shrink-0" />
          <span className="min-w-0 break-words">{node.error}</span>
        </p>
      )
    const entries = visibleEntries(node.entries ?? [], showHidden)
    if (entries.length === 0)
      return (
        <p
          key={`${path}:empty`}
          style={pad}
          className="py-1 text-[11px] text-[var(--faint-foreground)]"
        >
          {showHidden ? 'Empty' : 'Nothing here (hidden entries are off)'}
        </p>
      )
    return entries.map((entry) => {
      const full = joinPath(path, entry.fileName)
      const isOpen = entry.isDirectory && open.has(full)
      const isSelected = selected === full
      return (
        <div key={full} role="none">
          <div role="none" className="group flex min-w-0 items-center">
          <button
            type="button"
            role="treeitem"
            ref={isSelected ? reveal : undefined}
            aria-expanded={entry.isDirectory ? isOpen : undefined}
            aria-selected={isSelected}
            data-path={full}
            data-kind={entry.isDirectory ? 'dir' : 'file'}
            style={pad}
            onClick={() => {
              if (entry.isDirectory) {
                toggle(full)
                onSelectDir?.(full)
              } else onSelectFile?.(full)
            }}
            className={cn(
              'flex w-full min-w-0 flex-1 cursor-pointer items-center gap-1 rounded-md py-0.5 pr-2 text-left text-xs transition max-md:gap-1.5 max-md:py-1.5 max-md:text-[13px]',
              isSelected
                ? 'bg-accent-subtle text-[var(--foreground)]'
                : 'text-[var(--muted-foreground)] hover:bg-[var(--elevated)] hover:text-[var(--foreground)]',
            )}
            title={full}
          >
            {entry.isDirectory ? (
              <ChevronRight
                className={cn(
                  'size-3 shrink-0 text-[var(--faint-foreground)] transition-transform',
                  isOpen && 'rotate-90',
                )}
              />
            ) : (
              <span className="inline-block size-3 shrink-0" />
            )}
            {entry.isDirectory ? (
              isOpen ? (
                <FolderOpen className="size-3.5 shrink-0 text-muted-foreground" />
              ) : (
                <Folder className="size-3.5 shrink-0 text-muted-foreground" />
              )
            ) : (
              <File className="size-3.5 shrink-0 text-[var(--faint-foreground)]" />
            )}
            <span className="min-w-0 truncate">{entry.fileName}</span>
            {badge?.(full)}
          </button>
          {menu?.(full, entry.isDirectory)}
          </div>
          {isOpen && (
            <div role="group" aria-label={entry.fileName}>
              {branch(full, depth + 1)}
            </div>
          )}
        </div>
      )
    })
  }

  return (
    <div
      role="tree"
      inert={inert}
      aria-label={`Files under ${root}`}
      data-testid="directory-tree"
      className={cn('min-w-0 font-mono', className)}
    >
      {branch(root, 0)}
    </div>
  )
}
