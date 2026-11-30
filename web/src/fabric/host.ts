// Copied from Fabric (src/frontend/src/features/workspaces/workspaceRoom/host.ts, 5db4ed95): the
// directory listing types and helpers its DirectoryTree uses.

export interface DirEntry {
  fileName: string
  isDirectory: boolean
  isFile: boolean
}

/** A directory's listing, or why there is none yet. */
export interface DirNode {
  loading: boolean
  entries?: DirEntry[]
  error?: string
}

/** Absolute path of an entry under a directory. */
export function joinPath(dir: string, name: string): string {
  return `${dir.replace(/\/+$/, '')}/${name}`
}

/** The directory above a path; `/` stays `/`. */
export function parentPath(path: string): string {
  const trimmed = path.replace(/\/+$/, '')
  const cut = trimmed.lastIndexOf('/')
  return cut <= 0 ? '/' : trimmed.slice(0, cut)
}

/** Folders first, then by name, the way a file tree reads (the daemon lists unsorted). */
export function sortEntries(entries: DirEntry[]): DirEntry[] {
  return [...entries].sort(
    (a, b) => Number(b.isDirectory) - Number(a.isDirectory) || a.fileName.localeCompare(b.fileName),
  )
}

export function isHidden(entry: DirEntry): boolean {
  return entry.fileName.startsWith('.')
}

/** The entries to show: hidden ones only on request. */
export function visibleEntries(entries: DirEntry[], showHidden: boolean): DirEntry[] {
  return sortEntries(showHidden ? entries : entries.filter((e) => !isHidden(e)))
}
